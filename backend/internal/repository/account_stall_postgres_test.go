//go:build unit

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestAccountStallPostgres(t *testing.T) {
	dsn := os.Getenv("TEAM5X_GUARD_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL only")
	}
	schema := fmt.Sprintf("account_stall_test_%d", time.Now().UnixNano())
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec(`
CREATE TABLE usage_logs (
    account_id bigint, created_at timestamptz, group_id bigint DEFAULT 2,
    model text DEFAULT 'gpt-test', request_type smallint DEFAULT 2,
    input_tokens int DEFAULT 60, output_tokens int DEFAULT 200,
    cache_creation_tokens int DEFAULT 10, cache_read_tokens int DEFAULT 30,
    account_stats_cost numeric DEFAULT 1, account_rate_multiplier numeric DEFAULT 4,
    total_cost numeric DEFAULT 2, actual_cost numeric DEFAULT 3,
    image_count int DEFAULT 0, image_output_tokens int DEFAULT 0, billing_mode text,
    duration_ms int DEFAULT 11000, first_token_ms int DEFAULT 10000, usage_settlement jsonb
)`)

	day := time.Date(2026, 12, 22, 0, 0, 0, 0, time.FixedZone("UTC+8", 8*3600))
	asOf := day.Add(2 * time.Minute)
	// Two hits with tails of 1000 and 101 ms. The newer non-hit must not
	// advance the last hit, and the WS hit uses the settled duration.
	exec(`
INSERT INTO usage_logs (account_id, created_at, request_type, first_token_ms, duration_ms, usage_settlement) VALUES
    (1, $1::timestamptz - interval '10 minutes', 2, 10000, 11000, NULL),
    (1, $1::timestamptz - interval '5 minutes',  2,  9999, 10000, NULL),
    (1, $1::timestamptz - interval '1 minute',   3, 12000, 15000, '{"status":"aggregate","duration_ms":12101}'),
    (1, $1::timestamptz - interval '1 second',   2, 10000, 11001, NULL),
    (3, $1::timestamptz - interval '1 second',   2,  8000, 10000, NULL),
    (4, $1::timestamptz - interval '7 minutes',  2, 10000, 10000, NULL),
    (5, $1::timestamptz - interval '1 minute',   2, 10000, 10000, NULL)`, asOf)

	// Each row would qualify with the defaults. Vary one field at a time.
	var excludedToday int64
	for field, values := range map[string][]any{
		"group_id":            {3},
		"model":               {"other-gpt-test", "gptx"},
		"request_type":        {0, 1, 4},
		"output_tokens":       {199},
		"image_count":         {1},
		"image_output_tokens": {1},
		"billing_mode":        {"image"},
		"first_token_ms":      {nil, 0, -1, 11001},
		"duration_ms":         {nil, 0},
		"usage_settlement": {
			`{"status":"pending"}`, `{"status":"aggregate"}`,
			`{"status":"aggregate","duration_ms":"invalid"}`, `{"status":"aggregate","duration_ms":9999}`,
		},
	} {
		for _, value := range values {
			exec("INSERT INTO usage_logs (account_id, created_at, "+field+") VALUES (2, $1, $2)", day, value)
			excludedToday++
		}
	}
	exec(`INSERT INTO usage_logs (account_id, created_at) VALUES (2, $1), (2, $2)`,
		asOf.Add(-10*time.Minute-time.Microsecond), asOf)

	repo := newUsageLogRepositoryWithSQL(nil, db)
	usage, err := repo.GetAccountDayUsageBatch(ctx, []int64{1, 2, 3, 4}, day, asOf)
	require.NoError(t, err)
	require.Len(t, usage, 4)
	u := usage[1]
	require.Equal(t, int64(4), u.StallTotal10m)
	require.Equal(t, int64(2), u.StallHits10m)
	require.NotNil(t, u.StallLastAt)
	require.True(t, u.StallLastAt.Equal(asOf.Add(-time.Minute)))
	require.NotNil(t, u.StallMedianTailMs)
	require.Equal(t, 550.5, *u.StallMedianTailMs)

	// Only two requests belong to today, three to the five-minute window.
	require.Equal(t, int64(2), u.Requests)
	require.Equal(t, int64(600), u.Tokens)
	require.Equal(t, 8.0, u.Cost)
	require.Equal(t, 4.0, u.StandardCost)
	require.Equal(t, 6.0, u.UserCost)
	require.Equal(t, int64(3), u.Successes5m)
	require.Equal(t, int64(2), u.SuccessesToday)
	require.NotNil(t, u.AverageTPS)
	require.InDelta(t, (200000.0/12101+200000.0/11001)/2, *u.AverageTPS, 1e-9)
	require.NotNil(t, u.CacheHitPct)
	require.Equal(t, 30.0, *u.CacheHitPct)

	require.Equal(t, excludedToday, usage[2].Requests)
	require.Equal(t, excludedToday-1, usage[2].SuccessesToday) // request_type 4 is blocked
	require.Zero(t, usage[2].StallTotal10m)
	require.Equal(t, int64(1), usage[3].StallTotal10m)
	for _, id := range []int64{2, 3} {
		require.Zero(t, usage[id].StallHits10m)
		require.Nil(t, usage[id].StallLastAt)
		require.Nil(t, usage[id].StallMedianTailMs)
	}
	require.Zero(t, usage[4].Requests)
	require.Zero(t, usage[4].Successes5m)
	require.Equal(t, int64(1), usage[4].StallHits10m)
	require.NotNil(t, usage[4].StallMedianTailMs)
	require.Zero(t, *usage[4].StallMedianTailMs)

	// Once today's rows age out, they still contribute to billing.
	later, err := repo.GetAccountDayUsageBatch(ctx, []int64{1}, day, asOf.Add(10*time.Minute))
	require.NoError(t, err)
	require.Equal(t, u.AccountStats, later[1].AccountStats)
	require.Equal(t, u.SuccessesToday, later[1].SuccessesToday)
	require.Zero(t, later[1].Successes5m)
	require.Zero(t, later[1].StallTotal10m)
	require.Zero(t, later[1].StallHits10m)
	require.Nil(t, later[1].StallLastAt)
	require.Nil(t, later[1].StallMedianTailMs)
}
