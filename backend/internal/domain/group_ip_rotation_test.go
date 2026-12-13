package domain

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGroupIPRotationPolicy(t *testing.T) {
	m := DefaultGroupIPRotation()
	require.False(t, m.Enabled)
	require.Equal(t, 30, m.IntervalMinutes)
	require.Equal(t, "random", m.Strategy)
	_, err := m.Validate()
	require.NoError(t, err)
	for _, n := range []int{-1, 0, 10081} {
		bad := m
		bad.IntervalMinutes = n
		_, err := bad.Validate()
		require.Error(t, err)
	}
	for _, n := range []int{1, 30, 10080} {
		for _, strategy := range []string{"random", "least_used"} {
			policy := GroupIPRotation{Enabled: true, IntervalMinutes: n, Strategy: strategy}
			got, err := policy.Validate()
			require.NoError(t, err)
			require.Equal(t, policy, got)
			raw, err := json.Marshal(got)
			require.NoError(t, err)
			var decoded GroupIPRotation
			require.NoError(t, json.Unmarshal(raw, &decoded))
			require.Equal(t, policy, decoded)
		}
	}
	for _, strategy := range []string{"", "least_idle", "RANDOM", "random "} {
		bad := m
		bad.Strategy = strategy
		_, err := bad.Validate()
		require.Error(t, err)
	}
}
