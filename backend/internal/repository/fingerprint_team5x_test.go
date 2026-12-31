package repository

import (
	"database/sql"
	"os"
	"sync"
	"testing"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

// Use a disposable migrated database. Require a successful fresh insert of
// group 2 before creating or cleaning up any account fixtures.
func team5xQueues(t *testing.T, normal, paused, shared int) (*fingerprintStore, *sql.DB) {
	t.Helper()
	dsn := os.Getenv("FINGERPRINT_MANUAL_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL fixture only")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	t.Cleanup(func() { db.Close() })
	_, err = db.Exec(`INSERT INTO groups(id,name,platform,fingerprint_monitor)
	SELECT id,label,'openai','{"enabled":true,"interval_minutes":3,"models":["a"],"pause_on_failure":true}'::jsonb
	FROM (values(2,'Team5x'),(790002,'non-target')) AS fixture(id,label)`)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, err := db.Exec(`DELETE FROM accounts WHERE id BETWEEN 790100 AND 791099 AND name LIKE 't5x-fp-fixture-%';
		DELETE FROM groups WHERE id IN (2,790002)`)
		require.NoError(t, err)
	})
	total := normal + paused + shared
	require.LessOrEqual(t, total, 1000)
	_, err = db.Exec(`INSERT INTO accounts(id,name,platform,type,credentials,concurrency)
	SELECT 790100+i,'t5x-fp-fixture-'||i,'openai','oauth','{}',1 FROM generate_series(0,$1::int-1) i`, total)
	require.NoError(t, err)
	_, err = db.Exec(`INSERT INTO account_groups(account_id,group_id)
	SELECT id, CASE WHEN id<790100+$1::int THEN 2 ELSE 790002 END FROM accounts
	WHERE id>=790100 AND id<790100+$2::int`, normal+paused, total)
	require.NoError(t, err)
	s := &fingerprintStore{db: db}
	require.NoError(t, s.Reconcile(t.Context()))
	_, err = db.Exec(`UPDATE fingerprint_jobs SET held=true,next_at=now()-interval '2 hours',
	history=jsonb_build_array(jsonb_build_object('status','fail','at',now()-interval '1 hour'))
	WHERE group_id=2 AND account_id>=790100+$1::int`, normal)
	require.NoError(t, err)
	return s, db
}

func TestFingerprintTeam5xIndependentQueues(t *testing.T) {
	s, db := team5xQueues(t, 64, 457, 24)
	ctx := t.Context()
	_, err := db.Exec(`UPDATE fingerprint_jobs SET next_at=now()-interval '20 minutes',
	history=jsonb_build_array(jsonb_build_object('at',now()-interval '23 minutes','status','pass'))
	WHERE group_id=2 AND NOT held AND account_id<>790163`)
	require.NoError(t, err)
	// A fresh job must be admitted even when the oldest held row predates it.
	jobs, err := s.Claim(ctx, 1)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.EqualValues(t, 790163, jobs[0].AccountID)
	seen := map[int64]bool{790163: true}
	counts := [3]int{0, 1, 0}
	var wg sync.WaitGroup
	var mu sync.Mutex
	var claimErr error
	wg.Add(4)
	for range 4 {
		go func() {
			defer wg.Done()
			j, e := s.Claim(ctx, 100)
			mu.Lock()
			defer mu.Unlock()
			if e != nil {
				claimErr = e
			}
			jobs = append(jobs, j...)
		}()
	}
	wg.Wait()
	require.NoError(t, claimErr)
	for _, j := range jobs[1:] {
		require.False(t, seen[j.AccountID])
		seen[j.AccountID] = true
		switch {
		case !j.Team5x:
			counts[0]++
		case j.Recheck:
			counts[2]++
		default:
			counts[1]++
		}
	}
	require.Equal(t, [3]int{16, 32, 32}, counts)
	more, err := s.Claim(ctx, 100)
	require.NoError(t, err)
	require.Empty(t, more)
	require.NoError(t, s.Abandon(ctx, jobs[0]))
	more, err = s.Claim(ctx, 100)
	require.NoError(t, err)
	require.Len(t, more, 1)
	require.True(t, more[0].Team5x)
	require.False(t, more[0].Recheck)
	t.Logf("live leases shared/normal/held=%v; released normal slot remained normal", counts)
}

func TestFingerprintTeam5xAdaptiveCapacity(t *testing.T) {
	s, db := team5xQueues(t, 60, 0, 0)
	for _, tc := range []struct{ ms, want int }{{10000, 8}, {48000, 20}, {180000, 32}} {
		_, err := db.Exec(`UPDATE fingerprint_jobs SET lease=NULL,lease_until=NULL,next_at=now(),
		 history=jsonb_build_array(jsonb_build_object('status','pass','at',now()-interval '4 minutes','team5x_elapsed_ms',$1::int)) WHERE group_id=2`, tc.ms)
		require.NoError(t, err)
		jobs, err := s.Claim(t.Context(), 80)
		require.NoError(t, err)
		require.Len(t, jobs, tc.want)
	}
}

func TestFingerprintTeam5xRecheckCadence(t *testing.T) {
	s, db := team5xQueues(t, 1, 0, 0)
	ctx := t.Context()
	exec := func(q string) { t.Helper(); _, err := db.Exec(q); require.NoError(t, err) }
	claim := func(want int) service.FingerprintJob {
		t.Helper()
		j, err := s.Claim(ctx, 80)
		require.NoError(t, err)
		require.Len(t, j, want)
		if want > 0 {
			return j[0]
		}
		return service.FingerprintJob{}
	}
	finish := func(j service.FingerprintJob, status string, retry *time.Time) {
		t.Helper()
		require.NoError(t, s.Finish(ctx, j, service.FingerprintPoint{Verdict: fp.Verdict{Status: status}, At: time.Now().UTC(), Attempts: 3, RetryNotBefore: retry}))
	}
	age := func(delta string) {
		t.Helper()
		_, err := db.Exec(`UPDATE fingerprint_jobs SET next_at=now(),history=jsonb_set(history,'{-1,at}',to_jsonb(now()-$1::interval)) WHERE group_id=2 AND model='a'`, delta)
		require.NoError(t, err)
	}
	active := func(want bool) {
		t.Helper()
		var v bool
		require.NoError(t, db.QueryRow("SELECT schedulable FROM accounts WHERE id=790100").Scan(&v))
		require.Equal(t, want, v)
	}
	j := claim(1)
	var remaining float64
	require.NoError(t, db.QueryRow(`SELECT extract(epoch from next_at-now()) FROM fingerprint_jobs WHERE account_id=790100`).Scan(&remaining))
	require.InDelta(t, 180, remaining, 2)
	finish(j, fp.Unknown, nil)
	active(true)
	age("3 minutes")
	finish(claim(1), fp.Unknown, nil)
	active(false)
	exec(`UPDATE groups SET fingerprint_monitor=jsonb_set(fingerprint_monitor,'{models}','["a","b"]') WHERE id=2`)
	require.NoError(t, s.Reconcile(ctx))
	for i := 0; i < 3; i++ {
		age("14 minutes 59 seconds")
		claim(0)
		age("15 minutes")
		j = claim(1)
		require.True(t, j.Recheck)
		require.Equal(t, "a", j.Model)
		require.Equal(t, i, j.RecheckFailures)
		finish(j, fp.Unknown, nil)
	}
	age("29 minutes 59 seconds")
	claim(0)
	age("30 minutes")
	j = claim(1)
	require.Equal(t, 3, j.RecheckFailures)
	later := time.Now().Add(45 * time.Minute)
	finish(j, fp.Unknown, &later)
	exec(`UPDATE fingerprint_jobs SET history=jsonb_set(history,'{-1,at}',to_jsonb(now()-interval '31 min')) WHERE group_id=2 AND model='a'`)
	claim(0)
	age("31 minutes")
	finish(claim(1), fp.Pass, nil)
	active(true)
	j = claim(1)
	require.False(t, j.Recheck)
	require.Equal(t, "b", j.Model)
	finish(j, fp.Fail, nil)
	active(false)
	exec(`UPDATE fingerprint_jobs SET history=jsonb_set(history,'{-1,at}',to_jsonb(now()-interval '20 minutes')),next_at=now() WHERE group_id=2`)
	j = claim(1)
	exec("UPDATE accounts SET manual_schedulable=false WHERE id=790100")
	ok, err := s.Owns(ctx, j)
	require.NoError(t, err)
	require.False(t, ok)
	finish(j, fp.Pass, nil)
	require.NoError(t, s.Abandon(ctx, j))
	active(false)
	exec("UPDATE fingerprint_jobs SET next_at=now() WHERE group_id=2")
	claim(0)
	var held bool
	require.NoError(t, db.QueryRow("SELECT held FROM fingerprint_jobs WHERE group_id=2 AND model='b'").Scan(&held))
	require.True(t, held)
}

func TestFingerprintTeam5xSameAccountAndExpiredResult(t *testing.T) {
	s, db := team5xQueues(t, 0, 1, 0)
	ctx := t.Context()
	exec := func(q string) { t.Helper(); _, err := db.Exec(q); require.NoError(t, err) }
	exec(`UPDATE groups SET fingerprint_monitor=jsonb_set(fingerprint_monitor,'{models}','["a","b"]') WHERE id=2;
	INSERT INTO account_groups(account_id,group_id) VALUES (790100,790002)`)
	require.NoError(t, s.Reconcile(ctx))
	exec(`UPDATE fingerprint_jobs SET held=true WHERE group_id=2 AND model='b'`)
	jobs, err := s.Claim(ctx, 80)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	j := jobs[0]
	require.True(t, j.Recheck)
	other, err := s.Claim(ctx, 80)
	require.NoError(t, err)
	require.Empty(t, other)
	require.NoError(t, s.Finish(ctx, j, service.FingerprintPoint{Verdict: fp.Verdict{Status: fp.Fail}, At: time.Now().UTC()}))
	// No new Team5x probe on the sibling. The other group stays on its own cadence.
	other, err = s.Claim(ctx, 80)
	require.NoError(t, err)
	require.Len(t, other, 1)
	require.False(t, other[0].Team5x)
	require.NoError(t, s.Abandon(ctx, other[0]))
	other, err = s.Claim(ctx, 80)
	require.NoError(t, err)
	require.Empty(t, other)
	exec(`UPDATE fingerprint_jobs SET history=jsonb_set(history,'{-1,at}',to_jsonb(now()-interval '16 minutes')) WHERE group_id=2 AND model='a'`)
	jobs, err = s.Claim(ctx, 80)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	require.True(t, jobs[0].Recheck)
	exec(`UPDATE fingerprint_jobs SET lease_until=now()-interval '1 second' WHERE group_id=2`)
	require.NoError(t, s.Finish(ctx, jobs[0], service.FingerprintPoint{Verdict: fp.Verdict{Status: fp.Pass}, At: time.Now().UTC()}))
	var count int
	require.NoError(t, db.QueryRow("SELECT fingerprint_hold_count FROM accounts WHERE id=790100").Scan(&count))
	require.Equal(t, 2, count)
}

func TestFingerprintTeam5xOnlyExactGroup(t *testing.T) {
	s, db := team5xQueues(t, 20, 0, 0)
	_, err := db.Exec("UPDATE groups SET name='not Team5x' WHERE id=2")
	require.NoError(t, err)
	jobs, err := s.Claim(t.Context(), 80)
	require.NoError(t, err)
	require.Len(t, jobs, service.FingerprintSharedSlots)
	for _, j := range jobs {
		require.False(t, j.Team5x)
	}
}
