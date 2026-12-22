package service

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"io"
	"strings"
)

const Team5xGuardSettingKey = "team5x_429_guard:2"
const team5xGuardGroupID int64 = 2
const Team5xGuardExtraKey = "team5x_429_guard"

type Team5xGuardPolicy struct {
	Enabled                bool  `json:"enabled"`
	NewAccountGraceEnabled bool  `json:"new_account_grace_enabled"`
	BurstEnabled           bool  `json:"burst_enabled"`
	BurstSeconds           int   `json:"burst_seconds"`
	BurstMin429            int   `json:"burst_min_429"`
	BurstPercent           int   `json:"burst_percent"`
	SustainedEnabled       bool  `json:"sustained_enabled"`
	SustainedSeconds       int   `json:"sustained_seconds"`
	SustainedMinRequests   int   `json:"sustained_min_requests"`
	SustainedPercent       int   `json:"sustained_percent"`
	RecentSeconds          int   `json:"recent_seconds"`
	PauseMinutes           int   `json:"pause_minutes"`
	Revision               int64 `json:"revision"`
}

func DefaultTeam5xGuardPolicy() Team5xGuardPolicy {
	return Team5xGuardPolicy{
		Enabled: true, BurstEnabled: true, BurstSeconds: 60, BurstMin429: 30, BurstPercent: 50,
		SustainedEnabled: true, SustainedSeconds: 300, SustainedMinRequests: 20, SustainedPercent: 50,
		RecentSeconds: 60, PauseMinutes: 5,
	}
}

func (p Team5xGuardPolicy) Validate() error {
	bad := func(msg string) error { return infraerrors.BadRequest("TEAM5X_429_INVALID", msg) }
	if p.Enabled && !p.BurstEnabled && !p.SustainedEnabled {
		return bad("请至少开启一条暂停规则")
	}
	if p.Revision < 0 || p.Revision > group429AutoPauseMaxRevision {
		return bad("设置版本无效，请刷新")
	}
	for _, v := range []int{p.BurstSeconds, p.SustainedSeconds} {
		if v < 10 || v > 600 {
			return bad("检测时间须在 10 至 600 秒之间")
		}
	}
	for _, v := range []int{p.BurstMin429, p.SustainedMinRequests} {
		if v < 1 || v > 10000 {
			return bad("次数须在 1 至 10000 之间")
		}
	}
	for _, v := range []int{p.BurstPercent, p.SustainedPercent} {
		if v < 1 || v > 99 {
			return bad("限流占比须在 1% 至 99% 之间")
		}
	}
	if p.RecentSeconds < 5 || p.RecentSeconds > p.SustainedSeconds {
		return bad("近期窗口至少 5 秒，且不得超过持续检测时间")
	}
	if p.PauseMinutes < 1 || p.PauseMinutes > 1440 {
		return bad("暂停时间须在 1 至 1440 分钟之间")
	}
	return nil
}

// Require every field, including switches and revision. A partial update or
// corrupted document must never turn a protection on or off by accident.
func DecodeTeam5xGuardPolicy(raw []byte) (Team5xGuardPolicy, error) {
	return decodeTeam5xGuardPolicy(raw, false)
}

func decodeTeam5xGuardPolicy(raw []byte, stored bool) (Team5xGuardPolicy, error) {
	var p Team5xGuardPolicy
	var fields map[string]json.RawMessage
	bad := infraerrors.BadRequest("TEAM5X_429_FORMAT", "请重新加载并提交完整的 Team5x 限流设置")
	if len(raw) > 2048 || json.Unmarshal(raw, &fields) != nil || fields == nil {
		return p, bad
	}
	// Only persisted pre-upgrade policies may omit this switch. A stale
	// browser must reload before it can overwrite a newer administrator's choice.
	if _, ok := fields["new_account_grace_enabled"]; stored && !ok {
		fields["new_account_grace_enabled"] = json.RawMessage("false")
	}
	for _, v := range fields {
		if bytes.Equal(v, []byte("null")) {
			return p, bad
		}
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&p) != nil || d.Decode(&struct{}{}) != io.EOF {
		return p, bad
	}
	// Reject case aliases which encoding/json would otherwise merge.
	var required map[string]json.RawMessage
	keys, _ := json.Marshal(p)
	if json.Unmarshal(keys, &required) != nil || len(fields) != len(required) {
		return p, bad
	}
	for k := range required {
		if _, ok := fields[k]; !ok {
			return p, bad
		}
	}
	return p, p.Validate()
}

func (s *SettingService) readTeam5xGuard(ctx context.Context) (Team5xGuardPolicy, *string, error) {
	if s == nil || s.settingRepo == nil {
		return Team5xGuardPolicy{}, nil, ErrGroup429AutoPauseUnavailable
	}
	raw, err := s.settingRepo.GetValue(ctx, Team5xGuardSettingKey)
	if errors.Is(err, ErrSettingNotFound) {
		return DefaultTeam5xGuardPolicy(), nil, nil
	}
	if err != nil {
		return Team5xGuardPolicy{}, nil, ErrGroup429AutoPauseUnavailable
	}
	p, err := decodeTeam5xGuardPolicy([]byte(raw), true)
	if err != nil || p.Revision < 1 {
		return Team5xGuardPolicy{}, nil, ErrGroup429AutoPauseUnavailable
	}
	return p, &raw, nil
}
func (s *SettingService) checkTeam5x(ctx context.Context) error {
	if s == nil || s.defaultSubGroupReader == nil {
		return ErrGroup429AutoPauseUnavailable
	}
	g, err := s.defaultSubGroupReader.GetByID(ctx, team5xGuardGroupID)
	if err != nil {
		return err
	}
	if g == nil || g.ID != team5xGuardGroupID || g.Platform != PlatformOpenAI || !strings.EqualFold(strings.TrimSpace(g.Name), "team5x") {
		return ErrGroupNotFound
	}
	return nil
}
func (s *SettingService) GetTeam5xGuard(ctx context.Context) (Team5xGuardPolicy, error) {
	if err := s.checkTeam5x(ctx); err != nil {
		return Team5xGuardPolicy{}, err
	}
	p, _, err := s.readTeam5xGuard(ctx)
	return p, err
}
func (s *SettingService) UpdateTeam5xGuard(ctx context.Context, p Team5xGuardPolicy) (Team5xGuardPolicy, error) {
	if err := s.checkTeam5x(ctx); err != nil {
		return Team5xGuardPolicy{}, err
	}
	if err := p.Validate(); err != nil {
		return Team5xGuardPolicy{}, err
	}
	old, raw, err := s.readTeam5xGuard(ctx)
	if err != nil {
		return Team5xGuardPolicy{}, err
	}
	if old.Revision != p.Revision || p.Revision >= group429AutoPauseMaxRevision {
		return Team5xGuardPolicy{}, ErrGroup429AutoPauseConflict
	}
	writer, ok := s.settingRepo.(Group429AutoPauseCompareAndSwapper)
	if !ok {
		return Team5xGuardPolicy{}, ErrGroup429AutoPauseUnavailable
	}
	p.Revision++
	next, err := json.Marshal(p)
	if err != nil {
		return Team5xGuardPolicy{}, err
	}
	saved, err := writer.CompareAndSwapGroup429AutoPause(ctx, team5xGuardGroupID, Team5xGuardSettingKey, raw, string(next))
	if err != nil {
		return Team5xGuardPolicy{}, err
	}
	if !saved {
		return Team5xGuardPolicy{}, ErrGroup429AutoPauseConflict
	}
	return p, nil
}
