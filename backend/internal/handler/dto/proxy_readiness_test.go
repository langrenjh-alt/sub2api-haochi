package dto

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestAdminProxyReadinessMapping(t *testing.T) {
	now := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
	p := &service.Proxy{Kind: service.ProxyKindLocalIPv6, Status: "active", ReadinessStatus: "pending", ReadinessAttempts: 2, ReadinessNextCheckAt: &now, ReadinessLastError: "timeout"}
	data, err := json.Marshal(ProxyFromServiceAdmin(p))
	require.NoError(t, err)
	for _, want := range []string{`"readiness_status":"pending"`, `"readiness_attempts":2`, `"readiness_last_error":"timeout"`, `"readiness_next_check_at":"2026-12-15T00:00:00Z"`} {
		require.True(t, strings.Contains(string(data), want), want)
	}
	p.ReadinessStatus = "ready"
	p.ReadinessReadyAt = &now
	mapped := ProxyWithAccountCountFromServiceAdmin(&service.ProxyWithAccountCount{Proxy: *p})
	require.Equal(t, "ready", mapped.ReadinessStatus)
	require.Equal(t, &now, mapped.ReadinessReadyAt)
	require.Nil(t, ProxyFromServiceAdmin(nil))
}
