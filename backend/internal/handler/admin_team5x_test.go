package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const team5xNow = 1800000000
const team5xFixture = `{
	"generated_at":1800000000,"group_id":2,"total_accounts":142,"ready_accounts":12,
	"slots_total":640,"slots_used":652,"slots_free":15,"sampled_accounts":12,
	"remaining_seats":3.5,"burn_per_hour":14,"window_seconds":900,"eta_seconds":900,
	"exhaust_at":1800000900,"replenish_at":1799999100,"alert_minutes":30,
	"status":"low","push_enabled":true,"last_alert_at":null
}`

func team5xRequest(dir, role string, principal *adminaccess.Principal, now int64) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/admin/team5x?file=history.json", nil)
	c.Set("user_role", role)
	if principal != nil {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), principal))
	}
	serveTeam5x(c, dir, now)
	return w
}

func TestTeam5xAdminBoundary(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "summary.json"), []byte(team5xFixture), 0600))
	for _, tc := range []struct {
		name, role string
		principal  *adminaccess.Principal
		code       int
	}{
		{"anonymous", "", nil, 403},
		{"user", "user", nil, 403},
		{"restricted_key", "admin", &adminaccess.Principal{}, 403},
		{"admin", "admin", nil, 200},
		{"full_access_key", "admin", &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := team5xRequest(dir, tc.role, tc.principal, team5xNow)
			require.Equal(t, tc.code, w.Code)
			require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
			if tc.code == 200 {
				require.JSONEq(t, `{"code":0,"message":"success","data":`+team5xFixture+`}`, w.Body.String())
			}
		})
	}
}

func TestTeam5xStaleBoundaries(t *testing.T) {
	dir := t.TempDir()
	require.NoError(t, os.WriteFile(filepath.Join(dir, "summary.json"), []byte(team5xFixture), 0600))
	for _, age := range []int64{-11, -10, 0, 100, 101} {
		w := team5xRequest(dir, "admin", nil, team5xNow+age)
		require.Equal(t, 200, w.Code)
		var result struct {
			Data team5xSummary `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &result))
		s := result.Data
		require.EqualValues(t, team5xNow, s.GeneratedAt)
		if age < -10 || age > 100 {
			require.Equal(t, "stale", s.Status)
			require.Nil(t, s.BurnPerHour)
			require.Nil(t, s.ETASeconds)
			require.Nil(t, s.ExhaustAt)
			require.Nil(t, s.ReplenishAt)
		} else {
			require.Equal(t, "low", s.Status)
			require.NotNil(t, s.ETASeconds)
		}
	}
}

func TestTeam5xWarming(t *testing.T) {
	dir := t.TempDir()
	var s team5xSummary
	require.NoError(t, json.Unmarshal([]byte(team5xFixture), &s))
	s.Status = "warming"
	s.BurnPerHour, s.ETASeconds, s.ExhaustAt, s.ReplenishAt = nil, nil, nil, nil
	b, err := json.Marshal(s)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "summary.json"), b, 0600))
	w := team5xRequest(dir, "admin", nil, team5xNow)
	require.Equal(t, 200, w.Code)
	require.JSONEq(t, `{"code":0,"message":"success","data":`+string(b)+`}`, w.Body.String())
}

func TestTeam5xInvalidFiles(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "summary.json")
	invalid := func() {
		t.Helper()
		w := team5xRequest(dir, "admin", nil, team5xNow)
		require.Equal(t, 503, w.Code)
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.NotContains(t, w.Body.String(), "secret")
		require.NotContains(t, w.Body.String(), dir)
	}
	invalid()
	require.NoError(t, os.Mkdir(file, 0700))
	invalid()
	require.NoError(t, os.Remove(file))
	for _, body := range []string{
		"", "null", "{}", team5xFixture + " {}", team5xFixture + strings.Repeat(" ", team5xMaxBytes),
		strings.Replace(team5xFixture, `"slots_used":652`, `"slots_used":null`, 1),
		strings.Replace(team5xFixture, `"ready_accounts":12`, `"ready_accounts":11`, 1),
		strings.Replace(team5xFixture, `"slots_free":15`, `"slots_free":-1`, 1),
		strings.Replace(team5xFixture, `"eta_seconds":900`, `"eta_seconds":null`, 1),
		strings.Replace(team5xFixture, `"last_alert_at":null`, `"secret":"private"`, 1),
		strings.Replace(team5xFixture, `"low"`, `"unknown"`, 1),
	} {
		require.NoError(t, os.WriteFile(file, []byte(body), 0600))
		invalid()
	}
}

func TestTeam5xSymlink(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, "other.json")
	require.NoError(t, os.WriteFile(other, []byte(team5xFixture), 0600))
	if err := os.Symlink(other, filepath.Join(dir, "summary.json")); err != nil {
		t.Skipf("symlink not supported: %v", err)
	}
	require.Equal(t, 503, team5xRequest(dir, "admin", nil, team5xNow).Code)
}
