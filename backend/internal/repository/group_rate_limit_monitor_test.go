package repository

import (
	"context"
	"database/sql"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type group429TransportRepo struct {
	service.AccountRepository
	calls int
	ids   []int64
}

func (r *group429TransportRepo) RecordGroup429(_ context.Context, id int64) (*time.Time, bool, error) {
	r.calls++
	r.ids = append(r.ids, id)
	return nil, false, nil
}
func (r *group429TransportRepo) RateLimitMonitorStates(context.Context, []int64) (map[int64][]service.RateLimitMonitorState, error) {
	return nil, nil
}
func (r *group429TransportRepo) ResetRateLimitMonitor(context.Context, int64) error { return nil }
func TestGroup429TransportCountsEachResponseExactlyOnce(t *testing.T) {
	repo := &group429TransportRepo{}
	upstream := ProvideHTTPUpstream(nil, repo)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/429" {
			w.WriteHeader(429)
		} else {
			w.WriteHeader(200)
		}
	}))
	defer server.Close()
	for i, path := range []string{"/429", "/429", "/ok"} {
		req, err := http.NewRequestWithContext(t.Context(), "GET", server.URL+path, nil)
		require.NoError(t, err)
		res, err := upstream.DoWithTLS(req, "", 7, 1, nil)
		require.NoError(t, err)
		res.Body.Close()
		require.Equal(t, min(i+1, 2), repo.calls)
	}
	require.Equal(t, []int64{7, 7}, repo.ids)
}

func TestGroup429FingerprintSQLFencesManualPausePreservesHistory(t *testing.T) {
	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	defer db.Close()
	s := &fingerprintStore{db: db}
	mock.ExpectExec(`DELETE FROM fingerprint_jobs .*NOT \(a.deleted_at.*NOT IN .*\)\)`).WillReturnResult(sqlmock.NewResult(0, 0))
	mock.ExpectExec(`INSERT INTO fingerprint_jobs.*a.manual_schedulable = TRUE`).WillReturnResult(sqlmock.NewResult(0, 0))
	require.NoError(t, s.Reconcile(context.Background()))
	// History deliberately uses identity eligibility, NOT manual scheduling.
	mock.ExpectQuery(`SELECT a.id,g.id,g.name,m.model.*ORDER BY a.id,g.id,m.ord`).WithArgs(sqlmock.AnyArg()).WillReturnRows(sqlmock.NewRows([]string{"id", "gid", "name", "model", "held", "history"}).AddRow(1, 2, "g", "m", true, `[]`))
	history, err := s.History(context.Background(), []int64{1})
	require.NoError(t, err)
	require.Len(t, history[1], 1)
	require.NoError(t, mock.ExpectationsWereMet())
}

// The isolated release fixture supplies a real PostgreSQL schema and the new
// migration. No production credentials or upstream calls are used here.
func TestGroup429PostgresFingerprintManualPause(t *testing.T) {
	dsn := os.Getenv("GROUP429_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL only")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	defer db.Close()
	ctx := context.Background()
	s := &fingerprintStore{db: db}
	_, err = db.Exec(`INSERT INTO groups(id,name,platform,fingerprint_monitor) VALUES(720001,'fp429test','openai','{"enabled":true,"interval_minutes":10,"models":["gpt-6.2-sol"],"pause_on_failure":false}');
 INSERT INTO accounts(id,name,platform,type,schedulable,credentials) VALUES(720001,'fp429test','openai','oauth',true,'{}');
 INSERT INTO account_groups(account_id,group_id) VALUES(720001,720001)`)
	require.NoError(t, err)
	require.NoError(t, s.Reconcile(ctx))
	jobs, err := s.Claim(ctx, 16)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
	owned, err := s.Owns(ctx, jobs[0])
	require.NoError(t, err)
	require.True(t, owned)
	_, err = db.Exec(`UPDATE fingerprint_jobs SET history='[{"at":"2026-11-26T00:00:00Z","status":"pass","reason":"match"}]'; UPDATE accounts SET schedulable=false WHERE id=720001`)
	require.NoError(t, err)
	owned, err = s.Owns(ctx, jobs[0])
	require.NoError(t, err)
	require.False(t, owned)
	require.NoError(t, s.Reconcile(ctx))
	history, err := s.History(ctx, []int64{720001})
	require.NoError(t, err)
	require.Len(t, history[720001], 1)
	require.Len(t, history[720001][0].History, 1)
	_, err = db.Exec(`UPDATE fingerprint_jobs SET lease=NULL,lease_until=NULL,next_at=now()`)
	require.NoError(t, err)
	jobs, err = s.Claim(ctx, 16)
	require.NoError(t, err)
	require.Empty(t, jobs)
	_, err = db.Exec(`UPDATE accounts SET schedulable=true WHERE id=720001`)
	require.NoError(t, err)
	jobs, err = s.Claim(ctx, 16)
	require.NoError(t, err)
	require.Len(t, jobs, 1)
}
