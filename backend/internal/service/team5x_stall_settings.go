package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/google/uuid"
)

const (
	Team5xStallGuardSettingKey  = "team5x_stall_guard:2"
	Team5xStallPolicySettingKey = "team5x_stall_policy:2"
	// Only the new worker recognizes this marker. A draining old binary must
	// not apply the previous hard pause after an administrator saves a rule.
	Team5xStallEnabledV2          = "enabled-v2"
	Team5xStallActionPause        = "pause"
	Team5xStallActionDeprioritize = "deprioritize"
)

var (
	errTeam5xStallUnavailable = infraerrors.New(503, "TEAM5X_STALL_UNAVAILABLE", "暂时无法读取或保存 Team5x 憋字设置，请稍后重试")
	errTeam5xStallInvalid     = infraerrors.BadRequest("TEAM5X_STALL_INVALID", "请提交完整的 Team5x 憋字设置，并检查各项取值范围")
)

type Team5xStallPolicy struct {
	Enabled     bool   `json:"enabled"`
	Threshold   int    `json:"threshold"`
	MinSamples  int    `json:"min_samples"`
	Consecutive int    `json:"consecutive"`
	Action      string `json:"action"`
	Priority    int    `json:"priority"`
	Concurrency int    `json:"concurrency"`
}

func DefaultTeam5xStallPolicy() Team5xStallPolicy {
	return Team5xStallPolicy{
		Enabled: true, Threshold: 30, MinSamples: 50, Consecutive: 2,
		Action: Team5xStallActionDeprioritize, Priority: 2, Concurrency: 50,
	}
}

func (p Team5xStallPolicy) Valid() bool {
	return p.Threshold >= 1 && p.Threshold <= 100 &&
		p.MinSamples >= 1 && p.MinSamples <= 100000 &&
		p.Consecutive >= 1 && p.Consecutive <= 20 &&
		(p.Action == Team5xStallActionPause || p.Action == Team5xStallActionDeprioritize) &&
		p.Priority >= 1 && p.Priority <= 999 &&
		p.Concurrency >= 1 && p.Concurrency <= 1000
}

func DecodeTeam5xStallPolicy(raw []byte) (Team5xStallPolicy, error) {
	return decodeTeam5xStallPolicy(raw, false)
}

// Require every key exactly once. The legacy switch remains the sole source
// of enablement. The stored JSON carries a private revision in its place.
func decodeTeam5xStallPolicy(raw []byte, stored bool) (Team5xStallPolicy, error) {
	var p Team5xStallPolicy
	var enabled *bool
	var revision string
	fields := map[string]any{
		"threshold": &p.Threshold, "min_samples": &p.MinSamples, "consecutive": &p.Consecutive,
		"action": &p.Action, "priority": &p.Priority, "concurrency": &p.Concurrency,
	}
	if stored {
		fields["revision"] = &revision
	} else {
		fields["enabled"] = &enabled
	}
	if len(raw) > 2048 || !json.Valid(raw) {
		return Team5xStallPolicy{}, errTeam5xStallInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if token, err := d.Token(); err != nil || token != json.Delim('{') {
		return Team5xStallPolicy{}, errTeam5xStallInvalid
	}
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok || fields[key] == nil || d.Decode(fields[key]) != nil {
			return Team5xStallPolicy{}, errTeam5xStallInvalid
		}
		delete(fields, key)
	}
	if len(fields) != 0 || !p.Valid() || (stored && uuid.Validate(revision) != nil) || (!stored && enabled == nil) {
		return Team5xStallPolicy{}, errTeam5xStallInvalid
	}
	if !stored {
		p.Enabled = *enabled
	}
	return p, nil
}

// ParseTeam5xStallSettings returns the exact stored text for the worker's
// write-time comparison. Only a missing policy row selects legacy defaults.
func ParseTeam5xStallSettings(values map[string]string) (Team5xStallPolicy, string, error) {
	p := DefaultTeam5xStallPolicy()
	raw, exists := values[Team5xStallPolicySettingKey]
	if exists {
		var err error
		p, err = decodeTeam5xStallPolicy([]byte(raw), true)
		if err != nil {
			return Team5xStallPolicy{}, "", errTeam5xStallUnavailable.WithCause(err)
		}
	}
	marker := values[Team5xStallGuardSettingKey]
	p.Enabled = marker == "enabled" || marker == Team5xStallEnabledV2
	return p, raw, nil
}

type team5xStallSettingsWriter interface {
	SetTeam5xStallSettings(ctx context.Context, enabled bool, policy string) error
}

func (s *SettingService) checkTeam5xStallGroup(ctx context.Context) error {
	if s == nil || s.settingRepo == nil || s.defaultSubGroupReader == nil {
		return errTeam5xStallUnavailable
	}
	if err := s.checkTeam5x(ctx); err != nil {
		if errors.Is(err, ErrGroupNotFound) {
			return err
		}
		return errTeam5xStallUnavailable.WithCause(err)
	}
	return nil
}

func (s *SettingService) GetTeam5xStallGuard(ctx context.Context) (Team5xStallPolicy, error) {
	if err := s.checkTeam5xStallGroup(ctx); err != nil {
		return Team5xStallPolicy{}, err
	}
	values, err := s.settingRepo.GetMultiple(ctx, []string{Team5xStallGuardSettingKey, Team5xStallPolicySettingKey})
	if err != nil {
		return Team5xStallPolicy{}, errTeam5xStallUnavailable.WithCause(err)
	}
	p, _, err := ParseTeam5xStallSettings(values)
	return p, err
}

func (s *SettingService) UpdateTeam5xStallGuard(ctx context.Context, p Team5xStallPolicy) error {
	if !p.Valid() {
		return errTeam5xStallInvalid
	}
	if err := s.checkTeam5xStallGroup(ctx); err != nil {
		return err
	}
	writer, ok := s.settingRepo.(team5xStallSettingsWriter)
	if !ok {
		return errTeam5xStallUnavailable
	}
	// Even saving identical values or disabling and re-enabling between
	// scans invalidates the worker's accumulated consecutive observations.
	raw, err := json.Marshal(map[string]any{
		"threshold": p.Threshold, "min_samples": p.MinSamples, "consecutive": p.Consecutive,
		"action": p.Action, "priority": p.Priority, "concurrency": p.Concurrency,
		"revision": uuid.NewString(),
	})
	if err != nil {
		return errTeam5xStallUnavailable.WithCause(err)
	}
	if err := writer.SetTeam5xStallSettings(ctx, p.Enabled, string(raw)); err != nil {
		if errors.Is(err, ErrGroupNotFound) {
			return err
		}
		return errTeam5xStallUnavailable.WithCause(err)
	}
	return nil
}

type team5xStallPriorityRestorer interface {
	RestoreTeam5xStallPriority(context.Context, int64) (bool, error)
}

// Restoration is independent of the switch. Never call a generic account
// recovery or scheduling method here, as it could clear an unrelated hold.
func (s *RateLimitService) RestoreTeam5xStallPriority(ctx context.Context, id int64) (bool, error) {
	if s == nil {
		return false, errTeam5xStallUnavailable
	}
	repo, ok := s.accountRepo.(team5xStallPriorityRestorer)
	if !ok {
		return false, errTeam5xStallUnavailable
	}
	return repo.RestoreTeam5xStallPriority(ctx, id)
}
