//go:build unit

package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type testStallScan struct {
	err    error
	writes []int64
	p      Team5xStallPolicy
	rev    string
	ids    []Team5xStallCandidate
}

func (s *testStallScan) Team5xStallSettings(context.Context) (Team5xStallPolicy, string, error) {
	return s.p, s.rev, nil
}
func (s *testStallScan) Team5xStallCandidates(context.Context, Team5xStallScan) ([]Team5xStallCandidate, error) {
	return s.ids, s.err
}
func (s *testStallScan) ApplyTeam5xStall(_ context.Context, scan Team5xStallScan, c Team5xStallCandidate) (int64, int64, error) {
	id := c.AccountID
	s.writes = append(s.writes, id)
	switch id {
	case 1:
		return 0, 0, errors.New("write failed")
	case 2:
		return 0, 0, nil // recheck excluded this account
	default:
		return 16, 50, nil
	}
}

func TestTeam5xStallOnlyConfirmedHoldsAffectNewDispatch(t *testing.T) {
	w := &testStallScan{err: errors.New("incomplete scan"), p: DefaultTeam5xStallPolicy(), ids: []Team5xStallCandidate{{AccountID: 1}, {AccountID: 2}, {AccountID: 3}, {AccountID: 3}}}
	w.p.Action = Team5xStallActionPause
	var blocked []int64
	g := &team5xGuard{blocked: func(a *Account, until time.Time, reason string) {
		require.Equal(t, Team5xStallGuardExtraKey, reason)
		require.True(t, until.After(time.Now()))
		blocked = append(blocked, a.ID)
	}}
	var streaks team5xStreaks
	now := time.Now()
	tick := func() { now = now.Add(team5xStallInterval); g.evaluateStalls(context.Background(), w, &streaks, now) }
	tick()
	require.Empty(t, w.writes)
	w.err = nil
	tick()
	require.Empty(t, w.writes)
	tick()
	require.Equal(t, []int64{1, 2, 3}, w.writes)
	require.Equal(t, []int64{3}, blocked)
	for _, id := range w.writes {
		_, held := g.localHolds.Load(id)
		require.Equal(t, id == 3, held)
	}
}

func TestTeam5xStallStreakBoundaries(t *testing.T) {
	for _, reason := range []string{"miss", "error", "off", "revision", "changed policy", "missed tick", "manual restore", "invalid"} {
		t.Run(reason, func(t *testing.T) {
			g := &team5xGuard{blocked: func(*Account, time.Time, string) { t.Fatal("lowering priority must not block traffic") }}
			c := Team5xStallCandidate{AccountID: 3}
			w := &testStallScan{p: DefaultTeam5xStallPolicy(), ids: []Team5xStallCandidate{c}}
			var streaks team5xStreaks
			now := time.Now()
			tick := func() { now = now.Add(team5xStallInterval); g.evaluateStalls(context.Background(), w, &streaks, now) }
			tick()
			switch reason {
			case "miss":
				w.ids = nil
				tick()
				w.ids = []Team5xStallCandidate{c}
			case "error":
				w.err = errors.New("partial")
				tick()
				w.err = nil
			case "off":
				w.p.Enabled = false
				tick()
				w.p.Enabled = true
			case "invalid":
				w.p.Consecutive = 0
				tick()
				w.p.Consecutive = 2
			case "revision":
				w.rev = "new"
			case "changed policy":
				w.p.Threshold = 25
			case "missed tick":
				now = now.Add(team5xStallInterval)
			case "manual restore":
				w.ids[0].ResumeAt = "restored"
			}
			tick()
			require.Empty(t, w.writes)
			tick()
			require.Equal(t, []int64{3}, w.writes)
			_, held := g.localHolds.Load(int64(3))
			require.False(t, held)
		})
	}
}

func TestTeam5xStallConsecutivePerAccount(t *testing.T) {
	w := &testStallScan{p: DefaultTeam5xStallPolicy(), ids: []Team5xStallCandidate{{AccountID: 3}}}
	w.p.Consecutive = 3
	var g team5xGuard
	var s team5xStreaks
	now := time.Now()
	for i := 0; i < 3; i++ {
		if i == 1 {
			w.ids = append(w.ids, Team5xStallCandidate{AccountID: 4})
		}
		g.evaluateStalls(context.Background(), w, &s, now.Add(time.Duration(i)*team5xStallInterval))
	}
	require.Equal(t, []int64{3}, w.writes)
	w.p.Consecutive = 1
	w.ids = w.ids[1:]
	g.evaluateStalls(context.Background(), w, &s, now.Add(3*team5xStallInterval))
	require.Equal(t, []int64{3, 4}, w.writes)
}
