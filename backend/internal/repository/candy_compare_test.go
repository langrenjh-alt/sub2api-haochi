package repository

import (
	"context"
	"database/sql"
	"os"
	"strings"
	"testing"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestCandyComparePostgres(t *testing.T) {
	dsn := os.Getenv("FINGERPRINT_MANUAL_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated migrated PostgreSQL fixture only")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	// Use private temporary copies of the migrated tables on a single connection.
	// In particular, group 2 must not be confused with any real group or seed.
	db.SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	exec := func(q string, a ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, q, a...)
		require.NoError(t, err)
	}
	number := func(q string) int {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRowContext(ctx, q).Scan(&n))
		return n
	}
	exec(`CREATE TEMP TABLE groups (LIKE groups INCLUDING ALL);
 CREATE TEMP TABLE accounts (LIKE accounts INCLUDING ALL);
 CREATE TEMP TABLE account_groups (LIKE account_groups INCLUDING ALL);
 CREATE TEMP TABLE fingerprint_jobs (LIKE fingerprint_jobs INCLUDING ALL)`)
	path := os.Getenv("CANDY_COMPARE_TEST_SQL")
	if path == "" {
		path = "../../../deploy/team5x/candy-compare.sql"
	}
	ddl, err := os.ReadFile(path)
	if os.IsNotExist(err) && os.Getenv("CANDY_COMPARE_TEST_SQL") == "" {
		exec(`CREATE TEMP TABLE team5x_candy_observations (LIKE team5x_candy_observations INCLUDING ALL)`)
	} else {
		require.NoError(t, err)
		exec(strings.Replace(string(ddl), "CREATE TABLE IF NOT EXISTS", "CREATE TEMP TABLE", 1))
	}
	require.Equal(t, 5, number(`SELECT count(*) FROM pg_class WHERE relnamespace=pg_my_temp_schema()
 AND relname IN ('accounts','groups','account_groups','fingerprint_jobs','team5x_candy_observations')`))
	exec(`INSERT INTO groups(id,name,platform,fingerprint_monitor) VALUES
 (2,'team5x','openai','{"enabled":true,"interval_minutes":3,"models":["gpt-6.3-astra"],"pause_on_failure":true}'),
 (3,'other','openai','{"enabled":true,"interval_minutes":3,"models":["gpt-6.3-astra"],"pause_on_failure":true}');
 INSERT INTO accounts(id,name,platform,type,credentials,concurrency,schedulable)
 SELECT i,'fixture'||i,'openai','oauth','{}',1,true FROM generate_series(1,14) i;
 INSERT INTO account_groups(account_id,group_id) SELECT id,CASE WHEN id=14 THEN 3 ELSE 2 END FROM accounts;
 INSERT INTO fingerprint_jobs(group_id,account_id,model,next_at,held,history)
 SELECT group_id,account_id,'gpt-6.3-astra',now()+interval '3 minutes',account_id=1,
 jsonb_build_array(jsonb_build_object('at',now()-interval '20 seconds'+account_id*interval '1 second',
 'status',CASE WHEN account_id=1 THEN 'fail' WHEN account_id=4 THEN 'unknown' ELSE 'pass' END,
 'reason',CASE WHEN account_id=1 THEN 'mismatch' WHEN account_id=4 THEN 'http_429' ELSE 'match' END))
 FROM account_groups;
 UPDATE accounts SET schedulable=false,fingerprint_hold_count=1 WHERE id=1;
 UPDATE accounts SET manual_schedulable=false,schedulable=false WHERE id=5;
 UPDATE accounts SET rate_limit_monitor_until=now()+interval '1 hour' WHERE id=6;
 UPDATE accounts SET rate_limit_reset_at=now()+interval '1 hour' WHERE id=7;
 UPDATE accounts SET expires_at=now()-interval '1 second' WHERE id=8;
 UPDATE accounts SET overload_until=now()+interval '1 hour' WHERE id=9;
 UPDATE accounts SET temp_unschedulable_until=now()+interval '1 hour' WHERE id=10;
 UPDATE accounts SET extra='{"codex_7d_used_percent":100}' WHERE id=11;
 UPDATE fingerprint_jobs SET lease=gen_random_uuid(),lease_until=now()+interval '10 minutes' WHERE account_id=12;
 UPDATE fingerprint_jobs SET history=jsonb_build_array(jsonb_build_object('at',now()-interval '121 seconds','status','pass','reason','match')) WHERE account_id=13`)
	s := &fingerprintStore{db: db}
	claim := func(id int64) *service.CandyPair {
		t.Helper()
		p, err := s.ClaimCandy(ctx)
		require.NoError(t, err)
		if id == 0 {
			require.Nil(t, p)
		} else {
			require.NotNil(t, p)
			require.Equal(t, id, p.AccountID)
		}
		return p
	}
	t.Setenv("EAST_TEAM5X_CANDY_COMPARE", "0")
	claim(0)
	t.Setenv("EAST_TEAM5X_CANDY_COMPARE", "1")
	one, two := claim(1), claim(2)
	claim(0) // two requests already in flight
	require.NoError(t, s.FinishCandy(ctx, *one, fp.Verdict{Status: fp.Pass, Reason: "candy_21"}, 4*time.Second, 0))
	three := claim(3)
	require.NoError(t, s.FinishCandy(ctx, *two, fp.Verdict{Status: fp.Fail, Reason: "candy_29"}, time.Second, 0))
	require.NoError(t, s.FinishCandy(ctx, *three, fp.Verdict{Status: fp.Unknown, Reason: "http_429"}, time.Second, time.Minute))
	claim(0) // neither a duplicate, a blocked account, nor another group
	require.Equal(t, 3, number("SELECT count(*) FROM team5x_candy_observations"))
	require.Equal(t, 1, number(`SELECT count(*) FROM accounts WHERE id=1 AND NOT schedulable AND fingerprint_hold_count=1`))
	require.Equal(t, 1, number(`SELECT count(*) FROM accounts WHERE id=2 AND schedulable AND fingerprint_hold_count=0`))
	require.Equal(t, 1, number(`SELECT count(*) FROM fingerprint_jobs WHERE held AND account_id=1 AND history->-1->>'status'='fail'`))
	require.Equal(t, 1, number(`SELECT count(*) FROM team5x_candy_observations WHERE account_id=1 AND fp_status='fail'
 AND status='pass' AND reason='candy_21' AND latency_ms=4000`))
	tracks, err := s.History(ctx, []int64{1, 2, 14})
	require.NoError(t, err)
	require.Len(t, tracks[1], 2)
	require.True(t, tracks[1][0].Held)
	require.False(t, tracks[1][1].Held)
	require.Equal(t, "candy", tracks[1][1].Mode)
	require.Len(t, tracks[1][1].History, 1)
	require.Equal(t, "candy_21", tracks[1][1].History[0].Reason)
	require.True(t, one.FingerprintAt.Equal(tracks[1][1].History[0].At))
	require.Equal(t, "candy_29", tracks[2][1].History[0].Reason)
	require.Len(t, tracks[14], 1)
	// The observation's own Retry-After still applies to a fresh fingerprint.
	exec(`UPDATE fingerprint_jobs SET history=jsonb_build_array(jsonb_build_object('at',now(),'status','pass','reason','match')) WHERE account_id=3`)
	claim(0)
	exec(`UPDATE team5x_candy_observations SET retry_until=NULL WHERE account_id=3`)
	abandoned := claim(3)
	exec(`UPDATE team5x_candy_observations SET started_at=now()-interval '121 seconds' WHERE status='running'`)
	claim(0)
	require.NoError(t, s.FinishCandy(ctx, *abandoned, fp.Verdict{Status: fp.Pass, Reason: "candy_21"}, time.Second, 0))
	require.Equal(t, 1, number(`SELECT count(*) FROM team5x_candy_observations WHERE reason='worker_timeout'`))
	exec(`INSERT INTO team5x_candy_observations(group_id,account_id,model,fp_at,fp_status,fp_reason,status,reason,finished_at)
 SELECT 2,1,'gpt-6.3-astra',now()-n*interval '1 hour','pass','match','fail','candy_29',now()
 FROM generate_series(1,30) n`)
	tracks, err = s.History(ctx, []int64{1})
	require.NoError(t, err)
	require.Len(t, tracks[1][1].History, 24)
	require.Equal(t, "candy_21", tracks[1][1].History[23].Reason)
	// An unavailable optional table must not hide the original history.
	exec(`ALTER TABLE pg_temp.team5x_candy_observations RENAME COLUMN reason TO unavailable`)
	tracks, err = s.History(ctx, []int64{1})
	require.NoError(t, err)
	require.Len(t, tracks[1], 1)
	require.True(t, tracks[1][0].Held)
}
