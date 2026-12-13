package middleware

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)// SIWCResponsesOnly enforces the SIWC group contract at ingress: such groups
// only serve the Responses endpoint. Every other OpenAI-compatible endpoint is
// rejected before scheduling instead of surfacing a misleading "no account"
// error.
func SIWCResponsesOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		apiKey, ok := GetAPIKeyFromContext(c)
		if !ok || apiKey == nil || apiKey.Group == nil || !apiKey.Group.SIWCEnabled {
			c.Next()
			return
		}
		if service.IsOpenAIResponsesEndpointPath(c) {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(400, gin.H{"error": gin.H{
			"type":    "invalid_request_error",
			"code":    "siwc_route_not_supported",
			"message": "SIWC groups only support POST /v1/responses",
		}})
	}
}
