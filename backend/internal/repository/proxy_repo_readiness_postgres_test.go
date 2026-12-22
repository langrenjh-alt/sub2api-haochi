package repository

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	_ "github.com/lib/pq"
	"github.com/stretchr/testify/require"
)

func readinessPostgres(t *testing.T) (*sql.DB, *proxyRepository) {
	t.Helper()
	dsn := os.Getenv("READINESS_TEST_DSN")
	if dsn == "" {
		t.Skip("READINESS_TEST_DSN not set (isolated PostgreSQL only)")
	}
	admin, err := sql.Open("postgres", dsn)
	require.NoError(t, err)
	schema := fmt.Sprintf("readiness_%d", time.Now().UnixNano())
	_, err = admin.Exec(`CREATE SCHEMA ` + schema)
	require.NoError(t, err)
	u, err := url.Parse(dsn)
	require.NoError(t, err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	require.NoError(t, err)
	db.SetMaxOpenConns(24)
	_, err = db.Exec(`CREATE TABLE proxies(
 id BIGSERIAL PRIMARY KEY,name VARCHAR(100) NOT NULL DEFAULT 'test',protocol VARCHAR(20) NOT NULL DEFAULT 'http',host VARCHAR(255) NOT NULL DEFAULT '127.0.0.1',port INTEGER NOT NULL DEFAULT 33130,
 username VARCHAR(100),password VARCHAR(100),status VARCHAR(20) NOT NULL DEFAULT 'active',created_at TIMESTAMPTZ NOT NULL DEFAULT now(),updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),deleted_at TIMESTAMPTZ,
 expires_at TIMESTAMPTZ,fallback_mode VARCHAR(20) NOT NULL DEFAULT 'none',backup_proxy_id BIGINT,expiry_warn_days INTEGER NOT NULL DEFAULT 7,
 kind VARCHAR(20) NOT NULL DEFAULT 'external',local_ipv6_address VARCHAR(45) NOT NULL DEFAULT '',local_ipv6_id VARCHAR(32) NOT NULL DEFAULT '');
 CREATE TABLE accounts(id BIGSERIAL PRIMARY KEY,proxy_id BIGINT REFERENCES proxies(id),deleted_at TIMESTAMPTZ,note TEXT);
 CREATE INDEX accounts_proxy_id_idx ON accounts(proxy_id);
 CREATE TABLE scheduler_outbox(id BIGSERIAL PRIMARY KEY,event_type TEXT,account_id BIGINT,group_id BIGINT,payload JSONB);
 INSERT INTO proxies(kind,local_ipv6_address,local_ipv6_id) VALUES('local_ipv6','2001:db8::1','legacy');
 INSERT INTO accounts(proxy_id) VALUES(1);`)
	require.NoError(t, err)
	migration, err := os.ReadFile(filepath.Join("..", "..", "migrations", "268_local_ipv6_readiness.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	// Verify idempotence and preservation of pre-migration legacy state.
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	var status string
	require.NoError(t, db.QueryRow(`SELECT readiness_status FROM proxies WHERE id=1`).Scan(&status))
	require.Empty(t, status)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	t.Cleanup(func() { _ = client.Close(); _, _ = admin.Exec(`DROP SCHEMA ` + schema + ` CASCADE`); _ = admin.Close() })
	return db, newProxyRepositoryWithSQL(client, db)
}

func TestLocalIPv6ReadinessPostgresClaimsAndCAS(t *testing.T) {
	db, repo := readinessPostgres(t)
	ctx := context.Background()
	const capacity = service.LocalIPv6ReadinessConcurrency
	for i := 0; i < capacity+8; i++ {
		_, err := db.Exec(`INSERT INTO proxies(kind,local_ipv6_address,local_ipv6_id,readiness_status) VALUES('local_ipv6',$1,$2,'ready')`, fmt.Sprintf("2001:db8::%x", i+10), fmt.Sprintf("id%d", i))
		require.NoError(t, err)
	}
	var pending int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM proxies WHERE readiness_status='pending'`).Scan(&pending))
	require.Equal(t, capacity+8, pending, "new insert cannot bypass pending even when caller requests ready")
	var mu sync.Mutex
	var all []service.Proxy
	var failures []error
	var wg sync.WaitGroup
	now := time.Now().UTC()
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rows, err := repo.ClaimLocalIPv6Readiness(ctx, now, capacity/2+1, time.Minute)
			mu.Lock()
			all = append(all, rows...)
			if err != nil {
				failures = append(failures, err)
			}
			mu.Unlock()
		}()
	}
	wg.Wait()
	require.Empty(t, failures)
	require.Len(t, all, capacity, "persisted global lease cap across concurrent claimers")
	seen := map[int64]bool{}
	for _, p := range all {
		require.False(t, seen[p.ID])
		seen[p.ID] = true
		require.NotEqualValues(t, 1, p.ID)
		require.Equal(t, "checking", p.ReadinessLastError)
	}
	// A deleted checking row must free its slot immediately, not after the lease.
	_, err := db.Exec(`UPDATE proxies SET deleted_at=now() WHERE id=$1`, all[3].ID)
	require.NoError(t, err)
	refill, err := repo.ClaimLocalIPv6Readiness(ctx, now.Add(time.Second), capacity, time.Minute)
	require.NoError(t, err)
	require.Len(t, refill, 1)
	require.False(t, seen[refill[0].ID])
	ok, err := repo.CompleteLocalIPv6Readiness(ctx, &all[3], true, "", now.Add(time.Second))
	require.NoError(t, err)
	require.False(t, ok)
	// Successful two-target result becomes ready. The same completion is idempotently stale.
	ok, err = repo.CompleteLocalIPv6Readiness(ctx, &all[0], true, "", now.Add(time.Second))
	require.NoError(t, err)
	require.True(t, ok)
	ok, err = repo.CompleteLocalIPv6Readiness(ctx, &all[0], true, "", now.Add(2*time.Second))
	require.NoError(t, err)
	require.False(t, ok)
	_, err = db.Exec(`INSERT INTO accounts(proxy_id) VALUES($1)`, all[0].ID)
	require.NoError(t, err)
	// Failure retains active/pending and persists only a safe code with retry delay.
	ok, err = repo.CompleteLocalIPv6Readiness(ctx, &all[1], false, "https://user:secret@proxy", now.Add(time.Second))
	require.NoError(t, err)
	require.True(t, ok)
	failed, err := repo.GetByID(ctx, all[1].ID)
	require.NoError(t, err)
	require.Equal(t, "pending", failed.ReadinessStatus)
	require.Equal(t, "active", failed.Status)
	require.Equal(t, "probe_failed", failed.ReadinessLastError)
	require.WithinDuration(t, now.Add(6*time.Second), *failed.ReadinessNextCheckAt, time.Millisecond)
	// Disable/re-enable invalidates the lease and cannot accept its late result.
	_, err = db.Exec(`UPDATE proxies SET status='inactive' WHERE id=$1`, all[2].ID)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE proxies SET status='active' WHERE id=$1`, all[2].ID)
	require.NoError(t, err)
	ok, err = repo.CompleteLocalIPv6Readiness(ctx, &all[2], true, "", now.Add(time.Second))
	require.NoError(t, err)
	require.False(t, ok)
	// Leave one checking row to exercise recovery of the exact same lease
	// after a restart, rather than picking other rows earlier in the queue.
	previous := refill[0]
	_, err = db.Exec(`UPDATE proxies SET status='inactive' WHERE readiness_status='pending' AND id<>$1`, previous.ID)
	require.NoError(t, err)
	early, err := repo.ClaimLocalIPv6Readiness(ctx, now.Add(30*time.Second), capacity, time.Minute)
	require.NoError(t, err)
	require.Empty(t, early)
	reclaimed, err := repo.ClaimLocalIPv6Readiness(ctx, now.Add(2*time.Minute), capacity, time.Minute)
	require.NoError(t, err)
	require.Len(t, reclaimed, 1)
	require.Equal(t, previous.ID, reclaimed[0].ID)
	require.Equal(t, previous.ReadinessAttempts+1, reclaimed[0].ReadinessAttempts)
	ok, err = repo.CompleteLocalIPv6Readiness(ctx, &previous, true, "", now.Add(2*time.Minute+time.Second))
	require.NoError(t, err)
	require.False(t, ok)
	// Address changes invalidate even an otherwise matching claimed identity.
	_, err = db.Exec(`UPDATE proxies SET local_ipv6_address='2001:db8::ffff' WHERE id=$1`, reclaimed[0].ID)
	require.NoError(t, err)
	ok, err = repo.CompleteLocalIPv6Readiness(ctx, &reclaimed[0], true, "", now.Add(2*time.Minute+time.Second))
	require.NoError(t, err)
	require.False(t, ok)
}

func TestLocalIPv6ReadinessPostgresBindingAndAddressGuard(t *testing.T) {
	db, repo := readinessPostgres(t)
	ctx := context.Background()
	var id int64
	require.NoError(t, db.QueryRow(`INSERT INTO proxies(kind,local_ipv6_address,local_ipv6_id) VALUES('local_ipv6','2001:db8::a','new') RETURNING id`).Scan(&id))
	_, err := db.Exec(`INSERT INTO accounts(proxy_id) VALUES($1)`, id)
	require.Error(t, err)
	require.ErrorIs(t, translatePersistenceError(err, nil, nil), service.ErrProxyNotReady)
	_, err = db.Exec(`UPDATE accounts SET proxy_id=$1 WHERE id=1`, id)
	require.Error(t, err)
	_, err = db.Exec(`UPDATE accounts SET note='allowed same old binding',proxy_id=proxy_id WHERE id=1`)
	require.NoError(t, err)
	_, err = db.Exec(`UPDATE proxies SET local_ipv6_address='2001:db8::b' WHERE id=1`)
	require.Error(t, err)
	require.ErrorIs(t, translatePersistenceError(err, nil, nil), service.ErrProxyInUse)
	_, err = db.Exec(`UPDATE proxies SET readiness_status='ready' WHERE id=$1`, id)
	require.NoError(t, err)
	// Hold the exact production change lock before the manager side effect;
	// concurrent binding waits, then observes the committed pending state.
	locked := make(chan struct{})
	release := make(chan struct{})
	changed := make(chan error, 1)
	go func() {
		changed <- repo.WithLocalIPv6AddressChange(ctx, id, func(c context.Context) error {
			count, e := repo.CountAccountsByProxyID(c, id)
			if e != nil {
				return e
			}
			if count != 0 {
				return fmt.Errorf("unexpected binding")
			}
			close(locked)
			<-release
			_, e = dbent.TxFromContext(c).Client().ExecContext(c, `UPDATE proxies SET local_ipv6_address='2001:db8::c' WHERE id=$1`, id)
			return e
		})
	}()
	<-locked
	assigned := make(chan error, 1)
	go func() { _, e := db.Exec(`INSERT INTO accounts(proxy_id) VALUES($1)`, id); assigned <- e }()
	select {
	case e := <-assigned:
		t.Fatalf("binding bypassed address change lock: %v", e)
	case <-time.After(60 * time.Millisecond):
	}
	close(release)
	require.NoError(t, <-changed)
	require.ErrorIs(t, translatePersistenceError(<-assigned, nil, nil), service.ErrProxyNotReady)
}

// This reverses only the isolated fixture's migration. Production rollback keeps
// the additive schema so pending rows stay protected while an older binary runs.
func TestLocalIPv6ReadinessPostgresRollbackCopyPreservesLegacy(t *testing.T) {
	db, _ := readinessPostgres(t)
	var before string
	require.NoError(t, db.QueryRow(`SELECT concat_ws('|',p.id,p.kind,p.local_ipv6_id,p.local_ipv6_address,p.status,a.proxy_id)
 FROM proxies p JOIN accounts a ON a.proxy_id=p.id WHERE p.id=1`).Scan(&before))
	var id int64
	require.NoError(t, db.QueryRow(`INSERT INTO proxies(kind,local_ipv6_address,local_ipv6_id)
 VALUES('local_ipv6','2001:db8::abcd','rollback-copy') RETURNING id`).Scan(&id))
	_, err := db.Exec(`INSERT INTO accounts(proxy_id) VALUES($1)`, id)
	require.ErrorIs(t, translatePersistenceError(err, nil, nil), service.ErrProxyNotReady)
	_, err = db.Exec(`BEGIN;
 DROP TRIGGER accounts_proxy_readiness_guard ON accounts;
 DROP TRIGGER proxies_local_ipv6_readiness_reset ON proxies;
 DROP FUNCTION enforce_account_proxy_readiness();
 DROP FUNCTION reset_local_ipv6_readiness();
 DROP INDEX idx_proxies_readiness_due;
 ALTER TABLE proxies DROP CONSTRAINT proxies_readiness_status_check,
 DROP COLUMN readiness_status,DROP COLUMN readiness_attempts,DROP COLUMN readiness_next_check_at,
 DROP COLUMN readiness_last_error,DROP COLUMN readiness_ready_at;
 COMMIT;`)
	require.NoError(t, err)
	var after string
	require.NoError(t, db.QueryRow(`SELECT concat_ws('|',p.id,p.kind,p.local_ipv6_id,p.local_ipv6_address,p.status,a.proxy_id)
 FROM proxies p JOIN accounts a ON a.proxy_id=p.id WHERE p.id=1`).Scan(&after))
	require.Equal(t, before, after, "rollback copy preserves the original row and original account binding")
	var columns, rows int
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM information_schema.columns
 WHERE table_schema=current_schema() AND table_name='proxies' AND column_name LIKE 'readiness_%'`).Scan(&columns))
	require.Zero(t, columns)
	_, err = db.Exec(`INSERT INTO accounts(proxy_id) VALUES($1)`, id)
	require.NoError(t, err, "isolated rollback restores pre-migration assignment behavior")
	require.NoError(t, db.QueryRow(`SELECT count(*) FROM proxies`).Scan(&rows))
	require.Equal(t, 2, rows, "rollback removes no proxy data")
	t.Log("ROLLBACK_COPY_PASS: legacy row/binding preserved; five readiness fields and two triggers removed; original assignment restored")
}
