package service

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"net/http"
	"sync"
	"time"
)

// Scope pre-hashes to this rule set and media count; a text suffix cannot
// masquerade as the legacy image hash separator. No content in the cache.
func reviewHash(in ContentModerationInput, protocol string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s:%s:%d:%s", openCodeReviewVersion, protocol, len(in.Images), in.Hash()))))
}

type reviewCacheEntry struct {
	key     string
	scores  map[string]float64
	expires time.Time
}

// Fixed memory bound even on unique-input floods. Direct-mapped collisions
// cause a cache miss only. Do not cache failures or per-user decisions.
type openCodeReviewCache struct {
	mu      sync.Mutex
	entries []reviewCacheEntry
}

func (c *openCodeReviewCache) load(key string, cfg *ContentModerationConfig) *moderationAPIResult {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) == 0 {
		return nil
	}
	e := c.entries[reviewSlot(key)]
	if e.key != key || !time.Now().Before(e.expires) {
		return nil
	}
	return &moderationAPIResult{CategoryScores: maps.Clone(e.scores), EngineMeta: moderationAttemptMeta(cfg, ContentModerationInput{})}
}
func reviewSlot(key string) int {
	d := sha256.Sum256([]byte(key))
	return int(d[0])<<4 | int(d[1]>>4)
}
func (c *openCodeReviewCache) store(key string, result *moderationAPIResult) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) == 0 {
		c.entries = make([]reviewCacheEntry, 4096)
	}
	c.entries[reviewSlot(key)] = reviewCacheEntry{key, maps.Clone(result.CategoryScores), time.Now().Add(5 * time.Minute)}
}

// A failed review is not evidence of a violation. Never add a strike, ban,
// or flagged hash. Pre-block stops the unaudited request; observe never does.
func (s *ContentModerationService) reviewUnavailable(input ContentModerationCheckInput, cfg *ContentModerationConfig, err error) *ContentModerationDecision {
	log := s.buildLog(input, cfg, ContentModerationActionError, false, "", 0, nil, "", nil, nil, err.Error())
	log.EngineMeta = moderationAttemptMeta(cfg, ContentModerationInput{})
	s.enqueueRecord(input, cfg, log, "", false, false)
	if cfg.Mode == ContentModerationModePreBlock && !input.riskControlLogOnly {
		status, msg := http.StatusServiceUnavailable, "内容复核服务暂不可用，请稍后重试"
		switch err {
		case errReviewMedia, errReviewText, errReviewDense, errReviewFile, errReviewExternal, errReviewCount, errReviewSize, errReviewPixels, errReviewFormat, errReviewAnimation:
			status, msg = http.StatusUnprocessableEntity, err.Error()
		}
		return &ContentModerationDecision{Blocked: true, Action: ContentModerationActionError, StatusCode: status, Message: msg}
	}
	return &ContentModerationDecision{Allowed: true, Action: ContentModerationActionAllow}
}

// Offline policy: only literal built-in terms trigger a keyword decision;
// weak heuristics (e.g. a long opaque string) are not offline violations.
// Preserve evidence without adding strikes or poisoning the model hash cache.
func (s *ContentModerationService) reviewKeywordFallback(input ContentModerationCheckInput, cfg *ContentModerationConfig, content ContentModerationInput) *ContentModerationDecision {
	word, _ := screenReviewText(content.Text)
	if word == "" {
		return nil
	}
	block := cfg.Mode == ContentModerationModePreBlock && !input.riskControlLogOnly
	action := ContentModerationActionAllow
	if block {
		action = ContentModerationActionKeywordBlock
	}
	scores := map[string]float64{contentModerationKeywordCategory: 1}
	log := s.buildLog(input, cfg, action, true, contentModerationKeywordCategory, 1, scores, content.ExcerptText(), nil, nil, "")
	log.MatchedKeyword = word
	log.EngineMeta = &ContentModerationEngineMeta{Engine: cfg.Engine, RulesVersion: openCodeReviewVersion + "-local"}
	s.enqueueRecord(input, cfg, log, "", false, false)
	d := &ContentModerationDecision{Allowed: !block, Blocked: block, Flagged: true, Action: action, HighestCategory: contentModerationKeywordCategory, HighestScore: 1, CategoryScores: scores}
	if block {
		d.Message = cfg.BlockMessage
		d.StatusCode = cfg.BlockStatus
	}
	return d
}
