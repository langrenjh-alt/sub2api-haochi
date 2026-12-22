package service

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestTeam5xStallPolicyValidation(t *testing.T) {
	lo := Team5xStallPolicy{Threshold: 1, MinSamples: 1, Consecutive: 1, Action: "pause", Priority: 1, Concurrency: 1}
	hi := Team5xStallPolicy{Enabled: true, Threshold: 100, MinSamples: 100000, Consecutive: 20, Action: "deprioritize", Priority: 999, Concurrency: 1000}
	for _, p := range []Team5xStallPolicy{lo, hi, DefaultTeam5xStallPolicy()} {
		require.True(t, p.Valid())
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		got, err := DecodeTeam5xStallPolicy(raw)
		require.NoError(t, err)
		require.Equal(t, p, got)
	}
	for _, change := range []func(*Team5xStallPolicy){
		func(p *Team5xStallPolicy) { p.Threshold = 0 }, func(p *Team5xStallPolicy) { p.Threshold = 101 },
		func(p *Team5xStallPolicy) { p.MinSamples = 0 }, func(p *Team5xStallPolicy) { p.MinSamples = 100001 },
		func(p *Team5xStallPolicy) { p.Consecutive = 0 }, func(p *Team5xStallPolicy) { p.Consecutive = 21 },
		func(p *Team5xStallPolicy) { p.Action = "" }, func(p *Team5xStallPolicy) { p.Action = "resume" },
		func(p *Team5xStallPolicy) { p.Priority = 0 }, func(p *Team5xStallPolicy) { p.Priority = 1000 },
		func(p *Team5xStallPolicy) { p.Concurrency = 0 }, func(p *Team5xStallPolicy) { p.Concurrency = 1001 },
	} {
		p := lo
		change(&p)
		require.False(t, p.Valid(), "%+v", p)
		raw, err := json.Marshal(p)
		require.NoError(t, err)
		_, err = DecodeTeam5xStallPolicy(raw)
		require.ErrorIs(t, err, errTeam5xStallInvalid)
	}
}

func TestTeam5xStallPolicyRequiresExactDocument(t *testing.T) {
	raw, err := json.Marshal(DefaultTeam5xStallPolicy())
	require.NoError(t, err)
	var original map[string]any
	require.NoError(t, json.Unmarshal(raw, &original))
	for key := range original {
		for _, invalid := range []any{nil, "false", 0.1} {
			var fields map[string]any
			require.NoError(t, json.Unmarshal(raw, &fields))
			fields[key] = invalid
			body, err := json.Marshal(fields)
			require.NoError(t, err)
			_, err = DecodeTeam5xStallPolicy(body)
			require.Error(t, err, string(body))
			delete(fields, key)
			body, err = json.Marshal(fields)
			require.NoError(t, err)
			_, err = DecodeTeam5xStallPolicy(body)
			require.Error(t, err, string(body))
		}
	}
	for _, invalid := range []string{
		"{}", "null", "[]", string(raw) + "{}", string(raw) + strings.Repeat(" ", 2048),
		`{"enabled":false,` + string(raw[1:]), `{"revision":"manual",` + string(raw[1:]),
		strings.Replace(string(raw), "threshold", "Threshold", 1),
	} {
		_, err = DecodeTeam5xStallPolicy([]byte(invalid))
		require.Error(t, err, invalid)
	}
}

func TestTeam5xStallPolicyLegacyAndCorruptStorage(t *testing.T) {
	want := Team5xStallPolicy{Enabled: true, Threshold: 30, MinSamples: 50, Consecutive: 2, Action: "deprioritize", Priority: 2, Concurrency: 50}
	require.Equal(t, want, DefaultTeam5xStallPolicy())
	for _, raw := range []string{"", "enabled", "enabled-v2", "disabled", "true", "ENABLED"} {
		values := map[string]string{Team5xGuardSettingKey: "enabled"}
		if raw != "" {
			values[Team5xStallGuardSettingKey] = raw
		}
		got, revision, err := ParseTeam5xStallSettings(values)
		require.NoError(t, err)
		require.Empty(t, revision)
		want.Enabled = raw == "enabled" || raw == "enabled-v2"
		require.Equal(t, want, got)
	}
	for _, raw := range []string{"", "{}", "null", `{"threshold":30,"min_samples":50,"consecutive":2,"action":"deprioritize","priority":2,"concurrency":50,"revision":""}`} {
		got, _, err := ParseTeam5xStallSettings(map[string]string{
			Team5xStallGuardSettingKey: "enabled", Team5xStallPolicySettingKey: raw,
		})
		require.ErrorIs(t, err, errTeam5xStallUnavailable)
		require.False(t, got.Enabled)
	}
}
