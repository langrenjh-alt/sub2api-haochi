package repository

import (
	"context"
	"crypto/rand"
	"database/sql"
	"fmt"
	"math/big"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

type groupIPRotationStore struct{ db *sql.DB }

func NewGroupIPRotationStore(db *sql.DB) service.GroupIPRotationStore {
	return &groupIPRotationStore{db: db}
}

const groupIPRotationLock int64 = 782617742640

// Each account has one effective policy, even if it belongs to several groups:
// shortest interval first, then lowest group ID. No credentials or direct
// connections are used to discover the pool: it is the managed proxies table.
const groupIPRotationEnabled = `g.deleted_at IS NULL AND g.status='active'
 AND g.ip_rotation @> '{"enabled":true}'`

const groupIPRotationReconcile = `INSERT INTO group_ip_rotation_jobs(account_id,group_id,policy,next_at)
 SELECT DISTINCT ON (a.id) a.id,g.id,g.ip_rotation,
 now()+make_interval(mins=>(g.ip_rotation->>'interval_minutes')::int)
 FROM accounts a JOIN account_groups ag ON ag.account_id=a.id JOIN groups g ON g.id=ag.group_id
 WHERE a.deleted_at IS NULL AND ` + groupIPRotationEnabled + `
 ORDER BY a.id,(g.ip_rotation->>'interval_minutes')::int,g.id
 ON CONFLICT(account_id) DO UPDATE SET group_id=EXCLUDED.group_id,policy=EXCLUDED.policy,next_at=EXCLUDED.next_at
 WHERE group_ip_rotation_jobs.group_id IS DISTINCT FROM EXCLUDED.group_id
 OR group_ip_rotation_jobs.policy IS DISTINCT FROM EXCLUDED.policy`

type groupIPRotationAccount struct {
	id, groupID int64
	proxyID     sql.NullInt64
	minutes     int
	strategy    string
}

func (s *groupIPRotationStore) Rotate(ctx context.Context, batch int) (service.GroupIPRotationResult, error) {
	var result service.GroupIPRotationResult
	if batch <= 0 {
		batch = 200
	}
	if batch > 1000 {
		batch = 1000
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()
	var locked bool
	if err = tx.QueryRowContext(ctx, `SELECT pg_try_advisory_xact_lock($1)`, groupIPRotationLock).Scan(&locked); err != nil || !locked {
		return result, err
	}
	// The overwhelmingly common upgrade state is fully disabled. Avoid joining
	// the account table or counting proxy usage on this five-second fast path.
	var enabled bool
	if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM groups g WHERE `+groupIPRotationEnabled+`)`).Scan(&enabled); err != nil {
		return result, err
	}
	if !enabled {
		if _, err = tx.ExecContext(ctx, `DELETE FROM group_ip_rotation_jobs`); err != nil {
			return result, err
		}
		return result, tx.Commit()
	}
	// Drop disabled/deleted policies and removed members before resolving policy
	// conflicts. Re-enabling after reconciliation starts a fresh full interval.
	if _, err = tx.ExecContext(ctx, `DELETE FROM group_ip_rotation_jobs j WHERE NOT EXISTS (
 SELECT 1 FROM accounts a JOIN account_groups ag ON ag.account_id=a.id JOIN groups g ON g.id=ag.group_id
 WHERE a.id=j.account_id AND a.deleted_at IS NULL AND `+groupIPRotationEnabled+`)`); err != nil {
		return result, err
	}
	if _, err = tx.ExecContext(ctx, groupIPRotationReconcile); err != nil {
		return result, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT j.account_id,j.group_id,a.proxy_id,
 (j.policy->>'interval_minutes')::int,j.policy->>'strategy'
 FROM group_ip_rotation_jobs j JOIN accounts a ON a.id=j.account_id
 JOIN groups g ON g.id=j.group_id JOIN account_groups ag ON (ag.account_id,ag.group_id)=(j.account_id,j.group_id)
 WHERE j.next_at<=now() AND a.deleted_at IS NULL AND j.policy=g.ip_rotation AND `+groupIPRotationEnabled+`
 ORDER BY j.next_at,j.account_id LIMIT $1 FOR UPDATE OF g,a,j,ag SKIP LOCKED`, batch)
	if err != nil {
		return result, err
	}
	var accounts []groupIPRotationAccount
	for rows.Next() {
		var a groupIPRotationAccount
		if err = rows.Scan(&a.id, &a.groupID, &a.proxyID, &a.minutes, &a.strategy); err != nil {
			rows.Close()
			return result, err
		}
		accounts = append(accounts, a)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}
	if len(accounts) == 0 {
		return result, tx.Commit()
	}
	// Lock eligible proxy rows so a concurrent expiry/delete cannot invalidate a
	// selected target before commit. Never clear a binding when no target exists.
	rows, err = tx.QueryContext(ctx, `SELECT id FROM proxies WHERE deleted_at IS NULL AND status='active'
 AND (kind<>'local_ipv6' OR readiness_status IN ('','ready'))
 AND (expires_at IS NULL OR expires_at>now()) ORDER BY id FOR SHARE`)
	if err != nil {
		return result, err
	}
	var pool []int64
	for rows.Next() {
		var id int64
		if err = rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		pool = append(pool, id)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}
	counts := make(map[int64]int64)
	rows, err = tx.QueryContext(ctx, `SELECT proxy_id,count(*) FROM accounts WHERE deleted_at IS NULL AND proxy_id IS NOT NULL GROUP BY proxy_id`)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var id, count int64
		if err = rows.Scan(&id, &count); err != nil {
			rows.Close()
			return result, err
		}
		counts[id] = count
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return result, err
	}
	if err = rows.Close(); err != nil {
		return result, err
	}
	for _, a := range accounts {
		id, found, pickErr := chooseGroupIPRotationProxy(pool, counts, a.proxyID, a.strategy)
		if pickErr != nil {
			return service.GroupIPRotationResult{}, pickErr
		}
		if found {
			// The outbox and proxy change share this transaction. Invalidate
			// egress-dependent billing observations, not tokens or manual settings.
			if _, err = tx.ExecContext(ctx, `WITH changed AS (
 UPDATE accounts SET proxy_id=$2,proxy_fallback_origin_id=NULL,
 extra=CASE WHEN type='apikey' THEN extra-'upstream_billing_probe' ELSE extra END,updated_at=now()
 WHERE id=$1 AND deleted_at IS NULL RETURNING id)
 INSERT INTO scheduler_outbox(event_type,account_id) SELECT 'account_changed',id FROM changed`, a.id, id); err != nil {
				return service.GroupIPRotationResult{}, err
			}
			if a.proxyID.Valid {
				counts[a.proxyID.Int64]--
			}
			counts[id]++
			result.Rotated++
		} else {
			result.Skipped++
		}
		if _, err = tx.ExecContext(ctx, `UPDATE group_ip_rotation_jobs SET next_at=now()+make_interval(mins=>$2) WHERE account_id=$1`, a.id, a.minutes); err != nil {
			return service.GroupIPRotationResult{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return service.GroupIPRotationResult{}, err
	}
	return result, nil
}

func chooseGroupIPRotationProxy(pool []int64, counts map[int64]int64, current sql.NullInt64, strategy string) (int64, bool, error) {
	var candidates []int64
	var lowest int64
	for _, id := range pool {
		if current.Valid && current.Int64 == id {
			continue
		}
		switch strategy {
		case "random":
			candidates = append(candidates, id)
		case "least_used":
			if len(candidates) == 0 || counts[id] < lowest {
				lowest = counts[id]
				candidates = []int64{id}
			} else if counts[id] == lowest {
				candidates = append(candidates, id)
			}
		default:
			return 0, false, fmt.Errorf("invalid group IP rotation strategy %q", strategy)
		}
	}
	if len(candidates) == 0 {
		return 0, false, nil
	}
	index, err := rand.Int(rand.Reader, big.NewInt(int64(len(candidates))))
	if err != nil {
		return 0, false, err
	}
	return candidates[index.Int64()], true, nil
}
