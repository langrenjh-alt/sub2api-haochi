package dto

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupIPRotationAdminOnly(t *testing.T) {
	g := &service.Group{ID: 10, IPRotation: service.IPRotation{Enabled: true, IntervalMinutes: 7, Strategy: "least_used"}}
	raw, err := json.Marshal(GroupFromServiceAdmin(g))
	require.NoError(t, err)
	var got map[string]any
	require.NoError(t, json.Unmarshal(raw, &got))
	require.Equal(t, map[string]any{"enabled": true, "interval_minutes": float64(7), "strategy": "least_used"}, got["ip_rotation"])
	raw, err = json.Marshal(GroupFromService(g))
	require.NoError(t, err)
	var public map[string]any
	require.NoError(t, json.Unmarshal(raw, &public))
	require.NotContains(t, public, "ip_rotation")
}
