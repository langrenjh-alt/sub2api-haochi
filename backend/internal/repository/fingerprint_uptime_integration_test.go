package repository

import (
	"context"
	"database/sql"
	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
	"os"
	"testing"
	"time"
)

func TestFingerprintUptimePostgres(t *testing.T) {
	dsn := os.Getenv("FINGERPRINT_MANUAL_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL only")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	s := &fingerprintStore{db: db}
	exec := func(q string) { t.Helper(); _, e := db.ExecContext(ctx, q); require.NoError(t, e) }
	exec(`INSERT INTO groups(id,name,platform,fingerprint_monitor) VALUES(750002,'uptime fixture','openai','{"enabled":true,"interval_minutes":10,"models":["gpt-6.2-sol"],"pause_on_failure":true}');
 INSERT INTO accounts(id,name,platform,type,credentials,concurrency) VALUES(750002,'uptime fixture','openai','oauth','{}',1);
 INSERT INTO account_groups(account_id,group_id) VALUES(750002,750002)`)
	defer db.Exec(`DELETE FROM accounts WHERE id=750002;DELETE FROM groups WHERE id=750002`)
	require.NoError(t, s.Reconcile(ctx))
	jobs, e := s.Claim(ctx, 16)
	require.NoError(t, e)
	require.Len(t, jobs, 1)
	require.NoError(t, s.Finish(ctx, jobs[0], service.FingerprintPoint{Verdict: fp.Verdict{Status: fp.Fail, Reason: "mismatch"}, At: time.Now()}))
	want := 1
	if os.Getenv("EXPECT_LEGACY_UPTIME") == "1" {
		want = 0
	}
	for _, status := range []string{"error", "disabled"} {
		exec("UPDATE accounts SET status='" + status + "' WHERE id=750002")
		require.NoError(t, s.Reconcile(ctx))
		require.NoError(t, s.Reconcile(ctx))
		tracks, e := s.History(ctx, []int64{750002})
		require.NoError(t, e)
		points := 0
		for _, tr := range tracks[750002] {
			points += len(tr.History)
		}
		require.Equal(t, want, points)
		exec("UPDATE fingerprint_jobs SET next_at=now() WHERE account_id=750002")
		jobs, e = s.Claim(ctx, 16)
		require.NoError(t, e)
		require.Empty(t, jobs)
		t.Logf("status=%s history=%d claims=%d", status, points, len(jobs))
	}
	exec("UPDATE accounts SET status='active' WHERE id=750002")
	if want == 1 {
		var held int
		var enabled bool
		require.NoError(t, db.QueryRow("SELECT fingerprint_hold_count,schedulable FROM accounts WHERE id=750002").Scan(&held, &enabled))
		require.Equal(t, 1, held)
		require.False(t, enabled)
		jobs, e = s.Claim(ctx, 16)
		require.NoError(t, e)
		require.Len(t, jobs, 1)
		require.NoError(t, s.Finish(ctx, jobs[0], service.FingerprintPoint{Verdict: fp.Verdict{Status: fp.Pass, Reason: "match"}, At: time.Now()}))
		require.NoError(t, db.QueryRow("SELECT schedulable FROM accounts WHERE id=750002").Scan(&enabled))
		require.True(t, enabled)
		tracks, e := s.History(ctx, []int64{750002})
		require.NoError(t, e)
		require.Len(t, tracks[750002][0].History, 2)
		t.Log("recovered=true history=2 prior_fail_preserved=true")
	}
}
