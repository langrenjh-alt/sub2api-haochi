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
}

func (s *testStallScan) Team5xStallCandidates(context.Context) ([]int64, error) {
	return []int64{1, 2, 3}, s.err
}
func (s *testStallScan) PauseTeam5xStall(_ context.Context, id int64) (int64, int64, error) {
	s.writes = append(s.writes, id)
	switch id {
	case 1:
		return 0, 0, errors.New("write failed")
	case 2:
		return 0, 0, nil // recheck excluded this account
	default:
		return 7, 20, nil
	}
}

func TestTeam5xStallOnlyConfirmedHoldsAffectNewDispatch(t *testing.T) {
	w := &testStallScan{err: errors.New("incomplete scan")}
	var blocked []int64
	g := &team5xGuard{blocked: func(a *Account, until time.Time, reason string) {
		require.Equal(t, Team5xStallGuardExtraKey, reason)
		require.True(t, until.After(time.Now()))
		blocked = append(blocked, a.ID)
	}}
	g.evaluateStalls(context.Background(), w)
	require.Empty(t, w.writes)
	w.err = nil
	g.evaluateStalls(context.Background(), w)
	require.Equal(t, []int64{1, 2, 3}, w.writes)
	require.Equal(t, []int64{3}, blocked)
	for _, id := range w.writes {
		_, held := g.localHolds.Load(id)
		require.Equal(t, id == 3, held)
	}
}
