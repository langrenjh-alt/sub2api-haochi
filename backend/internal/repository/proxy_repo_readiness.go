package repository

import (
	"context"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"time"

	"github.com/Wei-Shaw/sub2api/ent/proxy"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// ClaimLocalIPv6Readiness uses one short database-wide claim lock, not a lock
// held during network I/O. Persisted checking leases bound concurrent workers
// across application processes and are recoverable after a process crash.
func (r *proxyRepository) ClaimLocalIPv6Readiness(ctx context.Context, now time.Time, limit int, lease time.Duration) ([]service.Proxy, error) {
	if limit < 1 {
		return nil, nil
	}
	if limit > service.LocalIPv6ReadinessConcurrency {
		limit = service.LocalIPv6ReadinessConcurrency
	}
	if lease < 45*time.Second {
		lease = 60 * time.Second
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	c := tx.Client()
	if _, err = c.ExecContext(ctx, `SELECT pg_advisory_xact_lock(72624133130)`); err != nil {
		return nil, err
	}
	rows, err := c.QueryContext(ctx, `SELECT count(*) FROM proxies
 WHERE deleted_at IS NULL AND kind='local_ipv6' AND status='active'
 AND readiness_status='pending' AND readiness_last_error='checking'
 AND readiness_next_check_at > $1`, now)
	if err != nil {
		return nil, err
	}
	var active int
	if rows.Next() {
		err = rows.Scan(&active)
	}
	rowErr := rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	if rowErr != nil {
		return nil, rowErr
	}
	if available := service.LocalIPv6ReadinessConcurrency - active; limit > available {
		limit = available
	}
	if limit <= 0 {
		return nil, tx.Commit()
	}
	rows, err = c.QueryContext(ctx, `WITH due AS (
 SELECT id FROM proxies WHERE deleted_at IS NULL AND kind='local_ipv6'
 AND status='active' AND readiness_status='pending'
 AND (readiness_next_check_at IS NULL OR readiness_next_check_at <= $1)
 ORDER BY readiness_next_check_at NULLS FIRST,id FOR UPDATE SKIP LOCKED LIMIT $2
 ) UPDATE proxies p SET readiness_attempts=p.readiness_attempts+1,
 readiness_last_error='checking',readiness_next_check_at=$3,updated_at=$1
 FROM due WHERE p.id=due.id RETURNING p.id`, now, limit, now.Add(lease))
	if err != nil {
		return nil, err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		ids = append(ids, id)
	}
	rowErr = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	if rowErr != nil {
		return nil, rowErr
	}
	var out []service.Proxy
	if len(ids) > 0 {
		entities, e := c.Proxy.Query().Where(proxy.IDIn(ids...)).All(ctx)
		if e != nil {
			return nil, e
		}
		for _, entity := range entities {
			out = append(out, *proxyEntityToService(entity))
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return out, nil
}

// CompleteLocalIPv6Readiness is a compare-and-swap against the exact claimed
// identity and lease. Late results cannot resurrect a deleted, disabled, edited,
// or re-claimed proxy. Error strings are a closed safe vocabulary.
func (r *proxyRepository) CompleteLocalIPv6Readiness(ctx context.Context, claimed *service.Proxy, ready bool, failure string, now time.Time) (bool, error) {
	if claimed == nil || claimed.ReadinessNextCheckAt == nil || claimed.ReadinessStatus != service.ProxyReadinessPending {
		return false, nil
	}
	nextStatus := service.ProxyReadinessPending
	var next, readyAt any
	if ready {
		nextStatus = service.ProxyReadinessReady
		readyAt = now
		failure = ""
	} else {
		next = now.Add(service.LocalIPv6ReadinessBackoff(claimed.ReadinessAttempts))
		failure = service.SafeLocalIPv6ReadinessError(failure)
	}
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	c := tx.Client()
	res, err := c.ExecContext(ctx, `UPDATE proxies SET readiness_status=$1,
 readiness_next_check_at=$2,readiness_last_error=$3,readiness_ready_at=$4,updated_at=$5
 WHERE id=$6 AND deleted_at IS NULL AND kind='local_ipv6' AND status='active'
 AND local_ipv6_id=$7 AND local_ipv6_address=$8 AND readiness_status='pending'
 AND readiness_attempts=$9 AND readiness_next_check_at=$10 AND readiness_next_check_at > $5 AND readiness_last_error='checking'`,
		nextStatus, next, failure, readyAt, now, claimed.ID, claimed.LocalIPv6ID, claimed.LocalIPv6Address, claimed.ReadinessAttempts, *claimed.ReadinessNextCheckAt)
	if err != nil {
		return false, err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if count == 0 {
		return false, tx.Commit()
	}
	// Keep any scheduling snapshots consistent in the same transaction. New
	// pending rows normally have no bindings, and legacy rows are never claimed.
	rows, err := c.QueryContext(ctx, `SELECT id FROM accounts WHERE proxy_id=$1 AND deleted_at IS NULL`, claimed.ID)
	if err != nil {
		return false, err
	}
	var accountIDs []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			break
		}
		accountIDs = append(accountIDs, id)
	}
	rowErr := rows.Err()
	_ = rows.Close()
	if err != nil {
		return false, err
	}
	if rowErr != nil {
		return false, rowErr
	}
	if err = enqueueProxyProbeAccountChanges(ctx, c, accountIDs); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	return true, nil
}

// The per-proxy lock is acquired before any manager address mutation. Account
// assignment's trigger takes FOR SHARE on this same row, closing the previous
// count->manager->database race without locking unrelated proxies.
func (r *proxyRepository) WithLocalIPv6AddressChange(ctx context.Context, id int64, fn func(context.Context) error) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Client().QueryContext(ctx, `SELECT id FROM proxies WHERE id=$1 AND deleted_at IS NULL FOR UPDATE`, id)
	if err != nil {
		return err
	}
	found := rows.Next()
	rowErr := rows.Err()
	_ = rows.Close()
	if rowErr != nil {
		return rowErr
	}
	if !found {
		return service.ErrProxyNotFound
	}
	if err = fn(dbent.NewTxContext(ctx, tx)); err != nil {
		return err
	}
	return translatePersistenceError(tx.Commit(), nil, nil)
}
