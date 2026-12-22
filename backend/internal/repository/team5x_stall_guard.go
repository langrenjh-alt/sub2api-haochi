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
 SELECT a.id, COALESCE(a.extra#>>'{team5x_stall_guard,resumed_at}','') AS resumed_at,
   GREATEST(statement_timestamp()-interval '10 minutes', a.created_at+interval '10 minutes',
            (a.extra#>>'{team5x_stall_guard,resumed_at}')::timestamptz) AS since
 FROM accounts a
 JOIN account_groups ag ON ag.account_id=a.id AND ag.group_id=2
 JOIN groups g ON g.id=ag.group_id
 WHERE EXISTS (SELECT 1 FROM settings WHERE key='team5x_stall_guard:2' AND value IN ('enabled','enabled-v2'))
   AND COALESCE((SELECT value FROM settings WHERE key='team5x_stall_policy:2'),'')=$6::text
   AND NOT (COALESCE(a.extra#>>'{team5x_stall_guard,action}','')='deprioritize'
            AND a.extra#>>'{team5x_stall_guard,resumed_at}' IS NULL)
   AND ($1::bigint=0 OR a.id=$1) AND g.status='active' AND g.deleted_at IS NULL
   AND g.platform='openai' AND lower(btrim(g.name))='team5x'
   AND a.platform='openai' AND a.type='oauth' AND a.parent_account_id IS NULL
   AND a.status='active' AND a.deleted_at IS NULL AND a.manual_schedulable AND a.schedulable
   AND a.created_at<=statement_timestamp()-interval '10 minutes'
   AND NOT (a.auto_pause_on_expired AND a.expires_at IS NOT NULL AND a.expires_at<=statement_timestamp())
   AND NOT EXISTS (SELECT 1 FROM account_groups x WHERE x.account_id=a.id AND x.group_id<>2)
)
SELECT a.id, a.resumed_at, counts.hits, counts.total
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
WHERE counts.total>=$4::bigint AND counts.hits*100 > counts.total*$5::bigint`

func (r *accountRepository) Team5xStallCandidates(ctx context.Context, scan service.Team5xStallScan) ([]service.Team5xStallCandidate, error) {
	p := scan.Policy
	if !p.Enabled || !p.Valid() {
		return nil, nil
	}
	rows, err := r.sql.QueryContext(ctx, team5xStallSQL, 0, service.RequestTypeStream, service.RequestTypeWSV2, p.MinSamples, p.Threshold, scan.Revision)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []service.Team5xStallCandidate
	for rows.Next() {
		var c service.Team5xStallCandidate
		var hits, total int64
		if err := rows.Scan(&c.AccountID, &c.ResumeAt, &hits, &total); err != nil {
			return nil, err
		}
		ids = append(ids, c)
	}
	return ids, rows.Err()
}

// Recompute for this account under the same membership fence as the 429
// guard. A concurrent manual action, competing worker or expired sample
// invalidates the decision. The normal scheduler trigger applies the hold.
const applyTeam5xStallSQL = `
WITH decision AS (` + team5xStallSQL + `),
target AS (
 SELECT d.*, a.priority AS old_priority, a.concurrency AS old_concurrency,
    CASE WHEN $9::text='deprioritize' THEN GREATEST(a.priority,$10::integer) ELSE a.priority END AS priority,
    CASE WHEN $9::text='deprioritize' THEN LEAST(a.concurrency,$11::integer) ELSE a.concurrency END AS concurrency
 FROM decision d JOIN accounts a ON a.id=d.id WHERE d.resumed_at=$7::text
)
UPDATE accounts a SET manual_schedulable=CASE WHEN $9='pause' THEN false ELSE a.manual_schedulable END,
 priority=d.priority, concurrency=d.concurrency, updated_at=statement_timestamp(),
 extra=COALESCE(a.extra,'{}'::jsonb) || jsonb_build_object('team5x_stall_guard',
  jsonb_build_object('group_id',2,'hits',d.hits,'total',d.total,'triggered_at',statement_timestamp(),
    'threshold',$5,'min_samples',$4,'consecutive',$8::integer,'action',$9,
    'priority',d.priority,'concurrency',d.concurrency,'old_priority',d.old_priority,'old_concurrency',d.old_concurrency))
FROM target d WHERE a.id=d.id AND a.id=$1
RETURNING d.hits,d.total`

func (r *accountRepository) ApplyTeam5xStall(ctx context.Context, scan service.Team5xStallScan, c service.Team5xStallCandidate) (int64, int64, error) {
	id, p := c.AccountID, scan.Policy
	if id <= 0 || !p.Enabled || !p.Valid() {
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
	rows, err = client.QueryContext(op, applyTeam5xStallSQL, id, service.RequestTypeStream, service.RequestTypeWSV2,
		p.MinSamples, p.Threshold, scan.Revision, c.ResumeAt, p.Consecutive, p.Action, p.Priority, p.Concurrency)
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

// Restore only the values still owned by this rule. Later admin edits,
// manual scheduling switches, 429 cooldowns and other holds take precedence.
// A moved account can also be released, but only with the original marker.
const restoreTeam5xStallPrioritySQL = `
UPDATE accounts SET
 priority=CASE WHEN priority=(extra#>>'{team5x_stall_guard,priority}')::integer
   THEN (extra#>>'{team5x_stall_guard,old_priority}')::integer ELSE priority END,
 concurrency=CASE WHEN concurrency=(extra#>>'{team5x_stall_guard,concurrency}')::integer
   THEN (extra#>>'{team5x_stall_guard,old_concurrency}')::integer ELSE concurrency END,
 extra=jsonb_set(extra,'{team5x_stall_guard,resumed_at}',to_jsonb(clock_timestamp())),
 updated_at=statement_timestamp()
WHERE id=$1 AND deleted_at IS NULL AND extra->'team5x_stall_guard' @> '{"group_id":2,"action":"deprioritize"}'
 AND NOT (extra->'team5x_stall_guard' ? 'resumed_at')`

func (r *accountRepository) RestoreTeam5xStallPriority(ctx context.Context, id int64) (bool, error) {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()
	result, err := client.ExecContext(ctx, restoreTeam5xStallPrioritySQL, id)
	if err != nil {
		return false, err
	}
	if n, err := result.RowsAffected(); err != nil || n == 0 {
		return false, err
	}
	if err = enqueueSchedulerOutbox(ctx, client, service.SchedulerOutboxEventAccountChanged, &id, nil, nil); err != nil {
		return false, err
	}
	if err = tx.Commit(); err != nil {
		return false, err
	}
	r.syncSchedulerAccountSnapshotDetached(ctx, id)
	return true, nil
}
