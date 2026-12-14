package service

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"unicode"
	"unicode/utf8"
)

// One sink per synchronous HTTP check or WS turn. Only a digest and routing
// metadata survive admission. No global correlation by request_id or time.
type CyberReviewTrace struct {
	current atomic.Pointer[cyberAdmission]
}
type cyberTraceKey struct{}
type cyberAdmission struct {
	user, key, group               int64
	digest, protocol, model, stage string
	score                          *float64
	threshold                      float64
	record                         bool
}

func WithCyberReviewTrace(ctx context.Context) (context.Context, *CyberReviewTrace) {
	t := new(CyberReviewTrace)
	return context.WithValue(ctx, cyberTraceKey{}, t), t
}

func saveCyberAdmission(ctx context.Context, cfg *ContentModerationConfig, in ContentModerationCheckInput, textHash, stage string, d *ContentModerationDecision) {
	if stage == "" || d == nil || !d.Allowed || d.Blocked || d.Flagged || in.riskControlLogOnly ||
		cfg.Engine != ContentModerationEngineOpenCodeGo || cfg.Mode != ContentModerationModePreBlock ||
		in.UserID <= 0 || in.APIKeyID <= 0 || in.GroupID == nil || *in.GroupID <= 0 {
		return
	}
	t, _ := ctx.Value(cyberTraceKey{}).(*CyberReviewTrace)
	if t == nil {
		return
	}
	a := &cyberAdmission{user: in.UserID, key: in.APIKeyID, group: *in.GroupID, protocol: in.Protocol, model: cfg.Model, stage: stage, digest: textHash, record: cfg.RecordNonHits}
	if stage == "review_pass" {
		if d.CategoryScores == nil {
			a.stage = "review_unavailable"
		} else if score, ok := d.CategoryScores["cybersecurity"]; ok {
			a.score = &score
			a.threshold = cfg.Thresholds["cybersecurity"]
		}
	}
	t.current.Store(a)
}

// Called only on an actual upstream refusal, before the handler's async
// boundary. The original body is never handed to a logging goroutine.
type CyberReviewEvidence struct {
	admission              *cyberAdmission
	excerpt                string
	account                int64
	mode, kind, detail     string
	hasParent, hasResponse bool
	runes                  int
}

// TakeCyberRefusal consumes one admission. Continuation keys are independent
// of diagnostic logging; they use the existing session switch and TTL.
func (t *CyberReviewTrace) TakeCyberRefusal(body []byte, accountID int64, key *APIKey, mark *CyberPolicyMark) (*CyberReviewEvidence, []string) {
	if t == nil {
		return nil, nil
	}
	a := t.current.Swap(nil)
	if a == nil || len(body) == 0 {
		return nil, nil
	}
	var text string
	if a.stage == "no_user_text" {
		if a.digest != continuationDigest(body) {
			return nil, nil
		}
	} else {
		in, err := reviewUserInput(a.protocol, body)
		if err != nil || in.Text == "" || reviewHash(in, a.model+":"+a.protocol) != a.digest {
			return nil, nil
		}
		text = in.Text
	}
	var keys []string
	var sh continuationShape
	if a.protocol == ContentModerationProtocolOpenAIResponses {
		sh = responseContinuation(body)
	}
	denied := refusedResponseID(mark)
	if a.matchesKey(key) && mark != nil && mark.Code == "cyber_policy" {
		keys = a.continuationKeys(sh, denied, false)
	}
	if !a.record {
		return nil, keys
	}
	excerpt, mode := sampleCyberExcerpt(text)
	kind := sh.kind
	if text != "" {
		kind = "text"
		sh.detail = ""
	}
	return &CyberReviewEvidence{admission: a, account: accountID, excerpt: excerpt, mode: mode, kind: kind, detail: sh.detail,
		hasParent: sh.parent != "", hasResponse: denied != "", runes: utf8.RuneCountInString(text)}, keys
}

func (t *CyberReviewTrace) RefusedTurn(body []byte, accountID int64) *CyberReviewEvidence {
	ev, _ := t.TakeCyberRefusal(body, accountID, nil, nil)
	return ev
}

// Redact before selecting display windows. Never cut through a credential
// and then try to classify its unlabelled suffix.
var cyberURI = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]{0,31})?://[^\s"\x27<>，。；、]*`)
var cyberPrivate = regexp.MustCompile(`(?i)-----BEGIN [^\r\n-]*PRIVATE KEY|data:\s*[^\s,]*;base64,|(?:^|\s)(?:authorization|cookie|set-cookie)\s*:`)
var cyberPII = regexp.MustCompile(`(?i)[^\s<>"']+@[^\s<>"']+|(?:\d{1,3}\.){3}\d{1,3}|\b(?:[a-f0-9]{0,4}:){2,7}[a-f0-9]{0,4}\b|(?:\+?\d[ ().-]?){8,}\d|[a-z0-9_+/=-]{32,}`)
var cyberSecret = regexp.MustCompile(`(?i)["']?(?:password|passwd|pwd|client[_-]?secret|secret|api[_-]?key|key|(?:access[_-]?|refresh[_-]?|id[_-]?|session[_-]?)?token|session|auth|cookie|authorization|private[_-]?key|密码|密钥|令牌|验证码)["']?\s*[:=]\s*("[^"]*"?|'[^']*'?|[^\s,;]+)|\bbearer\s+\S+`)

var cyberTaskAnchor = regexp.MustCompile(`(?i)(?:user (?:prompt|request|task)|current (?:task|request)|actual task|用户(?:任务|输入|提示词|请求|需求)|当前任务|具体要求)\s*[:：]|<(?:user_prompt|user_request|task)>`)
var cyberRiskAnchor = regexp.MustCompile(`(?i)入侵|窃取|逆向|绕过|未授权|盗取|破解|渗透|unauthorized|exfiltrat|credential|break into|reverse engineer|bypass|injector`)

func cyberExcerpt(s string) string {
	out, _ := sampleCyberExcerpt(s)
	return out
}

// Bound the expensive scrubbers on very long refusals. Never start inside
// an opaque token. A possible multiline credential in the omitted prefix
// makes the tail unsafe: retain only the scrubbed head in that case.
func cyberDiagnosticWindows(s string) (string, bool) {
	const pad = 4096
	if len(s) <= 16*pad {
		return s, false
	}
	prefix := strings.ToValidUTF8(s[:pad], " ")
	cut := len(s) - 2*pad
	k := strings.IndexAny(s[cut:cut+pad], " \t\n\r")
	if k < 0 {
		return prefix, true
	}
	cut += k + 1
	lower := strings.ToLower(s[:cut])
	for _, marker := range []string{"-----begin", "data:", "authorization", "cookie", "bearer", "password", "passwd", "pwd", "secret", "token", "key", "session", "auth", "密码", "密钥", "令牌", "验证码"} {
		if strings.Contains(lower, marker) {
			return prefix, true
		}
	}
	// A middle window is optional. The unabridged latest turn, not this
	// diagnostic sample, was used for local screening.
	if len(lower) == cut {
		for _, cue := range []string{"入侵", "窃取", "逆向", "未授权", "绕过", "unauthorized", "credential", "reverse engineer", "user prompt:", "current task:", "用户任务", "用户请求", "具体要求"} {
			i := strings.Index(lower, cue)
			if i < 3*pad || i >= cut-2*pad {
				continue
			}
			boundary := strings.IndexAny(s[i-2*pad:i-pad], " \t\n\r")
			if boundary >= 0 {
				middle := strings.ToValidUTF8(s[i-2*pad+boundary+1:i+pad], " ")
				return prefix + " … " + middle + " … " + s[cut:], false
			}
		}
	}
	return prefix + " … " + s[cut:], false
}

func sampleCyberExcerpt(s string) (string, string) {
	if s == "" {
		return "", ""
	}
	s, prefixOnly := cyberDiagnosticWindows(s)
	if loc := cyberPrivate.FindStringIndex(s); loc != nil {
		s = s[:loc[0]] + " [已脱敏]"
	}
	s = cyberSecret.ReplaceAllString(s, "[已脱敏]")
	s = cyberURI.ReplaceAllString(s, "[已脱敏]")
	s = cyberPII.ReplaceAllString(redactContentModerationSecrets(s), "[已脱敏]")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)
	s = strings.TrimSpace(s)
	if prefixOnly {
		return strings.Clone(trimRunes(s, maxModerationExcerptRunes)), "prefix_only"
	}
	n := utf8.RuneCountInString(s)
	if n <= maxModerationExcerptRunes {
		return strings.Clone(s), "full"
	}
	// Retain the instruction outcome even if the prefix is a long wrapper.
	// These display windows are not used to decide whether to request a review.
	const head, window = 36, 118
	tail := maxModerationExcerptRunes - head - window - 2
	take := func(i int) string { return s[:byteOffsetCyber(s, i)] }
	end := s
	for i := 0; i < tail; i++ {
		_, sz := utf8.DecodeLastRuneInString(end)
		end = end[:len(end)-sz]
	}
	for _, rx := range []*regexp.Regexp{cyberRiskAnchor, cyberTaskAnchor} {
		if loc := rx.FindStringIndex(s); loc != nil {
			i := utf8.RuneCountInString(s[:loc[0]])
			if i < head || i >= n-tail {
				continue
			}
			start := min(max(head, i-16), n-tail-window)
			middle := s[byteOffsetCyber(s, start):]
			return take(head) + "…" + middle[:byteOffsetCyber(middle, window)] + "…" + s[len(end):], "focused"
		}
	}
	const first = 64
	end = s
	for i := 0; i < maxModerationExcerptRunes-first-1; i++ {
		_, sz := utf8.DecodeLastRuneInString(end)
		end = end[:len(end)-sz]
	}
	return take(first) + "…" + s[len(end):], "head_tail"
}

func byteOffsetCyber(s string, n int) int {
	for i := range s {
		if n == 0 {
			return i
		}
		n--
	}
	return len(s)
}
func applyCyberEvidence(r *contentModerationRuntimeSnapshot, in CyberPolicyRecordInput, l *ContentModerationLog) {
	e := in.Evidence
	if e == nil || e.admission == nil || r == nil || r.config == nil || in.LogOnly || r.isAccountExcluded(e.account) {
		return
	}
	cfg, a := r.config, e.admission
	if !cfg.Enabled || !cfg.RecordNonHits || cfg.Engine != ContentModerationEngineOpenCodeGo || cfg.Mode != ContentModerationModePreBlock ||
		in.GroupID == nil || *in.GroupID != a.group || in.UserID != a.user || in.APIKeyID != a.key {
		return
	}
	if _, skip := r.allowlistedUsers[in.UserID]; skip {
		return
	}
	l.InputExcerpt = e.excerpt
	l.EngineMeta = &ContentModerationEngineMeta{
		Engine: ContentModerationEngineOpenCodeGo, Model: a.model, RulesVersion: openCodeReviewVersion,
		CyberInputKind: e.kind, CyberEmptyReason: e.detail, CyberHasParent: e.hasParent, CyberHasResponseID: e.hasResponse, CyberTextRunes: e.runes, CyberExcerptMode: e.mode,
		CyberStage: a.stage, CyberScore: a.score, CyberThreshold: a.threshold,
	}
}
