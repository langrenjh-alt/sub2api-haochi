package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestTeam5xStallResumeProtectedExtra(t *testing.T) {
	repo := newAccountRepositoryWithSQL(nil, nil, nil)
	ctx := context.Background()
	// A stale patch cannot manufacture or clear a hold, even during a bulk edit.
	for _, marker := range []any{nil, map[string]any{"resumed_at": "forged"}} {
		patch := map[string]any{service.Team5xStallGuardExtraKey: marker}
		require.NoError(t, repo.UpdateExtra(ctx, 1, patch))
		n, err := repo.BulkUpdate(ctx, []int64{1}, service.AccountBulkUpdate{Extra: patch})
		require.NoError(t, err)
		require.Zero(t, n)
		require.Contains(t, patch, service.Team5xStallGuardExtraKey)
	}
}

func TestTeam5xStallResumePostgres(t *testing.T) {
	dsn := os.Getenv("TEAM5X_GUARD_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL only")
	}
	schema := fmt.Sprintf("stall_resume_%d", time.Now().UnixNano())
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	exec := func(q string) {
		t.Helper()
		_, err := db.ExecContext(ctx, q)
		require.NoError(t, err)
	}
	check := func(q string) {
		t.Helper()
		var ok bool
		require.NoError(t, db.QueryRowContext(ctx, q).Scan(&ok))
		require.True(t, ok, q)
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec(`CREATE TABLE accounts(id bigint PRIMARY KEY, extra jsonb DEFAULT '{}', updated_at timestamptz, deleted_at timestamptz,
 status text DEFAULT 'active', schedulable bool DEFAULT true, auto_pause_on_expired bool DEFAULT false, expires_at timestamptz,
 fingerprint_hold_count int DEFAULT 0, rate_limit_monitor_permanent bool DEFAULT false, rate_limit_monitor_until timestamptz,
 rate_limit_monitor_saved_schedulable bool);
CREATE TABLE fingerprint_jobs(account_id bigint, lease text, history jsonb);
CREATE TABLE scheduler_outbox(event_type text, account_id bigint, group_id bigint, payload jsonb, dedup_key text UNIQUE);`)
	migration, err := os.ReadFile("../../migrations/263_fingerprint_manual_scheduling.sql")
	require.NoError(t, err)
	exec(string(migration))
	exec(`INSERT INTO accounts(id) SELECT generate_series(1,4);
UPDATE accounts SET manual_schedulable=false, extra='{"team5x_stall_guard":{"hits":7},"untouched":1}' WHERE id<=3;
UPDATE accounts SET fingerprint_hold_count=1 WHERE id=2;
UPDATE accounts SET rate_limit_monitor_permanent=true WHERE id=3;`)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newAccountRepositoryWithSQL(client, db, nil)
	require.NoError(t, repo.SetSchedulable(ctx, 1, false))
	check(`SELECT NOT manual_schedulable AND NOT schedulable
 AND extra->'team5x_stall_guard' ? 'manual_off_at' AND NOT (extra->'team5x_stall_guard' ? 'resumed_at')
 FROM accounts WHERE id=1`)
	require.NoError(t, repo.SetSchedulable(ctx, 1, true))
	check(`SELECT manual_schedulable AND schedulable AND extra ? 'group_429_epoch'
 AND (extra#>>'{team5x_stall_guard,resumed_at}')::timestamptz <= clock_timestamp() FROM accounts WHERE id=1`)
	exec(`CREATE TABLE first_resume AS SELECT extra->'team5x_stall_guard' AS marker FROM accounts WHERE id=1`)
	enable := true
	n, err := repo.BulkUpdate(ctx, []int64{1, 2, 3, 4}, service.AccountBulkUpdate{
		Schedulable: &enable, Extra: map[string]any{"tag": "changed", service.Team5xStallGuardExtraKey: nil},
	})
	require.NoError(t, err)
	require.Equal(t, int64(4), n)
	check(`SELECT extra->'team5x_stall_guard' = (SELECT marker FROM first_resume) FROM accounts WHERE id=1`)
	check(`SELECT bool_and(manual_schedulable AND NOT schedulable AND extra->>'tag'='changed'
 AND extra@>'{"team5x_stall_guard":{"hits":7},"untouched":1}' AND extra->'team5x_stall_guard' ? 'resumed_at')
 FROM accounts WHERE id IN (2,3)`)
	check(`SELECT schedulable AND NOT (extra ? 'team5x_stall_guard') FROM accounts WHERE id=4`)
}
