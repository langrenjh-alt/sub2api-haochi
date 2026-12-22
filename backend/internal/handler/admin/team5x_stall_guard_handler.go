package admin

import (
	"io"
	"net/http"
	"strconv"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func allowTeam5xStallAdmin(c *gin.Context) bool {
	c.Header("Cache-Control", "no-store")
	if c.GetString("user_role") != "admin" || adminaccess.RestrictedFromContext(c.Request.Context()) != nil {
		response.Forbidden(c, "Administrator access required")
		return false
	}
	return true
}

func (h *SettingHandler) Team5xStallGuard(c *gin.Context) {
	if !allowTeam5xStallAdmin(c) {
		return
	}
	ctx := c.Request.Context()
	var p service.Team5xStallPolicy
	var err error
	switch c.Request.Method {
	case http.MethodGet:
		p, err = h.settingService.GetTeam5xStallGuard(ctx)
	case http.MethodPut:
		body, readErr := io.ReadAll(http.MaxBytesReader(c.Writer, c.Request.Body, 2048))
		if readErr != nil {
			response.BadRequest(c, "憋字设置格式无效")
			return
		}
		p, err = service.DecodeTeam5xStallPolicy(body)
		if err == nil {
			err = h.settingService.UpdateTeam5xStallGuard(ctx, p)
		}
	default:
		response.Error(c, http.StatusMethodNotAllowed, "Method not allowed")
		return
	}
	if !response.ErrorFrom(c, err) {
		response.Success(c, p)
	}
}

func (h *AccountHandler) RestoreTeam5xStallPriority(c *gin.Context) {
	if !allowTeam5xStallAdmin(c) {
		return
	}
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return
	}
	restored, err := h.rateLimitService.RestoreTeam5xStallPriority(c.Request.Context(), id)
	if !response.ErrorFrom(c, err) {
		response.Success(c, gin.H{"restored": restored})
	}
}
