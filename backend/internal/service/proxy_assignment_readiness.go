package service

import (
	"context"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

// ErrProxyNotReady rejects a new assignment, without disabling an existing account.
var ErrProxyNotReady = infraerrors.Conflict("LOCAL_IPV6_PROXY_PENDING", "本机 IPv6 正在连通性确认，请稍后分配")

// ProxyReadyForAssignment preserves legacy rows and external proxies. Unknown
// nonempty local states fail closed; readiness is independent of admin status.
func ProxyReadyForAssignment(p *Proxy) bool {
	return p != nil && (p.Kind != ProxyKindLocalIPv6 || p.ReadinessStatus == "" || p.ReadinessStatus == ProxyReadinessReady)
}

// The database trigger is the final same-transaction guard for every writer
// (including CRS, imports, rotation and concurrent readiness/address changes).
// This preflight provides a useful conflict before account side effects start.
func validateProxyAssignmentReadiness(ctx context.Context, repo ProxyRepository, id *int64) error {
	if id == nil || *id == 0 {
		return nil
	}
	if *id < 0 {
		return infraerrors.BadRequest("PROXY_SELECTION_INVALID", "代理 ID 无效")
	}
	if repo == nil {
		return infraerrors.New(503, "PROXY_REPOSITORY_UNAVAILABLE", "代理服务暂时不可用")
	}
	p, err := repo.GetByID(ctx, *id)
	if err != nil {
		return err
	}
	if p == nil {
		return ErrProxyNotFound
	}
	if !ProxyReadyForAssignment(p) {
		return ErrProxyNotReady
	}
	return nil
}
