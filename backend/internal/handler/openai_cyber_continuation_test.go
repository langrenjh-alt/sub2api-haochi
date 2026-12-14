package handler

import (
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestCyberReviewContinuationOps(t *testing.T) {
	for _, key := range []string{service.CyberContinuationResponse, service.CyberContinuationReplay, service.CyberContinuationMixed, service.CyberContinuationChain} {
		entry := buildCyberSessionBlockedOpsEntry(cyberPolicyOpsErrorMeta{SessionBlockKey: key})
		require.Equal(t, "cyber_policy_session_blocked", entry.ErrorType)
		require.Equal(t, "continuation="+key, entry.ErrorBody)
		require.Equal(t, "gateway_local", entry.ErrorSource)
	}
}
