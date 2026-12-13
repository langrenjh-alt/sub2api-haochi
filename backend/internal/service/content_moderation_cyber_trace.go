package service

import (
	"context"
	"regexp"
	"strings"
	"sync/atomic"
	"unicode"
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
}

func WithCyberReviewTrace(ctx context.Context) (context.Context, *CyberReviewTrace) {
	t := new(CyberReviewTrace)
	return context.WithValue(ctx, cyberTraceKey{}, t), t
}

func saveCyberAdmission(ctx context.Context, cfg *ContentModerationConfig, in ContentModerationCheckInput, textHash, stage string, d *ContentModerationDecision) {
	if stage == "" || d == nil || !d.Allowed || d.Blocked || d.Flagged || in.riskControlLogOnly ||
		cfg.Engine != ContentModerationEngineOpenCodeGo || cfg.Mode != ContentModerationModePreBlock || !cfg.RecordNonHits ||
		in.UserID <= 0 || in.APIKeyID <= 0 || in.GroupID == nil || *in.GroupID <= 0 {
		return
	}
	t, _ := ctx.Value(cyberTraceKey{}).(*CyberReviewTrace)
	if t == nil {
		return
	}
	a := &cyberAdmission{user: in.UserID, key: in.APIKeyID, group: *in.GroupID, protocol: in.Protocol, model: cfg.Model, stage: stage, digest: textHash}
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
	admission *cyberAdmission
	excerpt   string
	account   int64
}

func (t *CyberReviewTrace) RefusedTurn(body []byte, accountID int64) *CyberReviewEvidence {
	if t == nil || len(body) == 0 {
		return nil
	}
	a := t.current.Swap(nil)
	if a == nil {
		return nil
	}
	in, err := reviewUserInput(a.protocol, body)
	if err != nil {
		return nil
	}
	if a.stage == "no_user_text" {
		if in.Text != "" {
			return nil
		}
	} else if in.Text == "" || reviewHash(in, a.model+":"+a.protocol) != a.digest {
		return nil
	}
	return &CyberReviewEvidence{admission: a, account: accountID, excerpt: cyberExcerpt(in.Text)}
}

// Keep only a bounded, redacted text prefix. Drop private-key material,
// opaque data and inline files even when embedded in a string.
var cyberURI = regexp.MustCompile(`(?i)(?:[a-z][a-z0-9+.-]{0,31})?://[^\s"\x27<>，。；、]*`)
var cyberPrivate = regexp.MustCompile(`(?i)-----BEGIN [^\r\n-]*PRIVATE KEY|data:\s*[^\s,]*;base64,|(?:^|\s)(?:authorization|cookie|set-cookie)\s*:`)
var cyberPII = regexp.MustCompile(`(?i)[^\s<>"']+@[^\s<>"']+|(?:\d{1,3}\.){3}\d{1,3}|\b(?:[a-f0-9]{0,4}:){2,7}[a-f0-9]{0,4}\b|(?:\+?\d[ ().-]?){8,}\d|[a-z0-9_+/=-]{32,}`)
var cyberSecret = regexp.MustCompile(`(?i)["']?(?:password|passwd|pwd|client[_-]?secret|secret|api[_-]?key|key|(?:access[_-]?|refresh[_-]?|id[_-]?|session[_-]?)?token|session|auth|cookie|authorization|private[_-]?key|密码|密钥|令牌|验证码)["']?\s*[:=]\s*("[^"]*"?|'[^']*'?|[^\s,;]+)|\bbearer\s+\S+`)

func cyberExcerpt(s string) string {
	if s == "" {
		return ""
	}
	// Keep lookahead when a sensitive field crosses the display boundary.
	if len(s) > 4096 {
		s = s[:4096]
		s = strings.ToValidUTF8(s, " ")
	}
	if loc := cyberPrivate.FindStringIndex(s); loc != nil {
		s = s[:loc[0]] + " [已脱敏]"
	}
	s = cyberURI.ReplaceAllString(s, "[已脱敏]")
	s = cyberSecret.ReplaceAllString(s, "[已脱敏]")
	s = cyberPII.ReplaceAllString(redactContentModerationSecrets(s), "[已脱敏]")
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Clone(trimRunes(strings.TrimSpace(s), maxModerationExcerptRunes))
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
		CyberStage: a.stage, CyberScore: a.score, CyberThreshold: a.threshold,
	}
}
