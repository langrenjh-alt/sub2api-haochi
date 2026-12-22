package admin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

const stallAdminBody = `{"enabled":false,"threshold":42,"min_samples":100,"consecutive":3,"action":"pause","priority":9,"concurrency":25}`

type stallAdminSettings struct {
	service.SettingRepository
	values map[string]string
	group  string
}

func (s *stallAdminSettings) GetByID(_ context.Context, id int64) (*service.Group, error) {
	return &service.Group{ID: id, Platform: service.PlatformOpenAI, Name: s.group}, nil
}

func (s *stallAdminSettings) GetMultiple(_ context.Context, keys []string) (map[string]string, error) {
	return s.values, nil
}

func (s *stallAdminSettings) SetTeam5xStallSettings(_ context.Context, enabled bool, policy string) error {
	marker := "disabled"
	if enabled {
		marker = "enabled-v2"
	}
	s.values[service.Team5xStallGuardSettingKey] = marker
	s.values[service.Team5xStallPolicySettingKey] = policy
	return nil
}

type stallRestoreAccounts struct {
	service.AccountRepository
	ids []int64
}

func (s *stallRestoreAccounts) RestoreTeam5xStallPriority(_ context.Context, id int64) (bool, error) {
	s.ids = append(s.ids, id)
	return len(s.ids) == 1, nil
}

func TestTeam5xStallGuardAdminAPI(t *testing.T) {
	settings := &stallAdminSettings{group: "Team5x", values: map[string]string{service.Team5xStallGuardSettingKey: "enabled"}}
	s := service.NewSettingService(settings, nil)
	s.SetDefaultSubscriptionGroupReader(settings)
	guard := &SettingHandler{settingService: s}
	accounts := &stallRestoreAccounts{}
	restore := &AccountHandler{rateLimitService: service.NewRateLimitService(accounts, nil, nil, nil, nil)}
	request := func(method, body, id, role string, limited bool, status int) string {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("user_role", role)
		c.Request = httptest.NewRequest(method, "/api/v1/admin/team5x/stall-guard", strings.NewReader(body))
		if limited {
			ctx := adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{})
			c.Request = c.Request.WithContext(ctx)
		}
		if method == http.MethodPost {
			c.Params = gin.Params{{Key: "id", Value: id}}
			restore.RestoreTeam5xStallPriority(c)
		} else {
			guard.Team5xStallGuard(c)
		}
		require.Equal(t, "no-store", w.Header().Get("Cache-Control"))
		require.Equal(t, status, w.Code, w.Body.String())
		return w.Body.String()
	}
	for _, method := range []string{"GET", "PUT", "POST"} {
		request(method, stallAdminBody, "17", "user", false, 403)
		request(method, stallAdminBody, "17", "admin", true, 403)
	}
	request("PUT", "{}", "", "admin", false, 400)
	request("PUT", stallAdminBody+strings.Repeat(" ", 2048), "", "admin", false, 400)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"enabled":true,"threshold":30,"min_samples":50,"consecutive":2,"action":"deprioritize","priority":2,"concurrency":50}}`,
		request("GET", "", "", "admin", false, 200))
	require.Len(t, settings.values, 1, "GET must not create settings")
	for _, method := range []string{"PUT", "GET"} {
		require.JSONEq(t, `{"code":0,"message":"success","data":`+stallAdminBody+`}`,
			request(method, stallAdminBody, "", "admin", false, 200))
	}
	settings.group = "other"
	request("GET", "", "", "admin", false, 404)
	request("PUT", stallAdminBody, "", "admin", false, 404)
	for _, bad := range []string{"0", "-1", "bad", "9223372036854775808"} {
		request("POST", "", bad, "admin", false, 400)
	}
	require.Empty(t, accounts.ids)
	require.JSONEq(t, `{"code":0,"message":"success","data":{"restored":true}}`,
		request("POST", "", "17", "admin", false, 200))
	require.JSONEq(t, `{"code":0,"message":"success","data":{"restored":false}}`,
		request("POST", "", "17", "admin", false, 200))
	require.Equal(t, []int64{17, 17}, accounts.ids)
}
