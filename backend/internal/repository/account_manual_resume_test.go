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
	"github.com/stretchr/testify/require"
)

func TestManualResumePostgres(t *testing.T) {
	dsn := os.Getenv("TEAM5X_GUARD_TEST_DSN")
	if dsn == "" {
		t.Skip("requires isolated PostgreSQL")
	}
	schema := fmt.Sprintf("manual_resume_%d", time.Now().UnixNano())
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	exec := func(q string) {
		t.Helper()
		_, err := db.Exec(q)
		require.NoError(t, err)
	}
	check := func(q string) {
		t.Helper()
		var ok bool
		require.NoError(t, db.QueryRow(q).Scan(&ok))
		require.True(t, ok, q)
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec(`CREATE TABLE groups(id bigint PRIMARY KEY,status text DEFAULT 'active',deleted_at timestamptz);
 CREATE TABLE accounts(id bigint PRIMARY KEY,extra jsonb DEFAULT '{}',updated_at timestamptz,deleted_at timestamptz,
 status text DEFAULT 'active',schedulable bool DEFAULT true,auto_pause_on_expired bool DEFAULT false,expires_at timestamptz,rate_limit_reset_at timestamptz);
 CREATE TABLE account_groups(account_id bigint REFERENCES accounts(id),group_id bigint REFERENCES groups(id),PRIMARY KEY(account_id,group_id));
 CREATE TABLE scheduler_outbox(event_type text,account_id bigint,group_id bigint,payload jsonb,dedup_key text UNIQUE);`)
	for _, name := range []string{"252_group_fingerprint_monitor", "253_group_rate_limit_monitor", "262_group_429_schedulable_switch", "263_fingerprint_manual_scheduling"} {
		raw, err := os.ReadFile("../../migrations/" + name + ".sql")
		require.NoError(t, err)
		exec(string(raw))
	}
	exec(`INSERT INTO groups(id) VALUES(2),(3);
 INSERT INTO accounts(id) VALUES(1),(2),(3);
 INSERT INTO account_groups VALUES(1,2),(1,3),(2,2),(3,2);
 INSERT INTO fingerprint_jobs(group_id,account_id,model,history) SELECT group_id,account_id,'astra','[{"status":"unknown"},{"status":"unknown"}]' FROM account_groups;
 UPDATE fingerprint_jobs SET held=true,lease='00000000-0000-0000-0000-000000000111',lease_until=now()+interval '1 minute';
 UPDATE accounts SET rate_limit_reset_at=now()+interval '1 hour' WHERE id=1;
 UPDATE accounts SET auto_pause_on_expired=true,expires_at=now()-interval '1 hour' WHERE id=3;
 INSERT INTO group_rate_limit_states(account_id,group_id,last_error_at,paused_until)
 VALUES(1,2,now(),now()+interval '1 hour'),(1,3,now(),NULL);`)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	repo := newAccountRepositoryWithSQL(client, db, nil)
	ctx := context.Background()
	require.NoError(t, repo.SetSchedulable(ctx, 1, true))
	check(`SELECT manual_schedulable AND NOT schedulable AND fingerprint_hold_count=2 FROM accounts WHERE id=1`)
	require.NoError(t, repo.ResumeScheduling(ctx, 1))
	check(`SELECT schedulable AND manual_schedulable AND fingerprint_hold_count=0 AND fingerprint_manual_epoch=1 AND rate_limit_monitor_until IS NULL AND rate_limit_reset_at>now() FROM accounts WHERE id=1`)
	check(`SELECT count(*)=2 AND bool_and(NOT held AND lease IS NULL AND lease_until IS NULL AND jsonb_array_length(history)=2) FROM fingerprint_jobs WHERE account_id=1`)
	check(`SELECT count(*)=1 AND min(group_id)=3 FROM group_rate_limit_states WHERE account_id=1`)
	check(`SELECT count(*)>0 FROM scheduler_outbox WHERE account_id=1 AND event_type='account_changed'`)
	check(`SELECT NOT schedulable AND fingerprint_hold_count=1 FROM accounts WHERE id=2`)
	exec(`UPDATE fingerprint_jobs SET held=true,history=history||'[{"status":"fail"}]' WHERE account_id=1 AND group_id=2`)
	check(`SELECT schedulable FROM accounts WHERE id=1`) // previous epoch cannot re-pause
	exec(`UPDATE fingerprint_jobs SET manual_epoch=1 WHERE account_id=1;
 UPDATE fingerprint_jobs SET held=true,history=history||'[{"status":"fail"}]' WHERE account_id=1 AND group_id=2`)
	check(`SELECT NOT schedulable AND fingerprint_hold_count=1 FROM accounts WHERE id=1`)
	require.NoError(t, repo.SetSchedulable(ctx, 2, false))
	exec(`UPDATE fingerprint_jobs SET held=false WHERE account_id=2`)
	check(`SELECT NOT schedulable AND NOT manual_schedulable FROM accounts WHERE id=2`)
	require.NoError(t, repo.ResumeScheduling(ctx, 3))
	check(`SELECT NOT schedulable AND fingerprint_hold_count=1 FROM accounts WHERE id=3`)
	require.Error(t, repo.ResumeScheduling(ctx, 999))
	// A failed release must not leave a half-applied manual change behind.
	exec(`ALTER TABLE fingerprint_jobs ADD CONSTRAINT test_block_release CHECK(account_id<>1 OR group_id<>2 OR held)`)
	require.Error(t, repo.ResumeScheduling(ctx, 1))
	check(`SELECT NOT schedulable AND fingerprint_manual_epoch=1 AND fingerprint_hold_count=1 FROM accounts WHERE id=1`)
}
