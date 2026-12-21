package admin

import (
	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/gin-gonic/gin"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTeam5xGuardAdminOnly(t *testing.T) {
	for _, x := range []struct {
		role, method string
		limited      bool
		want         int
	}{
		{"user", "GET", false, 403}, {"user", "PUT", false, 403}, {"admin", "GET", true, 403}, {"admin", "PUT", true, 403}, {"admin", "PUT", false, 400},
	} {
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Set("user_role", x.role)
		c.Request = httptest.NewRequest(x.method, "/api/v1/admin/team5x/429-guard", strings.NewReader("{}"))
		if x.limited {
			c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), &adminaccess.Principal{}))
		}
		(&SettingHandler{}).Team5xGuard(c)
		if w.Code != x.want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal(x, w.Code)
		}
	}
}
