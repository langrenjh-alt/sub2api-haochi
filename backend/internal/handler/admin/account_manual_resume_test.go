package admin

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type resumeAdminStub struct {
	*stubAdminService
	resumed int64
}

func (s *resumeAdminStub) ResumeAccountScheduling(ctx context.Context, id int64) (*service.Account, error) {
	s.resumed = id
	return s.stubAdminService.SetAccountSchedulable(ctx, id, true)
}

func TestManualResumeRequiresExplicitAdminClick(t *testing.T) {
	const enable = `{"schedulable":true,"manual_resume":true}`
	for _, tt := range []struct {
		name, method, role, body string
		status                   int
		resumed                  int64
	}{
		{"admin switch", "jwt", "admin", enable, 200, 42},
		{"old switch", "jwt", "admin", `{"schedulable":true}`, 200, 0},
		{"automation", "admin_api_key", "admin", `{"schedulable":true}`, 200, 0},
		{"noninteractive", "admin_api_key", "admin", enable, 403, 0},
		{"user", "jwt", "user", enable, 403, 0},
		{"contradictory", "jwt", "admin", `{"schedulable":false,"manual_resume":true}`, 400, 0},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(rec)
			c.Params = gin.Params{{Key: "id", Value: "42"}}
			c.Set("auth_method", tt.method)
			c.Set(string(middleware.ContextKeyUserRole), tt.role)
			c.Request = httptest.NewRequest("POST", "/api/v1/admin/accounts/42/schedulable", strings.NewReader(tt.body))
			s := &resumeAdminStub{stubAdminService: newStubAdminService()}
			h := &AccountHandler{adminService: s}
			h.SetSchedulable(c)
			require.Equal(t, tt.status, rec.Code, rec.Body.String())
			require.Equal(t, tt.resumed, s.resumed)
		})
	}
}
