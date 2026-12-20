package service

import (
	"context"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/google/uuid"
)

// Only the 9L9 Team5x deployment opts in. The shadow worker has no method that
// can save a fingerprint verdict, acquire its lease or change a scheduling hold.
func CandyCompareEnabled() bool { return os.Getenv("EAST_TEAM5X_CANDY_COMPARE") == "1" }

const candyModel = "gpt-6.3-astra"
const candyPrompt = "黑色袋子里有苹果、桃子、西瓜三种口味的糖果，每种口味又有圆形和五角星形两种形状。不同形状靠手感可以区分，可以按形状选择取出，但不能辨别口味。各类糖果数量为：\n苹果味：圆形 7 个、五角星形 7 个。\n桃子味：圆形 9 个、五角星形 6 个。\n西瓜味：圆形 8 个、五角星形 4 个。\n最少取出多少个糖果，才能保证手中同时拥有“圆形苹果 + 五角星桃子”或“五角星苹果 + 圆形桃子”？也就是苹果和桃子的形状必须不一样。请只在最后一行输出一个整数作为最终答案。"

type CandyPair struct {
	AccountID     int64
	FingerprintAt time.Time
}
type candyStore interface {
	ClaimCandy(context.Context) (*CandyPair, error)
	FinishCandy(context.Context, CandyPair, fp.Verdict, time.Duration, time.Duration) error
}

func candyBody(model string) map[string]any {
	return map[string]any{
		"model": model, "stream": true, "store": false, "tools": []any{},
		"instructions":     "Solve the user's question independently. Do not use tools.",
		"prompt_cache_key": uuid.NewString(),
		"input":            []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": candyPrompt}}}},
	}
}

// Never search a proof or intermediate calculation for either target value.
var candyFinalLine = regexp.MustCompile(`^(?:(?:最终)?答案(?:是|为)?[：:]?\s*)?([0-9]+)\s*(?:个(?:糖果)?)?[。.]?$`)

func candyScore(answer string) fp.Verdict {
	answer = strings.TrimSpace(strings.ReplaceAll(answer, "\r", "\n"))
	line := strings.TrimSpace(answer[strings.LastIndexByte(answer, '\n')+1:])
	for _, pair := range [][2]string{{"**", "**"}, {"__", "__"}, {"\x60", "\x60"}, {"$", "$"}, {`\boxed{`, "}"}} {
		if len(line) > len(pair[0])+len(pair[1]) && strings.HasPrefix(line, pair[0]) && strings.HasSuffix(line, pair[1]) {
			line = strings.TrimSpace(line[len(pair[0]) : len(line)-len(pair[1])])
		}
	}
	m := candyFinalLine.FindStringSubmatch(line)
	if len(m) == 0 {
		return fp.Verdict{Status: fp.Unknown, Reason: "candy_format"}
	}
	switch m[1] {
	case "21":
		return fp.Verdict{Status: fp.Pass, Reason: "candy_21"}
	case "29":
		return fp.Verdict{Status: fp.Fail, Reason: "candy_29"}
	default:
		return fp.Verdict{Status: fp.Unknown, Reason: "candy_other"}
	}
}

func (r *FingerprintRunner) candyProbe(ctx context.Context, p CandyPair) (fp.Verdict, time.Duration) {
	unknown := func(reason string) fp.Verdict { return fp.Verdict{Status: fp.Unknown, Reason: reason} }
	a, err := r.accounts.GetByID(ctx, p.AccountID)
	if err != nil || a == nil || !a.IsOpenAIOAuth() || !a.CanFingerprintMonitor() || a.IsShadow() || a.IsOpenAIPersonalAccessToken() || a.IsOpenAIAgentIdentity() {
		return unknown("ineligible"), 0
	}
	// Allow an original fingerprint hold to be observed, never override any other block.
	check := *a
	if check.FingerprintHoldCount > 0 {
		check.FingerprintHoldCount = 0
		check.Schedulable = true
	}
	if !check.IsSchedulable() {
		return unknown("ineligible"), 0
	}
	if a.ProxyID != nil && a.Proxy == nil {
		return unknown("proxy_unavailable"), 0
	}
	model := normalizeOpenAIModelForUpstream(a, a.GetMappedModel(candyModel))
	if model != candyModel {
		return unknown("model_mismatch"), 0
	}
	token, err := r.tokens.GetAccessToken(ctx, a)
	if err != nil || token == "" {
		return unknown("oauth_unavailable"), 0
	}
	reply, reason, delay := r.sendMonitorBody(ctx, a, token, candyBody(model))
	if reason != "" {
		return unknown(reason), delay
	}
	return candyScore(reply), 0
}

func (r *FingerprintRunner) startCandyCompare() {
	store, ok := r.store.(candyStore)
	if !ok || !CandyCompareEnabled() {
		return
	}
	// The temporary gateway has its normal fingerprint runner disabled. A separate
	// lifecycle allows both gateway roles to use the same deduplicated shadow queue.
	ctx, cancel := context.WithCancel(context.Background())
	r.candyCancel = cancel
	r.candyDone = make(chan struct{})
	go func() {
		var wg sync.WaitGroup
		defer close(r.candyDone)
		defer wg.Wait()
		slots := make(chan struct{}, 2)
		tick := time.NewTicker(3 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
				if len(slots) == cap(slots) {
					continue
				}
				claim, stop := context.WithTimeout(ctx, 2*time.Second)
				pair, err := store.ClaimCandy(claim)
				stop()
				if err != nil {
					if ctx.Err() == nil {
						slog.Warn("team5x candy claim failed")
					}
					continue
				}
				if pair == nil {
					continue
				}
				wg.Add(1)
				slots <- struct{}{}
				go func(p CandyPair) {
					defer wg.Done()
					defer func() { <-slots }()
					start := time.Now()
					probe, end := context.WithTimeout(ctx, 90*time.Second)
					v, retryAfter := r.candyProbe(probe, p)
					if probe.Err() != nil {
						v = fp.Verdict{Status: fp.Unknown, Reason: "timeout"}
					}
					end()
					save, done := context.WithTimeout(context.Background(), 2*time.Second)
					defer done()
					if err := store.FinishCandy(save, p, v, time.Since(start), retryAfter); err != nil {
						slog.Warn("team5x candy save failed", "account", p.AccountID)
					}
				}(*pair)
			}
		}
	}()
}
