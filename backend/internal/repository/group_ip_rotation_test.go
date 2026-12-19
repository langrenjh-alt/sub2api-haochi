package repository

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

func TestGroupIPRotationProxySelection(t *testing.T) {
	current := sql.NullInt64{Int64: 1, Valid: true}
	for i := 0; i < 100; i++ {
		id, found, err := chooseGroupIPRotationProxy([]int64{1, 2, 3}, map[int64]int64{1: 0, 2: 8, 3: 1}, current, "least_used")
		require.NoError(t, err)
		require.True(t, found)
		require.EqualValues(t, 3, id, "current proxy must be excluded even if it is emptiest")
		id, found, err = chooseGroupIPRotationProxy([]int64{1, 2, 3}, nil, current, "random")
		require.NoError(t, err)
		require.True(t, found)
		require.Contains(t, []int64{2, 3}, id)
	}
	for _, pool := range [][]int64{nil, {1}} {
		_, found, err := chooseGroupIPRotationProxy(pool, nil, current, "random")
		require.NoError(t, err)
		require.False(t, found)
	}
	id, found, err := chooseGroupIPRotationProxy([]int64{2}, nil, sql.NullInt64{}, "least_used")
	require.NoError(t, err)
	require.True(t, found)
	require.EqualValues(t, 2, id, "an unbound account receives a managed proxy")
	_, _, err = chooseGroupIPRotationProxy([]int64{2}, nil, current, "bogus")
	require.Error(t, err)
}

func TestGroupIPRotationLockAndReconcileFailuresRollback(t *testing.T) {
	for _, tc := range []struct {
		name string
		lock bool
		err  error
	}{
		{"replica lock is already held", false, nil},
		{"database lock failure", false, errors.New("lock failed")},
		{"reconcile failure", true, errors.New("reconcile failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db, mock, err := sqlmock.New()
			require.NoError(t, err)
			defer db.Close()
			mock.ExpectBegin()
			q := mock.ExpectQuery(`SELECT pg_try_advisory_xact_lock`).WithArgs(groupIPRotationLock)
			if tc.name == "database lock failure" {
				q.WillReturnError(tc.err)
			} else {
				q.WillReturnRows(sqlmock.NewRows([]string{"locked"}).AddRow(tc.lock))
			}
			if tc.lock {
				mock.ExpectQuery(`SELECT EXISTS`).WillReturnRows(sqlmock.NewRows([]string{"enabled"}).AddRow(true))
				mock.ExpectExec(`DELETE FROM group_ip_rotation_jobs`).WillReturnError(tc.err)
			}
			mock.ExpectRollback()
			result, err := NewGroupIPRotationStore(db).Rotate(context.Background(), 200)
			require.Equal(t, service.GroupIPRotationResult{}, result)
			if tc.err != nil {
				require.ErrorIs(t, err, tc.err)
			} else {
				require.NoError(t, err)
			}
			require.NoError(t, mock.ExpectationsWereMet())
		})
	}
}

// This test uses a real PostgreSQL connection but only owns a unique temporary
// schema. It neither reads nor mutates the application's tables. Use a separate
// test database role with CREATE privilege, not a production application DSN.
func TestGroupIPRotationPostgres(t *testing.T) {
	dsn := os.Getenv("GROUP_IP_ROTATION_TEST_DSN")
	if dsn == "" {
		t.Skip("GROUP_IP_ROTATION_TEST_DSN is not set")
	}
	db, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	schema := fmt.Sprintf("group_ip_rotation_test_%d", time.Now().UnixNano())
	ctx := context.Background()
	_, err = db.ExecContext(ctx, `CREATE SCHEMA `+schema)
	require.NoError(t, err)
	t.Cleanup(func() {
		_, dropErr := db.ExecContext(context.Background(), `DROP SCHEMA `+schema+` CASCADE`)
		if dropErr != nil {
			t.Error(dropErr)
		}
		db.Close()
	})
	_, err = db.ExecContext(ctx, `SET search_path TO `+schema)
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, `
 CREATE TABLE groups(id bigint PRIMARY KEY,status text NOT NULL DEFAULT 'active',deleted_at timestamptz);
 CREATE TABLE proxies(id bigint PRIMARY KEY,status text NOT NULL DEFAULT 'active',kind text NOT NULL DEFAULT 'external',readiness_status text NOT NULL DEFAULT '',expires_at timestamptz,deleted_at timestamptz);
 CREATE TABLE accounts(id bigint PRIMARY KEY,proxy_id bigint REFERENCES proxies(id),proxy_fallback_origin_id bigint,
 type text NOT NULL DEFAULT 'apikey',extra jsonb NOT NULL DEFAULT '{}',updated_at timestamptz NOT NULL DEFAULT now(),deleted_at timestamptz);
 CREATE TABLE account_groups(account_id bigint REFERENCES accounts(id),group_id bigint REFERENCES groups(id),PRIMARY KEY(account_id,group_id));
 CREATE TABLE scheduler_outbox(id bigserial PRIMARY KEY,event_type text,account_id bigint);`)
	require.NoError(t, err)
	migration, err := os.ReadFile("../../migrations/264_group_ip_rotation.sql")
	require.NoError(t, err)
	_, err = db.ExecContext(ctx, string(migration))
	require.NoError(t, err)
	store := NewGroupIPRotationStore(db)
	exec := func(query string) {
		t.Helper()
		_, err := db.ExecContext(ctx, query)
		require.NoError(t, err)
	}
	scalar := func(query string) int {
		t.Helper()
		var n int
		require.NoError(t, db.QueryRowContext(ctx, query).Scan(&n))
		return n
	}
	reset := func() {
		exec(`TRUNCATE group_ip_rotation_jobs,account_groups,accounts,groups,proxies,scheduler_outbox CASCADE`)
	}
	forceDue := func() { exec(`UPDATE group_ip_rotation_jobs SET next_at=now()-interval '1 second'`) }
	policy := `'{"enabled":true,"interval_minutes":1,"strategy":"least_used"}'`
	t.Run("upgrade stays disabled", func(t *testing.T) {
		reset()
		exec(`INSERT INTO groups(id) VALUES(10); INSERT INTO proxies(id) VALUES(1),(2);
 INSERT INTO accounts(id,proxy_id) VALUES(1,1); INSERT INTO account_groups VALUES(1,10)`)
		result, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, service.GroupIPRotationResult{}, result)
		require.Equal(t, 0, scalar(`SELECT count(*) FROM group_ip_rotation_jobs`))
		require.Equal(t, 1, scalar(`SELECT proxy_id FROM accounts WHERE id=1`))
	})
	t.Run("period dynamic least used and restart", func(t *testing.T) {
		reset()
		exec(`INSERT INTO groups(id,ip_rotation) VALUES(10,` + policy + `);
 INSERT INTO proxies(id) VALUES(1),(2),(3),(4),(5),(6);
 UPDATE proxies SET expires_at=now()-interval '1 second' WHERE id=4;
 UPDATE proxies SET status='disabled' WHERE id=5;
 UPDATE proxies SET deleted_at=now() WHERE id=6;
 INSERT INTO accounts(id,proxy_id,proxy_fallback_origin_id,extra) SELECT id,1,4,'{"upstream_billing_probe":{},"keep":true}' FROM generate_series(1,5) id;
 INSERT INTO accounts(id,proxy_id) VALUES(100,3);
 INSERT INTO account_groups SELECT id,10 FROM accounts WHERE id<100`)
		result, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, 0, result.Rotated)
		require.Equal(t, 5, scalar(`SELECT count(*) FROM group_ip_rotation_jobs WHERE next_at>now()+interval '50 seconds'`))
		forceDue()
		result, err = store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, 5, result.Rotated)
		require.Equal(t, 5, scalar(`SELECT count(*) FROM accounts WHERE id<100 AND proxy_id IN(2,3)`))
		require.LessOrEqual(t, scalar(`SELECT abs((SELECT count(*) FROM accounts WHERE proxy_id=2)-(SELECT count(*) FROM accounts WHERE proxy_id=3))`), 1)
		require.Equal(t, 5, scalar(`SELECT count(*) FROM scheduler_outbox WHERE event_type='account_changed'`))
		require.Equal(t, 5, scalar(`SELECT count(*) FROM accounts WHERE id<100 AND proxy_fallback_origin_id IS NULL AND NOT(extra?'upstream_billing_probe') AND extra?'keep'`))
		result, err = NewGroupIPRotationStore(db).Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, service.GroupIPRotationResult{}, result, "process restart must not cause an early second rotation")
	})
	t.Run("single and empty pool preserve binding", func(t *testing.T) {
		for _, empty := range []bool{false, true} {
			reset()
			exec(`INSERT INTO groups(id,ip_rotation) VALUES(10,` + policy + `); INSERT INTO proxies(id) VALUES(1);
 INSERT INTO accounts(id,proxy_id) VALUES(1,1); INSERT INTO account_groups VALUES(1,10)`)
			if empty {
				exec(`UPDATE proxies SET status='disabled'`)
			}
			_, err := store.Rotate(ctx, 200)
			require.NoError(t, err)
			forceDue()
			result, err := store.Rotate(ctx, 200)
			require.NoError(t, err)
			require.Equal(t, service.GroupIPRotationResult{Skipped: 1}, result)
			require.Equal(t, 1, scalar(`SELECT proxy_id FROM accounts WHERE id=1`))
			require.Equal(t, 0, scalar(`SELECT count(*) FROM scheduler_outbox`))
			require.Equal(t, 1, scalar(`SELECT count(*) FROM group_ip_rotation_jobs WHERE next_at>now()`))
		}
	})

	t.Run("pending local cannot replace an existing binding", func(t *testing.T) {
		reset()
		exec(`INSERT INTO groups(id,ip_rotation) VALUES(10,` + policy + `);INSERT INTO proxies(id) VALUES(1),(2);
   UPDATE proxies SET kind='local_ipv6',readiness_status='pending' WHERE id=2;
   INSERT INTO accounts(id,proxy_id) VALUES(1,1);INSERT INTO account_groups VALUES(1,10)`)
		_, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		forceDue()
		result, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, service.GroupIPRotationResult{Skipped: 1}, result)
		require.Equal(t, 1, scalar(`SELECT proxy_id FROM accounts WHERE id=1`))
		require.Equal(t, 0, scalar(`SELECT count(*) FROM scheduler_outbox`))
		exec(`UPDATE proxies SET readiness_status='ready' WHERE id=2`)
		forceDue()
		result, err = store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, 1, result.Rotated)
		require.Equal(t, 2, scalar(`SELECT proxy_id FROM accounts WHERE id=1`))
	})
	t.Run("shared membership and disable", func(t *testing.T) {
		reset()
		exec(`INSERT INTO groups(id,ip_rotation) VALUES(10,'{"enabled":true,"interval_minutes":10,"strategy":"random"}'),
 (20,'{"enabled":true,"interval_minutes":2,"strategy":"random"}'),(30,'{"enabled":true,"interval_minutes":2,"strategy":"least_used"}');
 INSERT INTO proxies(id) VALUES(1),(2); INSERT INTO accounts(id,proxy_id) VALUES(1,1);
 INSERT INTO account_groups VALUES(1,10),(1,20),(1,30)`)
		_, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, 20, scalar(`SELECT group_id FROM group_ip_rotation_jobs`))
		forceDue()
		result, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, 1, result.Rotated)
		require.Equal(t, 1, scalar(`SELECT count(*) FROM scheduler_outbox`))
		exec(`UPDATE groups SET ip_rotation=jsonb_set(ip_rotation,'{enabled}','false') WHERE id IN(20,30)`)
		_, err = store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, 10, scalar(`SELECT group_id FROM group_ip_rotation_jobs`))
		require.Equal(t, 1, scalar(`SELECT count(*) FROM group_ip_rotation_jobs WHERE next_at>now()+interval '9 minutes'`))
		exec(`UPDATE groups SET ip_rotation=jsonb_set(ip_rotation,'{enabled}','false')`)
		forceDue()
		_, err = store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, 0, scalar(`SELECT count(*) FROM group_ip_rotation_jobs`))
	})
	t.Run("outbox failure rolls binding and schedule back", func(t *testing.T) {
		reset()
		exec(`INSERT INTO groups(id,ip_rotation) VALUES(10,` + policy + `); INSERT INTO proxies(id) VALUES(1),(2);
 INSERT INTO accounts(id,proxy_id) VALUES(1,1); INSERT INTO account_groups VALUES(1,10)`)
		_, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		forceDue()
		exec(`ALTER TABLE scheduler_outbox ADD CONSTRAINT reject_test_events CHECK(false)`)
		result, err := store.Rotate(ctx, 200)
		require.Error(t, err)
		require.Equal(t, service.GroupIPRotationResult{}, result)
		require.Equal(t, 1, scalar(`SELECT proxy_id FROM accounts WHERE id=1`))
		require.Equal(t, 1, scalar(`SELECT count(*) FROM group_ip_rotation_jobs WHERE next_at<now()`))
		exec(`ALTER TABLE scheduler_outbox DROP CONSTRAINT reject_test_events`)
	})
	t.Run("replica lock prevents duplicate work", func(t *testing.T) {
		other, err := sql.Open("postgres", dsn)
		require.NoError(t, err)
		defer other.Close()
		tx, err := other.BeginTx(ctx, nil)
		require.NoError(t, err)
		defer tx.Rollback()
		_, err = tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, groupIPRotationLock)
		require.NoError(t, err)
		result, err := store.Rotate(ctx, 200)
		require.NoError(t, err)
		require.Equal(t, service.GroupIPRotationResult{}, result)
	})
	t.Run("membership deletion removes schedule", func(t *testing.T) {
		exec(`DELETE FROM account_groups`)
		require.Equal(t, 0, scalar(`SELECT count(*) FROM group_ip_rotation_jobs`))
	})
	t.Log("PostgreSQL: disabled, interval, dynamic least-used, filtering, restart, empty/single pool, multigroup, disable, transactional outbox rollback, replica lock, FK cleanup passed")
}

func TestGroupIPRotationSQLContract(t *testing.T) {
	for _, fragment := range []string{"DISTINCT ON (a.id)", "ON CONFLICT(account_id)", "group_ip_rotation_jobs.policy IS DISTINCT FROM EXCLUDED.policy"} {
		require.True(t, strings.Contains(groupIPRotationReconcile, fragment), fragment)
	}
}
