//go:build unit

package repository

import (
	"context"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/stretchr/testify/require"
)

// Verify one batch per source, the cross-midnight cutoff and nullable samples.
func TestAccountDayQueries(t *testing.T) {
	db, mock := newSQLMock(t)
	repo := newUsageLogRepositoryWithSQL(nil, db)
	ctx := context.Background()
	day := time.Date(2026, 12, 22, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	now := day.Add(2 * time.Minute)
	from := day.Add(-3 * time.Minute)
	ids := []int64{1, 2}

	mock.ExpectQuery(`(?s)FROM usage_logs.*created_at >= LEAST.*created_at < \$4.*AVG\(output_tokens.*percentile_cont`).
		WithArgs("{1,2}", day, from, now, 1, 2, 3, 4, now.Add(-10*time.Minute)).
		WillReturnRows(sqlmock.NewRows([]string{"account_id", "requests", "tokens", "cost", "standard_cost", "user_cost", "avg_tps", "cache", "success5m", "successToday", "stall_total", "hits", "last_at", "median_tail_ms"}).
			AddRow(1, 3, 200, 1, 2, 3, 27.4, 63.7, 5, 3, 6, 2, from, 25.5).
			AddRow(2, 0, 0, 0, 0, 0, nil, nil, 1, 0, 0, 0, nil, nil))
	mock.ExpectQuery(`(?s)COUNT\(DISTINCT failure_id\).*status_code >= 400 AND NOT is_count_tokens.*FROM ops_error_logs.*created_at >= LEAST.*error_owner = 'provider' AND NOT is_business_limited`).
		WithArgs("{1,2}", day, from, now).
		WillReturnRows(sqlmock.NewRows([]string{"account_id", "upstream", "failure5m", "failureToday"}).AddRow(1, 5, 4, 2))
	usage, err := repo.GetAccountDayUsageBatch(ctx, ids, day, now)
	require.NoError(t, err)
	require.Equal(t, int64(5), usage[1].Successes5m)
	require.Equal(t, int64(3), usage[1].SuccessesToday)
	require.Equal(t, 27.4, *usage[1].AverageTPS)
	require.Equal(t, 63.7, *usage[1].CacheHitPct)
	require.Equal(t, int64(6), usage[1].StallTotal10m)
	require.Equal(t, int64(2), usage[1].StallHits10m)
	require.Equal(t, from, *usage[1].StallLastAt)
	require.Equal(t, 25.5, *usage[1].StallMedianTailMs)
	require.Nil(t, usage[2].StallLastAt)
	require.Nil(t, usage[2].StallMedianTailMs)
	require.Nil(t, usage[2].AverageTPS)
	require.Nil(t, usage[2].CacheHitPct)
	fail, err := repo.GetAccountDayErrorsBatch(ctx, ids, day, now)
	require.NoError(t, err)
	require.Equal(t, int64(5), fail[1].Upstream)
	require.Equal(t, int64(4), fail[1].Failed5m)
	require.Equal(t, int64(2), fail[1].FailedToday)
	require.NoError(t, mock.ExpectationsWereMet())
}
