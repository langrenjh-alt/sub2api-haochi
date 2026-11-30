package admin

import (
	"context"
	"github.com/Wei-Shaw/sub2api/internal/handler/dto"
	"github.com/Wei-Shaw/sub2api/internal/pkg/response"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
)

func (h *ProxyHandler) LocalIPv6Status(c *gin.Context) {
	manager, ok := h.adminService.(service.LocalIPv6Admin)
	if !ok {
		response.Success(c, gin.H{"enabled": false, "max_batch": 200})
		return
	}
	status, err := manager.LocalIPv6Status(c.Request.Context())
	if err != nil {
		response.ErrorFrom(c, err)
		return
	}
	response.Success(c, status)
}
func (h *ProxyHandler) CreateLocalIPv6Batch(c *gin.Context) {
	manager, ok := h.adminService.(service.LocalIPv6Admin)
	if !ok {
		response.Error(c, 503, "local IPv6 management is not configured")
		return
	}
	var req struct {
		Count      int    `json:"count" binding:"required,min=1,max=200"`
		NamePrefix string `json:"name_prefix" binding:"max=40"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		response.BadRequest(c, "Invalid request: "+err.Error())
		return
	}
	executeAdminIdempotentJSON(c, "admin.proxies.local_ipv6_batch", req, service.DefaultWriteIdempotencyTTL(), func(ctx context.Context) (any, error) {
		items, err := manager.CreateLocalIPv6Batch(ctx, req.Count, req.NamePrefix)
		if err != nil {
			return nil, err
		}
		out := make([]dto.AdminProxy, 0, len(items))
		for i := range items {
			out = append(out, *dto.ProxyFromServiceAdmin(&items[i]))
		}
		return out, nil
	})
}
