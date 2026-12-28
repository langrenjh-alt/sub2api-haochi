package admin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestHappyFirstTokenAdminSettingsRoundTrip(t *testing.T) {
	const key = service.SettingKeyHappyFirstTokenSettings
	const settings = `{"enabled":false,"early_ack":true,"delta_mode":false,"min_delay_ms":0,"max_delay_ms":60000,
		"group_overrides":[{"group_id":7,"enabled":true,"min_delay_ms":500,"max_delay_ms":500,"early_ack":null,"delta_mode":false}]}`
	h, repo := newStepUpSwitchTestHandler(t, map[string]string{
		service.SettingKeyOpenAIEarlyStreamEnabled: "true",
		service.SettingKeyOpenAIEarlyStreamMode:    "fixed",
		service.SettingKeyOpenAIEarlyStreamDelayMS: "987",
	})
	check := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
		var body struct {
			Data map[string]json.RawMessage `json:"data"`
		}
		require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
		require.JSONEq(t, settings, string(body.Data[key]))
	}
	check(doUpdateSettings(t, h, map[string]any{key: json.RawMessage(settings)}, nil))
	require.JSONEq(t, settings, repo.values[key])
	require.Equal(t, "true", repo.values[service.SettingKeyOpenAIEarlyStreamEnabled])
	require.Equal(t, "fixed", repo.values[service.SettingKeyOpenAIEarlyStreamMode])
	require.Equal(t, "987", repo.values[service.SettingKeyOpenAIEarlyStreamDelayMS])
	check(doUpdateSettings(t, h, map[string]any{"site_name": "Unrelated"}, nil))
	require.NotContains(t, repo.lastUpdates, key)
	get := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(get)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/settings", nil)
	h.GetSettings(c)
	check(get)
}

func TestHappyFirstTokenAdminSettingsRejectInvalidBeforeSaving(t *testing.T) {
	for _, raw := range []string{
		`{"min_delay_ms":-1}`, `{"max_delay_ms":60001}`, `{"min_delay_ms":2,"max_delay_ms":1}`,
		`{"group_overrides":[{"group_id":0}]}`,
		`{"group_overrides":[{"group_id":-1}]}`,
		`{"group_overrides":[{"group_id":2},{"group_id":2}]}`,
		`{"group_overrides":[{"group_id":1,"min_delay_ms":-1}]}`,
		`{"group_overrides":[{"group_id":1,"max_delay_ms":60001}]}`,
		`{"group_overrides":[{"group_id":1,"min_delay_ms":2,"max_delay_ms":1}]}`,
		`{"group_overrides":[{"group_id":1,"delta_mode":"false"}]}`,
	} {
		h, repo := newStepUpSwitchTestHandler(t, nil)
		rec := doUpdateSettings(t, h, map[string]any{
			service.SettingKeyHappyFirstTokenSettings: json.RawMessage(raw),
			"site_name": "Unrelated",
		}, nil)
		require.Equal(t, http.StatusBadRequest, rec.Code, raw)
		require.Empty(t, repo.lastUpdates)
	}
}

func TestHappyFirstTokenAdminAuditIncludesGroupFlagChanges(t *testing.T) {
	var before, after service.SystemSettings
	const raw = `{"group_overrides":[{"group_id":1,"early_ack":false}]}`
	require.NoError(t, json.Unmarshal([]byte(raw), &before.HappyFirstTokenSettings))
	require.NoError(t, json.Unmarshal([]byte(raw), &after.HappyFirstTokenSettings))
	diff := func() []string { return diffSettings(&before, &after, nil, nil, UpdateSettingsRequest{}) }
	require.NotContains(t, diff(), service.SettingKeyHappyFirstTokenSettings)
	after.HappyFirstTokenSettings.GroupOverrides[0].EarlyAck = nil
	require.Contains(t, diff(), service.SettingKeyHappyFirstTokenSettings)
}
