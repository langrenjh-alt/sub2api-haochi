package repository

import (
	"context"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// A single account/time index range per eligible member. Account creation
// and explicit resume are hard lower bounds, even after the first tick.
// The opt-in is independent of the temporary 429 protections.
const team5xStallSQL = `WITH eligible_accounts AS (
 SELECT a.id,
   GREATEST(statement_timestamp()-interval '10 minutes', a.created_at+interval '10 minutes',
            (a.extra#>>'{team5x_stall_guard,resumed_at}')::timestamptz) AS since
 FROM accounts a
 JOIN account_groups ag ON ag.account_id=a.id AND ag.group_id=2
 JOIN groups g ON g.id=ag.group_id
 WHERE EXISTS (SELECT 1 FROM settings WHERE key='team5x_stall_guard:2' AND value='enabled')
   AND ($1::bigint=0 OR a.id=$1) AND g.status='active' AND g.deleted_at IS NULL
   AND g.platform='openai' AND lower(btrim(g.name))='team5x'
   AND a.platform='openai' AND a.type='oauth' AND a.parent_account_id IS NULL
   AND a.status='active' AND a.deleted_at IS NULL AND a.manual_schedulable AND a.schedulable
   AND a.created_at<=statement_timestamp()-interval '10 minutes'
   AND NOT (a.auto_pause_on_expired AND a.expires_at IS NOT NULL AND a.expires_at<=statement_timestamp())
   AND NOT EXISTS (SELECT 1 FROM account_groups x WHERE x.account_id=a.id AND x.group_id<>2)
)
SELECT a.id, counts.hits, counts.total
FROM eligible_accounts a CROSS JOIN LATERAL (
 SELECT count(*) FILTER (WHERE ` + stallHitSQL + `) AS hits, count(*) AS total
 FROM (
    SELECT first_token_ms, ` + stallDurationSQL + ` AS elapsed_ms
    FROM usage_logs
    WHERE account_id=a.id AND group_id=2 AND request_type IN ($2,$3)
      AND created_at>=a.since AND created_at<statement_timestamp()
      AND ` + stallCandidateSQL + `
 ) sample
 WHERE ` + stallValidSQL + `
) counts
WHERE counts.total>=20 AND counts.hits*100 > counts.total*30`

func (r *accountRepository) Team5xStallCandidates(ctx context.Context) ([]int64, error) {
	rows, err := r.sql.QueryContext(ctx, team5xStallSQL, 0, service.RequestTypeStream, service.RequestTypeWSV2)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []int64
	for rows.Next() {
		var id, hits, total int64
		if err := rows.Scan(&id, &hits, &total); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// Recompute for this account under the same membership fence as the 429
// guard. A concurrent manual action, competing worker or expired sample
// invalidates the decision. The normal scheduler trigger applies the hold.
const pauseTeam5xStallSQL = `
WITH decision AS (` + team5xStallSQL + `)
UPDATE accounts a SET manual_schedulable=false, updated_at=statement_timestamp(),
 extra=COALESCE(a.extra,'{}'::jsonb) || jsonb_build_object('team5x_stall_guard',
  jsonb_build_object('group_id',2,'hits',d.hits,'total',d.total,'triggered_at',statement_timestamp()))
FROM decision d WHERE a.id=d.id AND a.id=$1
RETURNING d.hits,d.total`

func (r *accountRepository) PauseTeam5xStall(ctx context.Context, id int64) (int64, int64, error) {
	if id <= 0 {
		return 0, 0, nil
	}
	op, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	tx, err := r.client.Tx(op)
	if err != nil {
		return 0, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	rows, err := client.QueryContext(op, lockTeam5xGuardSQL, id)
	if err != nil {
		return 0, 0, err
	}
	locked := rows.Next()
	if err = rows.Close(); err != nil {
		return 0, 0, err
	}
	if err = rows.Err(); err != nil || !locked {
		return 0, 0, err
	}
	rows, err = client.QueryContext(op, pauseTeam5xStallSQL, id, service.RequestTypeStream, service.RequestTypeWSV2)
	if err != nil {
		return 0, 0, err
	}
	var hits, total int64
	if rows.Next() {
		err = rows.Scan(&hits, &total)
	}
	if closeErr := rows.Close(); closeErr != nil {
		return 0, 0, closeErr
	}
	if err != nil {
		return 0, 0, err
	}
	if err = rows.Err(); err != nil || total == 0 {
		return 0, 0, err
	}
	if err = enqueueSchedulerOutbox(op, client, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		return 0, 0, err
	}
	if err = tx.Commit(); err != nil {
		return 0, 0, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, id)
	return hits, total, nil
}
