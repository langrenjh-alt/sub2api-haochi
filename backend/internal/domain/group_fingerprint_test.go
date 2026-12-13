package domain

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestFingerprintPolicy(t *testing.T) {
	m := DefaultFingerprintMonitor()
	require.Equal(t, []string{"gpt-6-astra", "gpt-6.1-sol", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.3-astra"}, m.Models)
	require.False(t, m.Enabled)
	require.False(t, m.PauseOnFailure)
	_, err := m.Validate()
	require.NoError(t, err)
	for _, n := range []int{0, 1441, -1} {
		bad := m
		bad.IntervalMinutes = n
		_, err = bad.Validate()
		require.Error(t, err)
	}
	for _, ids := range [][]string{nil, {"a", "a"}, {" "}, {"a b"}} {
		bad := m
		bad.Models = ids
		_, err = bad.Validate()
		require.Error(t, err)
	}
}
