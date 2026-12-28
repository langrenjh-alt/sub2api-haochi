package service

import (
	"context"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/stretchr/testify/require"
)

func TestHappyFirstTokenMissingOrInvalidDefaultsToDisabled(t *testing.T) {
	want := HappyFirstTokenSettings{MinDelayMS: 1200, MaxDelayMS: 2500, GroupOverrides: []HappyFirstTokenGroupOverride{}}
	for _, raw := range []string{
		"", "null", "{", `{"enabled":true,"min_delay_ms":-1}`,
		`{"enabled":true,"group_overrides":[{"group_id":1},{"group_id":1}]}`,
	} {
		require.Equal(t, want, parseHappyFirstTokenSettings(raw), raw)
	}
}

func TestHappyFirstTokenCachedResolutionAndRefresh(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	ctx := context.Background()
	repo := &gatewayTTLSettingRepo{data: map[string]string{
		SettingKeyHappyFirstTokenSettings: `{
			"enabled":false, "early_ack":true, "delta_mode":true,
			"min_delay_ms":60000, "max_delay_ms":60000,
			"group_overrides":[
				{"group_id":1,"enabled":true,"min_delay_ms":0,"max_delay_ms":0},
				{"group_id":2,"enabled":true,"min_delay_ms":500,"max_delay_ms":500,"early_ack":false,"delta_mode":null},
				{"group_id":3,"enabled":true,"min_delay_ms":60000,"max_delay_ms":60000,"early_ack":null,"delta_mode":false},
				{"group_id":4,"enabled":false,"min_delay_ms":0,"max_delay_ms":0}
			]
		}`,
	}}
	svc := NewSettingService(repo, &config.Config{})
	gateway := &OpenAIGatewayService{settingService: svc}
	check := func(group int64, wantEnabled, wantEarly, wantDelta bool, wantDelay int) {
		t.Helper()
		enabled, early, delta, delay := gateway.ResolveHappyFirstToken(ctx, group)
		require.Equal(t, wantEnabled, enabled)
		require.Equal(t, wantEarly, early)
		require.Equal(t, wantDelta, delta)
		require.Equal(t, wantDelay, delay)
	}
	check(0, false, false, false, 0)
	check(99, false, false, false, 0)
	check(1, true, true, true, 0)
	check(2, true, false, true, 500)
	check(3, true, true, false, 60000)

	settings, err := svc.GetAllSettings(ctx)
	require.NoError(t, err)
	delete(repo.data, SettingKeyHappyFirstTokenSettings)
	check(1, true, true, true, 0) // cached between requests
	settings.HappyFirstTokenSettings.Enabled = true
	settings.HappyFirstTokenSettings.EarlyAck = false
	require.NoError(t, svc.UpdateSettings(ctx, settings))
	check(0, true, false, true, 60000)
	check(99, true, false, true, 60000)
	check(4, false, false, false, 0)
	// The saved snapshot does not retain mutable pointers from the writer.
	*settings.HappyFirstTokenSettings.GroupOverrides[1].EarlyAck = true
	check(2, true, false, true, 500)
}

func TestHappyFirstTokenSamplesInclusiveDelay(t *testing.T) {
	resetGatewayForwardingSettingsCacheForTest(t)
	repo := &gatewayTTLSettingRepo{data: map[string]string{
		SettingKeyHappyFirstTokenSettings: `{"enabled":true,"min_delay_ms":59999,"max_delay_ms":60000}`,
	}}
	gateway := &OpenAIGatewayService{settingService: NewSettingService(repo, &config.Config{})}
	seen := map[int]bool{}
	for i := 0; i < 128; i++ {
		enabled, _, _, delay := gateway.ResolveHappyFirstToken(context.Background(), 0)
		require.True(t, enabled)
		seen[delay] = true
	}
	require.Equal(t, map[int]bool{59999: true, 60000: true}, seen)
}
