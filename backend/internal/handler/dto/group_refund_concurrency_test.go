package dto

import (
	"encoding/json"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupRefundConcurrencyAdminRoundTrip(t *testing.T) {
	group := &service.Group{ID: 10, RefundConcurrencyEnabled: true, RefundConcurrencyNewRequestPercent: 75}
	encoded, err := json.Marshal(GroupFromServiceAdmin(group))
	require.NoError(t, err)
	var result map[string]any
	require.NoError(t, json.Unmarshal(encoded, &result))
	require.Equal(t, true, result["refund_concurrency_enabled"])
	require.EqualValues(t, 75, result["refund_concurrency_new_request_percent"])
}
