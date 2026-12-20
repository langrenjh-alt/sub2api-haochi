package repository

import (
	"context"
	"database/sql"
	"os"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestFingerprintManualPostgres(t *testing.T) {
	dsn := os.Getenv("FINGERPRINT_MANUAL_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL fixture only")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	store := &fingerprintStore{db: db}
	repo := &accountRepository{client: dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db))), sql: db}
	exec := func(q string, a ...any) { t.Helper(); _, err := db.ExecContext(ctx, q, a...); require.NoError(t, err) }
	scalar := func(q string, a ...any) int {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRowContext(ctx, q, a...).Scan(&n))
		return n
	}
	flag := func(want bool, manual bool) {
		t.Helper()
		var actual, human bool
		require.NoError(t, db.QueryRow(`SELECT schedulable,manual_schedulable FROM accounts WHERE id=750001`).Scan(&actual, &human))
		require.Equal(t, want, actual)
		require.Equal(t, manual, human)
	}
	exec(`INSERT INTO groups(id,name,platform,fingerprint_monitor,rate_limit_monitor) VALUES(750001,'fp manual fixture','openai',
 '{"enabled":true,"interval_minutes":10,"models":["gpt-6.2-sol","gpt-6.2-astra"],"pause_on_failure":true}',
 '{"enabled":true,"window_minutes":10,"threshold":1,"pause_minutes":1}');
 INSERT INTO accounts(id,name,platform,type,credentials,concurrency,schedulable) VALUES(750001,'fp manual fixture','openai','oauth','{}',1,true);
 INSERT INTO account_groups(account_id,group_id) VALUES(750001,750001)`)
	defer db.Exec(`DELETE FROM accounts WHERE id=750001;DELETE FROM groups WHERE id=750001`)
	require.NoError(t, store.Reconcile(ctx))
	claim := func(model string) service.FingerprintJob {
		t.Helper()
		exec(`UPDATE fingerprint_jobs SET next_at=now()+interval '1 hour' WHERE account_id=750001`)
		exec(`UPDATE fingerprint_jobs SET next_at=now() WHERE account_id=750001 AND model=$1`, model)
		jobs, e := store.Claim(ctx, 16)
		require.NoError(t, e)
		require.Len(t, jobs, 1)
		return jobs[0]
	}
	finish := func(j service.FingerprintJob, status string) {
		t.Helper()
		require.NoError(t, store.Finish(ctx, j, service.FingerprintPoint{Verdict: fp.Verdict{Status: status, Reason: "fixture"}, At: time.Now()}))
	}
	// Only consecutive inconclusive cycles on the same track may add a hold.
	{
		const sol, astra = "gpt-6.2-sol", "gpt-6.2-astra"
		unknown := func(model string) {
			t.Helper()
			job := claim(model)
			require.NoError(t, store.Finish(ctx, job, service.FingerprintPoint{
				Verdict: fp.Verdict{Status: fp.Unknown, Reason: "http_429"}, At: time.Now(), Attempts: 3,
			}))
		}
		unknown(sol)
		flag(true, true) // Three attempts still count as one cycle.
		finish(claim(sol), fp.Pass)
		unknown(sol)
		unknown(astra)
		flag(true, true) // Pass breaks the streak. Different models do not combine.
		finish(claim(sol), fp.Unknown)
		flag(false, true)
		unknown(sol) // Held accounts can still be probed.
		require.Equal(t, 1, scalar(`SELECT fingerprint_hold_count FROM accounts WHERE id=750001`))
		unknown(astra)
		require.Equal(t, 2, scalar(`SELECT fingerprint_hold_count FROM accounts WHERE id=750001`))
		finish(claim(sol), fp.Pass)
		flag(false, true)
		finish(claim(astra), fp.Pass)
		flag(true, true)

		exec(`UPDATE groups SET fingerprint_monitor=jsonb_set(fingerprint_monitor,'{pause_on_failure}','false') WHERE id=750001`)
		unknown(sol)
		unknown(sol)
		flag(true, true)
		finish(claim(sol), fp.Pass)
		exec(`UPDATE groups SET fingerprint_monitor=jsonb_set(fingerprint_monitor,'{pause_on_failure}','true') WHERE id=750001`)
		t.Log("INCONCLUSIVE retries=one_cycle pass_resets=true per_model=true retest=yes recovery=on monitor_only=no_hold")
	}
	// A 429 hold alone leaves the physical switch off but permits a fingerprint
	// claim and result. An explicit manual close during that same hold wins.
	exec(`SELECT * FROM record_group_rate_limit_429(750001)`)
	flag(false, true)
	probe := claim("gpt-6.2-sol")
	allowed, err := store.Owns(ctx, probe)
	require.NoError(t, err)
	require.True(t, allowed)
	finish(probe, fp.Pass)
	flag(false, true)
	require.NoError(t, repo.SetSchedulable(ctx, 750001, false))
	exec(`UPDATE fingerprint_jobs SET next_at=now() WHERE account_id=750001`)
	skipped, err := store.Claim(ctx, 16)
	require.NoError(t, err)
	require.Empty(t, skipped)
	require.NoError(t, repo.SetSchedulable(ctx, 750001, true))
	exec(`SELECT reset_group_rate_limit_429(750001)`)
	flag(true, true)
	t.Log("429_ONLY claim=yes pass_keeps_switch_off=true manual_override=skipped")
	j := claim("gpt-6.2-sol")
	finish(j, fp.Fail)
	flag(false, true)
	a, e := repo.GetByID(ctx, 750001)
	require.NoError(t, e)
	require.True(t, a.CanFingerprintMonitor())
	require.False(t, a.IsSchedulable())
	require.Equal(t, 0, scalar(`SELECT coalesce(sum(concurrency),0) FROM accounts WHERE id=750001 AND schedulable`))
	j = claim("gpt-6.2-astra")
	finish(j, fp.Fail)
	require.Equal(t, 2, scalar(`SELECT fingerprint_hold_count FROM accounts WHERE id=750001`))
	j = claim("gpt-6.2-sol")
	finish(j, fp.Pass)
	flag(false, true)
	j = claim("gpt-6.2-astra")
	finish(j, fp.Pass)
	flag(true, true)
	t.Log("AUTOMATIC pause=switch_off retest=yes partial_pass=still_off all_pass=switch_on capacity=0->1")

	j = claim("gpt-6.2-sol")
	finish(j, fp.Fail)
	j = claim("gpt-6.2-sol")
	before := scalar(`SELECT jsonb_array_length(history) FROM fingerprint_jobs WHERE account_id=750001 AND model='gpt-6.2-sol'`)
	require.NoError(t, repo.SetSchedulable(ctx, 750001, false))
	flag(false, false)
	owned, e := store.Owns(ctx, j)
	require.NoError(t, e)
	require.False(t, owned)
	finish(j, fp.Pass)
	require.Equal(t, before, scalar(`SELECT jsonb_array_length(history) FROM fingerprint_jobs WHERE account_id=750001 AND model='gpt-6.2-sol'`))
	require.NoError(t, store.Abandon(ctx, j))
	require.NoError(t, store.Reconcile(ctx))
	jobs, e := store.Claim(ctx, 16)
	require.NoError(t, e)
	require.Empty(t, jobs)
	history, e := store.History(ctx, []int64{750001})
	require.NoError(t, e)
	require.Len(t, history[750001], 2)
	require.NoError(t, repo.SetSchedulable(ctx, 750001, true))
	flag(false, true)
	j = claim("gpt-6.2-sol")
	finish(j, fp.Pass)
	flag(true, true)
	t.Log("MANUAL close=stop_retest history=preserved late_result=ignored reopen=resumes_retest")

	j = claim("gpt-6.2-sol")
	require.NoError(t, repo.SetSchedulable(ctx, 750001, false))
	require.NoError(t, repo.SetSchedulable(ctx, 750001, true))
	owned, e = store.Owns(ctx, j)
	require.NoError(t, e)
	require.False(t, owned)
	result, e := db.Exec(`UPDATE fingerprint_jobs SET history=history||'[{"at":"2026-11-26T00:00:00Z","status":"fail","reason":"stale"}]',held=true WHERE account_id=$1 AND model=$2 AND lease=$3::uuid`, j.AccountID, j.Model, j.Lease)
	require.NoError(t, e)
	n, e := result.RowsAffected()
	require.NoError(t, e)
	require.Zero(t, n)
	require.NoError(t, store.Abandon(ctx, j))
	flag(true, true)
	t.Log("EPOCH off_on_race=stale_history_rejected lease=released")

	j = claim("gpt-6.2-sol")
	finish(j, fp.Fail)
	a, e = repo.GetByID(ctx, 750001)
	require.NoError(t, e)
	a.Name = "metadata edit"
	require.NoError(t, repo.Update(ctx, a))
	require.True(t, a.ManualSchedulingEnabled())
	flag(false, true)
	exec(`SELECT * FROM record_group_rate_limit_429(750001)`)
	j = claim("gpt-6.2-sol")
	finish(j, fp.Pass)
	flag(false, true)
	exec(`UPDATE group_rate_limit_states SET paused_until=clock_timestamp()+interval '0.2 second' WHERE account_id=750001`)
	time.Sleep(250 * time.Millisecond)
	exec(`SELECT expire_group_rate_limit_429()`)
	flag(true, true)
	j = claim("gpt-6.2-sol")
	finish(j, fp.Fail)
	exec(`SELECT * FROM record_group_rate_limit_429(750001)`)
	exec(`SELECT reset_group_rate_limit_429(750001)`)
	flag(false, true)
	j = claim("gpt-6.2-sol")
	finish(j, fp.Pass)
	flag(true, true)
	t.Log("OVERLAP fp_pass_during_429=still_off 429_release_during_fp=still_off all_released=on metadata=manual_preserved")
}
