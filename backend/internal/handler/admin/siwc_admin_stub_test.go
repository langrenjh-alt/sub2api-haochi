package admin

import (
	"context"
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Keep the archived production test double aligned with its existing SIWC
// interface. These methods are not part of the runtime implementation.
func (*stubAdminService) SIWCAuthorizeURL(context.Context, int64) (*service.SIWCAuthURLResult, error) {
	return nil, fmt.Errorf("SIWC fixture not configured")
}
func (*stubAdminService) SIWCExchange(context.Context, int64, string, string) (service.SIWCStatusView, error) {
	return service.SIWCStatusView{}, fmt.Errorf("SIWC fixture not configured")
}
func (*stubAdminService) SIWCStatus(context.Context, int64) (service.SIWCStatusView, error) {
	return service.SIWCStatusView{}, fmt.Errorf("SIWC fixture not configured")
}
func (*stubAdminService) SIWCRefresh(context.Context, int64) (service.SIWCStatusView, error) {
	return service.SIWCStatusView{}, fmt.Errorf("SIWC fixture not configured")
}
func (*stubAdminService) SIWCRevoke(context.Context, int64) (bool, error) {
	return false, fmt.Errorf("SIWC fixture not configured")
}
func (*stubAdminService) SIWCProbe(context.Context, int64) (*service.SIWCProbeResult, error) {
	return nil, fmt.Errorf("SIWC fixture not configured")
}
