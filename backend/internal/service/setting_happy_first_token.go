package service

import (
	"context"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"time"
)

const SettingKeyHappyFirstTokenSettings = "happy_first_token_settings"

type HappyFirstTokenSettings struct {
	Enabled        bool                           `json:"enabled"`
	EarlyAck       bool                           `json:"early_ack"`
	DeltaMode      bool                           `json:"delta_mode"`
	MinDelayMS     int                            `json:"min_delay_ms"`
	MaxDelayMS     int                            `json:"max_delay_ms"`
	GroupOverrides []HappyFirstTokenGroupOverride `json:"group_overrides"`
}

type HappyFirstTokenGroupOverride struct {
	GroupID    int64 `json:"group_id"`
	Enabled    bool  `json:"enabled"`
	EarlyAck   *bool `json:"early_ack"`  // nil inherits the global flag
	DeltaMode  *bool `json:"delta_mode"` // nil inherits the global flag
	MinDelayMS int   `json:"min_delay_ms"`
	MaxDelayMS int   `json:"max_delay_ms"`
}

func defaultHappyFirstTokenSettings() HappyFirstTokenSettings {
	return HappyFirstTokenSettings{
		MinDelayMS: 1200, MaxDelayMS: 2500,
		GroupOverrides: []HappyFirstTokenGroupOverride{},
	}
}

func parseHappyFirstTokenSettings(raw string) HappyFirstTokenSettings {
	cfg := defaultHappyFirstTokenSettings()
	if raw == "" {
		return cfg
	}
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil || cfg.validate() != nil {
		return defaultHappyFirstTokenSettings()
	}
	return cfg
}

func (cfg *HappyFirstTokenSettings) validate() error {
	checkDelay := func(minMS, maxMS int) error {
		if minMS < 0 || maxMS > 60000 || minMS > maxMS {
			return fmt.Errorf("expected 0 <= min_delay_ms <= max_delay_ms <= 60000")
		}
		return nil
	}
	if err := checkDelay(cfg.MinDelayMS, cfg.MaxDelayMS); err != nil {
		return fmt.Errorf("%s: %w", SettingKeyHappyFirstTokenSettings, err)
	}
	if cfg.GroupOverrides == nil {
		cfg.GroupOverrides = []HappyFirstTokenGroupOverride{}
	}
	seen := make(map[int64]bool, len(cfg.GroupOverrides))
	for i, group := range cfg.GroupOverrides {
		if group.GroupID <= 0 || seen[group.GroupID] {
			return fmt.Errorf("%s.group_overrides[%d].group_id must be positive and unique", SettingKeyHappyFirstTokenSettings, i)
		}
		seen[group.GroupID] = true
		if err := checkDelay(group.MinDelayMS, group.MaxDelayMS); err != nil {
			return fmt.Errorf("%s.group_overrides[%d]: %w", SettingKeyHappyFirstTokenSettings, i, err)
		}
	}
	return nil
}

// Resolve inheritance once when refreshing the cache. Group 0 is reserved for
// the global rule. No request-owned pointers or slices are kept in the cache.
type happyFirstTokenRules map[int64]happyFirstTokenRule

type happyFirstTokenRule struct {
	enabled, earlyAck, deltaMode bool
	minDelayMS, maxDelayMS       int
}

func (cfg HappyFirstTokenSettings) rules() happyFirstTokenRules {
	rules := make(happyFirstTokenRules, len(cfg.GroupOverrides)+1)
	rules[0] = happyFirstTokenRule{cfg.Enabled, cfg.EarlyAck, cfg.DeltaMode, cfg.MinDelayMS, cfg.MaxDelayMS}
	for _, group := range cfg.GroupOverrides {
		rule := happyFirstTokenRule{group.Enabled, cfg.EarlyAck, cfg.DeltaMode, group.MinDelayMS, group.MaxDelayMS}
		if group.EarlyAck != nil {
			rule.earlyAck = *group.EarlyAck
		}
		if group.DeltaMode != nil {
			rule.deltaMode = *group.DeltaMode
		}
		rules[group.GroupID] = rule
	}
	return rules
}

// ResolveHappyFirstToken uses the incoming API key's group. Call once per
// request so retries share the same sampled delay and feature flags.
func (s *OpenAIGatewayService) ResolveHappyFirstToken(ctx context.Context, groupID int64) (enabled, earlyAck, deltaMode bool, delayMS int) {
	var rules happyFirstTokenRules
	if s != nil && s.settingService != nil {
		rules = s.settingService.getGatewayForwardingSettingsCached(ctx).happyFirstToken
	} else if cached, _ := gatewayForwardingCache.Load().(*cachedGatewayForwardingSettings); cached != nil && time.Now().UnixNano() < cached.expiresAt {
		rules = cached.happyFirstToken
	}
	rule, ok := rules[groupID]
	if !ok {
		rule = rules[0]
	}
	if !rule.enabled {
		return false, false, false, 0
	}
	delayMS = rule.minDelayMS
	if rule.maxDelayMS > rule.minDelayMS {
		delayMS += rand.IntN(rule.maxDelayMS - rule.minDelayMS + 1)
	}
	return true, rule.earlyAck, rule.deltaMode, delayMS
}
