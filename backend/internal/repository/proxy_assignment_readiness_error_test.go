package repository

import (
	"fmt"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
	"github.com/stretchr/testify/require"
	"testing"
)

func TestProxyReadinessDatabaseErrorTranslation(t *testing.T) {
	e := &pq.Error{Code: "23514", Constraint: "accounts_proxy_readiness_check"}
	require.ErrorIs(t, translatePersistenceError(fmt.Errorf("wrapped: %w", e), nil, nil), service.ErrProxyNotReady)
	bound := &pq.Error{Code: "23514", Constraint: "proxies_local_ipv6_bound_address_check"}
	require.ErrorIs(t, translatePersistenceError(bound, nil, nil), service.ErrProxyInUse)
	other := &pq.Error{Code: "23514", Constraint: "unrelated_check"}
	require.Same(t, other, translatePersistenceError(other, nil, nil))
}
