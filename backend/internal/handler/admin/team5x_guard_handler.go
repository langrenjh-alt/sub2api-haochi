package admin

import (
	"io"
	"net/http"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *SettingHandler) Team5xGuard(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	ctx := c.Request.Context()
	if c.GetString("user_role") != "admin" || adminaccess.RestrictedFromContext(ctx) != nil {
		response.Error(c, http.StatusForbidden, "Administrator access required")
		return
	}
	var p service.Team5xGuardPolicy
	var err error
	switch c.Request.Method {
	case http.MethodGet:
		p, err = h.settingService.GetTeam5xGuard(ctx)
	case http.MethodPut:
		body, e := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2048))
		if e != nil {
			response.BadRequest(c, "限流设置格式无效")
			return
		}
		p, err = service.DecodeTeam5xGuardPolicy(body)
		if err == nil {
			p, err = h.settingService.UpdateTeam5xGuard(ctx, p)
		}
	default:
		response.Error(c, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, p)
}
