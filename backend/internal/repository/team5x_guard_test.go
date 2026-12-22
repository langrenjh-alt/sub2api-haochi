package repository

import (
	"context"
	"database/sql"
	"encoding/json"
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

func team5xGuardBurst(now time.Time) service.Team5xGuardHit {
	return service.Team5xGuardHit{AccountID: 1, Epoch: "0", Rule: "burst", Requests: 59, Failures: 30,
		WindowSeconds: 60, Percent: 50, LastFailure: now.Truncate(time.Millisecond)}
}

func TestTeam5xGuardWriteValidation(t *testing.T) {
	p, now := service.DefaultTeam5xGuardPolicy(), time.Now()
	h := team5xGuardBurst(now)
	require.True(t, validTeam5xGuardHit(p, h, now))
	h.Requests = 60
	require.False(t, validTeam5xGuardHit(p, h, now), "exactly 50 percent")
	h.Requests, h.Failures = 30, 29
	require.False(t, validTeam5xGuardHit(p, h, now), "not enough burst failures")
	h.Rule, h.WindowSeconds = "sustained", p.SustainedSeconds
	require.True(t, validTeam5xGuardHit(p, h, now))
	h.LastFailure = now.Add(-time.Duration(p.RecentSeconds) * time.Second)
	require.False(t, validTeam5xGuardHit(p, h, now), "old observation")
	h.LastFailure = now.Add(time.Second)
	require.False(t, validTeam5xGuardHit(p, h, now), "future observation")
	h = team5xGuardBurst(now)
	p.PauseMinutes++
	require.False(t, validTeam5xGuardHit(p, h, now), "only defaults may use revision zero")
	p.Revision = 1
	require.True(t, validTeam5xGuardHit(p, h, now))
	p.BurstEnabled = false
	require.False(t, validTeam5xGuardHit(p, h, now))
}

// Point TEAM5X_GUARD_TEST_DSN at an isolated PostgreSQL using lib/pq's key=value
// format. All connections use a private schema and the real scheduling triggers.
func TestTeam5xGuardPostgres(t *testing.T) {
	dsn := os.Getenv("TEAM5X_GUARD_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL only")
	}
	schema := fmt.Sprintf("guard_test_%d", time.Now().UnixNano())
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	check := func(query string) {
		t.Helper()
		var valid bool
		require.NoError(t, db.QueryRowContext(ctx, query).Scan(&valid))
		require.True(t, valid, query)
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec(`
CREATE TABLE groups (id bigint PRIMARY KEY, name text, platform text DEFAULT 'openai', status text DEFAULT 'active', deleted_at timestamptz);
CREATE TABLE accounts (id bigint PRIMARY KEY, platform text DEFAULT 'openai', type text DEFAULT 'oauth', status text DEFAULT 'active',
 parent_account_id bigint, deleted_at timestamptz, extra jsonb DEFAULT '{}', updated_at timestamptz, created_at timestamptz DEFAULT now(),
 schedulable bool DEFAULT true, auto_pause_on_expired bool DEFAULT false, expires_at timestamptz,
 fingerprint_hold_count int DEFAULT 0, rate_limit_reset_at timestamptz);
CREATE TABLE account_groups (account_id bigint REFERENCES accounts(id), group_id bigint REFERENCES groups(id), PRIMARY KEY(account_id,group_id));
CREATE TABLE scheduler_outbox (event_type text, account_id bigint);
CREATE TABLE fingerprint_jobs (account_id bigint, lease text, history jsonb);
CREATE TABLE settings (key text PRIMARY KEY, value text);`)
	for _, migration := range []string{"253_group_rate_limit_monitor", "262_group_429_schedulable_switch", "263_fingerprint_manual_scheduling"} {
		raw, err := os.ReadFile("../../migrations/" + migration + ".sql")
		require.NoError(t, err)
		exec(string(raw))
	}
	exec(`
INSERT INTO groups(id,name) VALUES (2,'Team5x'), (3,'other');
INSERT INTO accounts(id) SELECT generate_series(1,19);
INSERT INTO account_groups SELECT id,2 FROM accounts;
INSERT INTO account_groups VALUES (2,3);
UPDATE accounts SET parent_account_id=1 WHERE id=3;
UPDATE accounts SET manual_schedulable=false WHERE id=4;
UPDATE accounts SET extra='{"group_429_epoch":"revoked"}' WHERE id=5;
UPDATE accounts SET status='inactive' WHERE id=6;
UPDATE accounts SET deleted_at=now() WHERE id=7;
UPDATE accounts SET platform='other' WHERE id=8;
UPDATE accounts SET type='apikey' WHERE id=13;
UPDATE accounts SET auto_pause_on_expired=true, expires_at=now()-interval '1 hour' WHERE id=14;
UPDATE accounts SET extra=jsonb_build_object('team5x_429_guard', jsonb_build_object(
 'triggered_at',now()-interval '6 minutes','paused_until',now()-interval '1 minute')) WHERE id=15;
INSERT INTO group_rate_limit_states(account_id, group_id, last_error_at, permanent, paused_until)
 VALUES (9,2,now(),true,NULL), (10,2,now(),false,now()+interval '1 hour');
INSERT INTO group_rate_limit_states(account_id, group_id, last_error_at, events)
 VALUES (1,2,now(),ARRAY[now()-interval '1 second']);
UPDATE accounts SET rate_limit_reset_at=now()+interval '3 hours' WHERE id=1;`)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newAccountRepositoryWithSQL(client, db, nil)
	h, p := team5xGuardBurst(time.Now()), service.DefaultTeam5xGuardPolicy()
	expect := func(id int64, want bool) {
		t.Helper()
		hit := h
		hit.AccountID = id
		saved, err := repo.PauseTeam5xGuard(ctx, p, hit)
		require.NoError(t, err)
		require.Equal(t, want, saved, "account %d", id)
	}
	for id := int64(2); id <= 10; id++ {
		expect(id, false)
	}
	expect(13, false)
	expect(14, false)
	check("SELECT rate_limit_monitor_permanent FROM accounts WHERE id=9")
	check("SELECT rate_limit_monitor_until > now()+interval '50 minutes' FROM accounts WHERE id=10")
	exec("UPDATE groups SET name='other' WHERE id=2")
	expect(1, false)
	exec("UPDATE groups SET name='team5x' WHERE id=2")

	// Both replicas observe the same hit. Exactly one owns the pause and outbox event.
	type outcome struct {
		saved bool
		err   error
	}
	results := make(chan outcome, 2)
	for range 2 {
		go func() {
			saved, err := repo.PauseTeam5xGuard(ctx, p, h)
			results <- outcome{saved, err}
		}()
	}
	first, second := <-results, <-results
	require.NoError(t, first.err)
	require.NoError(t, second.err)
	require.NotEqual(t, first.saved, second.saved)
	check("SELECT count(*)=1 FROM scheduler_outbox WHERE account_id=1 AND event_type='account_changed'")
	check("SELECT cardinality(events)=1 AND paused_until-triggered_at=interval '5 minutes' FROM group_rate_limit_states WHERE account_id=1")
	check(`SELECT manual_schedulable AND NOT schedulable AND extra->'team5x_429_guard' @>
 '{"rule":"burst","requests":59,"failures":30,"window_seconds":60,"percent":50,"group_id":2}'
 AND (extra#>>'{team5x_429_guard,paused_until}')::timestamptz=rate_limit_monitor_until
 FROM accounts WHERE id=1`)
	var startedAt, pausedUntil string
	require.NoError(t, db.QueryRow(`SELECT extra#>>'{team5x_429_guard,triggered_at}',
 extra#>>'{team5x_429_guard,paused_until}' FROM accounts WHERE id=1`).Scan(&startedAt, &pausedUntil))
	triggered, err := time.Parse(time.RFC3339Nano, startedAt)
	require.NoError(t, err)
	paused, err := time.Parse(time.RFC3339Nano, pausedUntil)
	require.NoError(t, err)
	require.Equal(t, 5*time.Minute, paused.Sub(triggered))

	// Manual off during a hold survives expiry. Other cooldowns remain intact.
	exec("UPDATE accounts SET manual_schedulable=false WHERE id=1")
	exec("UPDATE group_rate_limit_states SET paused_until=clock_timestamp()+interval '100 milliseconds' WHERE account_id=1")
	require.Eventually(t, func() bool {
		var n int
		return db.QueryRow("SELECT expire_group_rate_limit_429()").Scan(&n) == nil && n == 1
	}, 2*time.Second, 20*time.Millisecond)
	check("SELECT NOT manual_schedulable AND NOT schedulable AND rate_limit_reset_at>now()+interval '2 hours' FROM accounts WHERE id=1")
	expect(11, true)
	exec("SELECT reset_group_rate_limit_429(11)")
	expect(11, false)
	check("SELECT schedulable AND manual_schedulable FROM accounts WHERE id=11")

	// A late response from a pre-pause request cannot consume the new window.
	expect(15, false)
	require.NoError(t, db.QueryRow("SELECT extra#>>'{team5x_429_guard,triggered_at}' FROM accounts WHERE id=15").Scan(&h.TriggeredAt))
	expect(15, true)
	h.TriggeredAt = ""

	// Broken propagation must roll back the hold, reason and visible switch.
	exec("ALTER TABLE scheduler_outbox ADD CONSTRAINT reject_guard_event CHECK(account_id<>16)")
	hit := h
	hit.AccountID = 16
	saved, err := repo.PauseTeam5xGuard(ctx, p, hit)
	require.Error(t, err)
	require.False(t, saved)
	check("SELECT schedulable AND manual_schedulable AND extra='{}'::jsonb FROM accounts WHERE id=16")
	check("SELECT NOT EXISTS(SELECT FROM group_rate_limit_states WHERE account_id=16)")

	next := p
	next.Revision = 1
	raw, err := json.Marshal(next)
	require.NoError(t, err)
	exec("INSERT INTO settings VALUES ($1,$2)", service.Team5xGuardSettingKey, string(raw))
	expect(12, false)
	p = next
	p.PauseMinutes++
	expect(12, false)
	p = next
	expect(12, true)
	// A pre-upgrade document must continue to authorize an otherwise valid hold.
	exec("UPDATE settings SET value=(value::jsonb - 'new_account_grace_enabled')::text")
	expect(17, true)
	p.NewAccountGraceEnabled = true
	p.Revision++
	raw, err = json.Marshal(p)
	require.NoError(t, err)
	exec("UPDATE settings SET value=$1", string(raw))
	boundary := h.LastFailure.Add(-service.Team5xNewAccountGrace)
	exec("UPDATE accounts SET created_at=$1 WHERE id=18", boundary.Add(time.Millisecond))
	exec("UPDATE accounts SET created_at=$1 WHERE id=19", boundary)
	created, err := repo.Team5xGuardCreatedAt(ctx, []int64{7, 18, 19})
	require.NoError(t, err)
	require.Len(t, created, 2)
	require.True(t, created[19].Equal(boundary))
	expect(18, false)
	expect(19, true)
	check("SELECT schedulable AND manual_schedulable AND extra='{}'::jsonb FROM accounts WHERE id=18")
}
