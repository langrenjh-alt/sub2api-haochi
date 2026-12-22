//go:build unit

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

// Run only with an explicit isolated DSN and real scheduling triggers.
func TestTeam5xStallGuardPostgres(t *testing.T) {
	dsn := os.Getenv("TEAM5X_GUARD_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL only")
	}
	schema := fmt.Sprintf("stall_guard_%d", time.Now().UnixNano())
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
		var valid bool
		require.NoError(t, db.QueryRow(q).Scan(&valid))
		require.True(t, valid, q)
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec(`
CREATE TABLE groups (id bigint PRIMARY KEY, name text, platform text DEFAULT 'openai', status text DEFAULT 'active', deleted_at timestamptz);
CREATE TABLE accounts(id bigint PRIMARY KEY, priority int DEFAULT 1, concurrency int DEFAULT 50, extra jsonb DEFAULT '{"other":true}', updated_at timestamptz, deleted_at timestamptz,
 platform text DEFAULT 'openai', type text DEFAULT 'oauth', parent_account_id bigint, created_at timestamptz DEFAULT now()-interval '1 hour',
 status text DEFAULT 'active', schedulable bool DEFAULT true, auto_pause_on_expired bool DEFAULT false, expires_at timestamptz,
 fingerprint_hold_count int DEFAULT 0, rate_limit_monitor_permanent bool DEFAULT false, rate_limit_monitor_until timestamptz,
 rate_limit_monitor_saved_schedulable bool);
CREATE TABLE account_groups(account_id bigint REFERENCES accounts(id),group_id bigint REFERENCES groups(id), PRIMARY KEY(account_id,group_id));
CREATE TABLE fingerprint_jobs(account_id bigint, lease text, history jsonb);
CREATE TABLE scheduler_outbox(event_type text, account_id bigint, group_id bigint, payload jsonb, dedup_key text UNIQUE);
CREATE TABLE settings(key text PRIMARY KEY,value text);
CREATE TABLE usage_logs(account_id bigint, created_at timestamptz DEFAULT now()-interval '2 minutes',
 group_id bigint DEFAULT 2, request_type smallint DEFAULT 2, model text DEFAULT 'gpt-test',
 output_tokens int DEFAULT 200, image_count int DEFAULT 0, image_output_tokens int DEFAULT 0, billing_mode text,
 first_token_ms int DEFAULT 10000, duration_ms int DEFAULT 10500, usage_settlement jsonb);
`)
	mig, err := os.ReadFile("../../migrations/263_fingerprint_manual_scheduling.sql")
	require.NoError(t, err)
	exec(string(mig))
	exec(`
INSERT INTO groups(id,name) VALUES(2,'Team5x'),(3,'Other');
INSERT INTO accounts(id) SELECT generate_series(1,13);
INSERT INTO account_groups SELECT id,2 FROM accounts;
INSERT INTO account_groups VALUES(4,3);
UPDATE accounts SET manual_schedulable=false WHERE id=5;
UPDATE accounts SET created_at=now()-interval '9 minutes' WHERE id=6;
UPDATE accounts SET created_at=now()-interval '11 minutes' WHERE id=7;
UPDATE accounts SET rate_limit_monitor_until=now()+interval '2 minutes' WHERE id=8;
UPDATE accounts SET fingerprint_hold_count=1 WHERE id=9;
UPDATE accounts SET parent_account_id=1 WHERE id=10;
INSERT INTO usage_logs(account_id,first_token_ms) SELECT id,CASE
 WHEN id=1 AND n>16 OR id=2 AND n>15 THEN 500 ELSE 10000 END
 FROM accounts CROSS JOIN generate_series(1,50) AS x(n) WHERE id<>3 OR n<=49;
UPDATE usage_logs SET created_at=now()-interval '11 minutes' WHERE account_id=11;
UPDATE usage_logs SET usage_settlement='{"status":"pending"}' WHERE account_id=12;
UPDATE usage_logs SET request_type=3, duration_ms=88000, usage_settlement='{"status":"aggregate","duration_ms":10555}' WHERE account_id=13;
`)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newAccountRepositoryWithSQL(client, db, nil)
	cfg := service.Team5xStallScan{Policy: service.DefaultTeam5xStallPolicy()}
	cfg.Policy.Action = service.Team5xStallActionPause
	current := make(map[int64]string)
	scan := func(want ...int64) {
		t.Helper()
		found, err := repo.Team5xStallCandidates(ctx, cfg)
		require.NoError(t, err)
		var ids []int64
		for _, c := range found {
			ids = append(ids, c.AccountID)
			current[c.AccountID] = c.ResumeAt
		}
		require.ElementsMatch(t, want, ids)
	}
	pause := func(id, h, n int64) {
		t.Helper()
		hits, total, err := repo.ApplyTeam5xStall(ctx, cfg, service.Team5xStallCandidate{AccountID: id, ResumeAt: current[id]})
		require.NoError(t, err)
		require.Equal(t, h, hits, "id %d", id)
		require.Equal(t, n, total)
	}
	scan()
	pause(1, 0, 0)
	exec("INSERT INTO settings VALUES('team5x_stall_guard:2','enabled')")
	scan(1, 13)
	exec("UPDATE settings SET value='enabled-v2'")
	cfg.Policy.Threshold = 32
	scan(13)
	cfg.Policy.Threshold = 30
	cfg.Policy.MinSamples = 49
	scan(1, 3, 13)
	cfg.Policy.MinSamples = 50
	cfg.Revision = "outdated"
	scan()
	pause(1, 0, 0)
	cfg.Revision = ""
	// Exact threshold, small cohorts, mixed membership, active protection,
	// protection history after expiry, existing holds and invalid samples.
	for id := int64(2); id <= 12; id++ {
		pause(id, 0, 0)
	}
	exec("UPDATE usage_logs SET first_token_ms=100 WHERE account_id=13")
	pause(13, 0, 0)
	pause(1, 16, 50)
	pause(1, 0, 0)
	check(`SELECT NOT schedulable AND NOT manual_schedulable AND extra->'team5x_stall_guard' @> '{"group_id":2,"hits":16,"total":50,"threshold":30,"min_samples":50,"consecutive":2,"action":"pause"}' AND extra ? 'other' FROM accounts WHERE id=1`)
	check("SELECT count(*)=1 FROM scheduler_outbox WHERE account_id=1 AND event_type='account_changed'")
	check("SELECT NOT manual_schedulable AND NOT (extra ? 'team5x_stall_guard') FROM accounts WHERE id=5")
	require.NoError(t, repo.SetSchedulable(ctx, 1, true))
	scan()
	pause(1, 0, 0)
	exec("INSERT INTO usage_logs(account_id,created_at) SELECT 1,clock_timestamp() FROM generate_series(1,50)")
	pause(1, 0, 0) // stale resume boundary
	scan(1)
	pause(1, 50, 50)
	check("SELECT NOT schedulable AND NOT (extra->'team5x_stall_guard' ? 'resumed_at') FROM accounts WHERE id=1")
	restored, err := repo.RestoreTeam5xStallPriority(ctx, 1)
	require.NoError(t, err)
	require.False(t, restored)

	cfg.Policy = service.DefaultTeam5xStallPolicy()
	exec("INSERT INTO usage_logs(account_id) VALUES(3)")
	scan(3)
	pause(3, 50, 50)
	check(`SELECT schedulable AND manual_schedulable AND priority=2 AND concurrency=50
 AND extra->'team5x_stall_guard' @> '{"action":"deprioritize","old_priority":1,"old_concurrency":50}' FROM accounts WHERE id=3`)
	scan()
	pause(3, 0, 0) // no repeated penalty
	require.NoError(t, repo.SetSchedulable(ctx, 3, false))
	check("SELECT NOT schedulable AND NOT (extra->'team5x_stall_guard' ? 'resumed_at') FROM accounts WHERE id=3")
	restore := func(want bool) {
		t.Helper()
		ok, err := repo.RestoreTeam5xStallPriority(ctx, 3)
		require.NoError(t, err)
		require.Equal(t, want, ok)
	}
	restore(true)
	restore(false)
	check(`SELECT NOT schedulable AND NOT manual_schedulable AND priority=1 AND concurrency=50
 AND extra->'team5x_stall_guard' ? 'resumed_at' FROM accounts WHERE id=3`)
	require.NoError(t, repo.SetSchedulable(ctx, 3, true))
	scan()
	exec("UPDATE accounts SET priority=4,concurrency=20 WHERE id=3")
	exec("INSERT INTO usage_logs(account_id,created_at) SELECT 3,clock_timestamp() FROM generate_series(1,50)")
	scan(3)
	cfg.Policy.Concurrency = 5
	pause(3, 50, 50)
	check("SELECT schedulable AND priority=4 AND concurrency=5 FROM accounts WHERE id=3")
	exec("UPDATE accounts SET priority=8,rate_limit_monitor_permanent=true WHERE id=3")
	restore(true)
	check("SELECT NOT schedulable AND priority=8 AND concurrency=20 AND rate_limit_monitor_permanent FROM accounts WHERE id=3")
}
