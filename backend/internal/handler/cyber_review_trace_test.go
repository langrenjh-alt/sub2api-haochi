package handler

import (
	"context"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
	"net/http/httptest"
	"testing"
)

func TestCyberReviewIsolatedByTurn(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("POST", "/v1/responses", nil)
	require.Nil(t, takeCyberReview(c, nil, 0))
	ctx1 := beginCyberReview(c)
	a, ok := c.Get(cyberReviewTraceKey)
	require.True(t, ok)
	require.NotNil(t, a)
	require.NotEqual(t, context.Background(), ctx1)
	beginCyberReview(c)
	b, _ := c.Get(cyberReviewTraceKey)
	require.NotSame(t, a, b)
	clearCyberPolicyTurnState(c)
	trace, _ := c.Get(cyberReviewTraceKey)
	require.Nil(t, trace)
	require.Nil(t, takeCyberReview(c, []byte(`{"input":"followup"}`), 101))
}
