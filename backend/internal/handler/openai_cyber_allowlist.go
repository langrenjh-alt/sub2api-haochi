package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *OpenAIGatewayHandler) cyberPolicyLogOnly(c *gin.Context, apiKey *service.APIKey) bool {
	return h != nil && c != nil && c.Request != nil && h.gatewayService.CyberPolicyLogOnly(c.Request.Context(), apiKey)
}

// Both HTTP and WebSocket admission skip existing blocks for trusted users.
func (h *OpenAIGatewayHandler) findBlockedCyberSessionForAPIKey(c *gin.Context, apiKey *service.APIKey, body []byte) string {
	if apiKey == nil || h.cyberPolicyLogOnly(c, apiKey) {
		return ""
	}
	if key := h.findBlockedContinuation(c, apiKey, body); key != "" {
		return key
	}
	return findBlockedCyberSessionKey(c.Request.Context(), h.gatewayService, apiKey.ID, c, body)
}

func cyberTraceForTurn(c *gin.Context) *service.CyberReviewTrace {
	raw, _ := c.Get(cyberReviewTraceKey)
	trace, _ := raw.(*service.CyberReviewTrace)
	return trace
}
func (h *OpenAIGatewayHandler) findBlockedContinuation(c *gin.Context, key *service.APIKey, body []byte) string {
	return h.gatewayService.FindBlockedCyberContinuation(c.Request.Context(), cyberTraceForTurn(c), key, body)
}
