package admin

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/gin-gonic/gin"
)

// SIWC (Sign in with ChatGPT) account authorization endpoints.
//
// These routes live under /admin/openai/accounts/:id/siwc/* and let an operator
// authorize one ChatGPT account against the SIWC dynamic client, then inspect,
// refresh or revoke the resulting token set. Inference routing is controlled by
// the group-level siwc switch, not by these endpoints.

func siwcAccountID(c *gin.Context) (int64, bool) {
	id, err := strconv.ParseInt(c.Param("id"), 10, 64)
	if err != nil || id <= 0 {
		response.BadRequest(c, "Invalid account ID")
		return 0, false
	}
	return id, true
}

// SIWCStatus GET /admin/openai/accounts/:id/siwc
func (h *OpenAIOAuthHandler) SIWCStatus(c *gin.Context) {
	id, ok := siwcAccountID(c)
	if !ok {
		return
	}
	status, err := h.adminService.SIWCStatus(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, status)
}

// SIWCAuthorize POST /admin/openai/accounts/:id/siwc/authorize
func (h *OpenAIOAuthHandler) SIWCAuthorize(c *gin.Context) {
	id, ok := siwcAccountID(c)
	if !ok {
		return
	}
	result, err := h.adminService.SIWCAuthorizeURL(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}

// SIWCExchange POST /admin/openai/accounts/:id/siwc/exchange
func (h *OpenAIOAuthHandler) SIWCExchange(c *gin.Context) {
	id, ok := siwcAccountID(c)
	if !ok {
		return
	}
	var req struct {
		SessionID string `json:"session_id"`
		Callback  string `json:"callback_url"`
		Code      string `json:"code"`
		State     string `json:"state"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request body: "+err.Error())
		return
	}
	callback := strings.TrimSpace(req.Callback)
	if callback == "" && strings.TrimSpace(req.Code) != "" {
		callback = "code=" + strings.TrimSpace(req.Code) + "&state=" + strings.TrimSpace(req.State)
	}
	if callback == "" {
		response.BadRequest(c, "callback_url (or code + state) is required")
		return
	}
	status, err := h.adminService.SIWCExchange(c.Request.Context(), id, strings.TrimSpace(req.SessionID), callback)
	if err != nil {
		// Return the status view together with the error when available so the
		// UI can show whether the registration client was retained.
		c.JSON(http.StatusBadRequest, gin.H{
			"error":  gin.H{"message": err.Error()},
			"status": status,
		})
		return
	}
	response.Success(c, status)
}

// SIWCRefresh POST /admin/openai/accounts/:id/siwc/refresh
func (h *OpenAIOAuthHandler) SIWCRefresh(c *gin.Context) {
	id, ok := siwcAccountID(c)
	if !ok {
		return
	}
	status, err := h.adminService.SIWCRefresh(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, status)
}

// SIWCRevoke DELETE /admin/openai/accounts/:id/siwc
func (h *OpenAIOAuthHandler) SIWCRevoke(c *gin.Context) {
	id, ok := siwcAccountID(c)
	if !ok {
		return
	}
	remoteRevoked, err := h.adminService.SIWCRevoke(c.Request.Context(), id)
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, gin.H{"remote_revoked": remoteRevoked})
}

// SIWCProbe POST /admin/openai/accounts/:id/siwc/probe
func (h *OpenAIOAuthHandler) SIWCProbe(c *gin.Context) {
	id, ok := siwcAccountID(c)
	if !ok {
		return
	}
	result, err := h.adminService.SIWCProbe(c.Request.Context(), id)
	if err != nil {
		if result != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": gin.H{"message": err.Error()}, "probe": result})
			return
		}
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, result)
}
