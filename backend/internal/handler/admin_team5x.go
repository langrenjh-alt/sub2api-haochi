package handler

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

const (
	team5xDirectory = "/var/lib/east-team5x/public"
	team5xMaxBytes  = 16 << 10
)

type team5xSummary struct {
	GeneratedAt     int64    `json:"generated_at"`
	GroupID         int64    `json:"group_id"`
	TotalAccounts   int64    `json:"total_accounts"`
	ReadyAccounts   int64    `json:"ready_accounts"`
	SlotsTotal      int64    `json:"slots_total"`
	SlotsUsed       int64    `json:"slots_used"`
	SlotsFree       int64    `json:"slots_free"`
	SampledAccounts int64    `json:"sampled_accounts"`
	RemainingSeats  float64  `json:"remaining_seats"`
	BurnPerHour     *float64 `json:"burn_per_hour"`
	WindowSeconds   int64    `json:"window_seconds"`
	ETASeconds      *int64   `json:"eta_seconds"`
	ExhaustAt       *int64   `json:"exhaust_at"`
	ReplenishAt     *int64   `json:"replenish_at"`
	AlertMinutes    int64    `json:"alert_minutes"`
	Status          string   `json:"status"`
	PushEnabled     bool     `json:"push_enabled"`
	LastAlertAt     *int64   `json:"last_alert_at"`
}

// GetTeam5x reads only the collector's aggregate, never its per-account history.
func GetTeam5x(c *gin.Context) {
	serveTeam5x(c, team5xDirectory, time.Now().Unix())
}

func serveTeam5x(c *gin.Context, directory string, now int64) {
	c.Header("Cache-Control", "no-store")
	if c.GetString("user_role") != "admin" || adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Error(c, http.StatusForbidden, "Administrator access required")
		return
	}
	s, err := loadTeam5x(directory)
	if err != nil {
		response.Error(c, http.StatusServiceUnavailable, "Team 5x summary unavailable")
		return
	}
	if s.GeneratedAt < now-100 || s.GeneratedAt > now+10 || s.Status == "stale" {
		s.Status = "stale"
		s.BurnPerHour, s.ETASeconds, s.ExhaustAt, s.ReplenishAt = nil, nil, nil, nil
	}
	response.Success(c, s)
}

func loadTeam5x(directory string) (*team5xSummary, error) {
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	const file = "summary.json"
	info, err := root.Lstat(file)
	if err != nil || !info.Mode().IsRegular() || info.Size() > team5xMaxBytes {
		return nil, errors.New("invalid Team 5x summary file")
	}
	f, err := root.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, team5xMaxBytes+1))
	if err != nil || len(b) > team5xMaxBytes {
		return nil, errors.New("cannot read Team 5x summary")
	}
	// A missing field or null count must not appear as a genuine zero.
	var fields map[string]json.RawMessage
	required := [...]string{
		"generated_at", "group_id", "total_accounts", "ready_accounts", "slots_total", "slots_used",
		"slots_free", "sampled_accounts", "remaining_seats", "window_seconds", "alert_minutes", "status", "push_enabled",
	}
	nullable := [...]string{"burn_per_hour", "eta_seconds", "exhaust_at", "replenish_at", "last_alert_at"}
	if err := json.Unmarshal(b, &fields); err != nil || len(fields) != len(required)+len(nullable) {
		return nil, errors.New("invalid Team 5x summary format")
	}
	for _, name := range required {
		if v := fields[name]; v == nil || string(v) == "null" {
			return nil, errors.New("missing Team 5x field")
		}
	}
	for _, name := range nullable {
		if fields[name] == nil {
			return nil, errors.New("missing Team 5x field")
		}
	}
	var s team5xSummary
	if err := json.Unmarshal(b, &s); err != nil || !s.valid() {
		return nil, errors.New("invalid Team 5x summary values")
	}
	return &s, nil
}

func (s team5xSummary) valid() bool {
	// Occupied slots can exceed capacity after a limit decrease. Free slots
	// are clamped per account by the collector, not recomputed here.
	if s.GeneratedAt <= 0 || s.GroupID <= 0 || s.AlertMinutes != 30 ||
		s.SampledAccounts < 0 || s.SampledAccounts > s.ReadyAccounts || s.ReadyAccounts > s.TotalAccounts ||
		s.SlotsUsed < 0 || s.SlotsFree < 0 || s.SlotsFree > s.SlotsTotal || s.WindowSeconds < 0 ||
		s.RemainingSeats < 0 || s.RemainingSeats > float64(s.SampledAccounts) ||
		(s.BurnPerHour != nil && *s.BurnPerHour < 0) || (s.LastAlertAt != nil && *s.LastAlertAt < 0) {
		return false
	}
	switch s.Status {
	case "ok", "low":
		return s.BurnPerHour != nil && *s.BurnPerHour > 0 && s.ETASeconds != nil && *s.ETASeconds >= 0 &&
			s.ExhaustAt != nil && s.ReplenishAt != nil && *s.ReplenishAt > 0 && *s.ReplenishAt <= *s.ExhaustAt
	case "empty", "warming", "incomplete", "idle":
		return s.ETASeconds == nil && s.ExhaustAt == nil && s.ReplenishAt == nil
	case "stale":
		return true
	default:
		return false
	}
}
