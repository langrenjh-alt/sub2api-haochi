package service

import (
	"github.com/stretchr/testify/require"
	"strings"
	"testing"
)

func TestFingerprintStream(t *testing.T) {
	events := "data: {\"type\":\"response.reasoning_text.delta\",\"delta\":\"secret 321\"}\n\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"1 35 2\"}\n\n"
	for _, end := range []string{"data: [DONE]\n", "data: {\"type\":\"response.failed\"}\n", "data: {\"type\":\"response.incomplete\"}\n", ""} {
		_, err := readFingerprintResponse(strings.NewReader(events + end))
		require.Error(t, err)
	}
	text, err := readFingerprintResponse(strings.NewReader(events + "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"}}\n"))
	require.NoError(t, err)
	require.Equal(t, "1 35 2", text)
}
func TestFingerprintHoldIndependentScheduling(t *testing.T) {
	a := Account{Status: StatusActive, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Schedulable: true}
	require.True(t, a.IsSchedulable())
	for _, n := range []int{1, 2} {
		a.FingerprintHoldCount = n
		require.False(t, a.IsSchedulable())
		require.False(t, a.IsSchedulableForModel("gpt-6.1-sol"))
	}
	a.Schedulable = false
	a.FingerprintHoldCount = 0
	require.False(t, a.IsSchedulable())
}
