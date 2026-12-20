package repository

import (
	"context"
	"database/sql"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

// Never share connections, in-flight counters or connection-limit cache entries with
// the interactive gateway. The same proxy and native OpenAI/TLS policies still apply.
func NewFingerprintTransport(cfg *config.Config) service.FingerprintTransport {
	return service.FingerprintTransport{HTTPUpstream: NewHTTPUpstream(cfg)}
}

func ProvideFingerprintTransport(cfg *config.Config, accounts service.AccountRepository) service.FingerprintTransport {
	return service.FingerprintTransport{HTTPUpstream: ProvideHTTPUpstream(cfg, accounts)}
}

type fingerprintStore struct{ db *sql.DB }

func NewFingerprintStore(db *sql.DB) service.FingerprintStore { return &fingerprintStore{db} }

// Only accounts carrying their own standard OpenAI OAuth token. PAT, signing
// identities, shadows, API keys and disabled accounts are not probe targets.
// History belongs to an identity, not its transient scheduling/health status.
// Keep error/disabled accounts' history and holds; only active ones may probe.
const fpIdentityEligible = `a.deleted_at IS NULL AND a.platform='openai' AND a.type='oauth'
 AND a.parent_account_id IS NULL
 AND lower(trim(coalesce(a.credentials->>'auth_mode',''))) NOT IN ('agentidentity','personalaccesstoken','personal_access_token')
 AND lower(trim(coalesce(a.credentials->>'openai_auth_mode',''))) NOT IN ('personalaccesstoken','personal_access_token')`
const fpEligible = fpIdentityEligible + ` AND a.status='active' AND a.manual_schedulable = TRUE
 AND (a.schedulable OR a.fingerprint_hold_count>0 OR a.rate_limit_monitor_permanent OR a.rate_limit_monitor_until>now())
 AND NOT (a.auto_pause_on_expired AND coalesce(a.expires_at<=now(),false))`
const fpEnabled = `g.deleted_at IS NULL AND g.status='active' AND g.fingerprint_monitor @> '{"enabled":true}'`

func (s *fingerprintStore) Reconcile(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM fingerprint_jobs j USING accounts a WHERE a.id=j.account_id AND NOT (`+fpIdentityEligible+`)`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO fingerprint_jobs(group_id,account_id,model)
	SELECT g.id,a.id,m.model FROM groups g JOIN account_groups ag ON ag.group_id=g.id JOIN accounts a ON a.id=ag.account_id
	CROSS JOIN LATERAL jsonb_array_elements_text(g.fingerprint_monitor->'models') m(model)
	WHERE `+fpEnabled+` AND `+fpEligible+` ON CONFLICT DO NOTHING`)
	return err
}

func (s *fingerprintStore) Claim(ctx context.Context, n int) ([]service.FingerprintJob, error) {
	// Serialize the short claim transaction across replicas, never the network work.
	// At most one lease per account, including accounts shared by several groups.
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	var locked bool
	// The previous runner takes the first key exclusively. Shared access keeps
	// old/new claims mutually exclusive; the second key serializes new runners.
	// A rollout can hold the first key shared to retire only old probes while
	// their gateway process drains long streams, without pausing the new lane.
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock_shared(782617742501::bigint) AND pg_try_advisory_xact_lock(782617742502::bigint)").Scan(&locked); err != nil || !locked {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `WITH candidates AS (
	  SELECT DISTINCT ON (j.account_id) j.group_id,j.account_id,j.model,j.next_at,a.fingerprint_manual_epoch,(g.fingerprint_monitor->>'interval_minutes')::int minutes
	  FROM fingerprint_jobs j JOIN groups g ON g.id=j.group_id JOIN accounts a ON a.id=j.account_id
	  WHERE j.next_at<=now() AND (g.fingerprint_monitor->'models') ? j.model AND `+fpEnabled+` AND `+fpEligible+`
	    AND NOT EXISTS (SELECT 1 FROM fingerprint_jobs running WHERE running.account_id=j.account_id AND running.lease_until>now())
	  ORDER BY j.account_id,j.next_at,j.group_id,j.model
	), due AS (SELECT * FROM candidates ORDER BY next_at,account_id LIMIT $1)
	UPDATE fingerprint_jobs j SET lease=$2,lease_until=now()+interval '10 minutes',next_at=now()+make_interval(mins=>d.minutes),manual_epoch=d.fingerprint_manual_epoch,lease_generation=1
	FROM due d WHERE (j.group_id,j.account_id,j.model)=(d.group_id,d.account_id,d.model)
	RETURNING j.group_id,j.account_id,j.model,j.lease`, n, uuid.NewString())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []service.FingerprintJob
	for rows.Next() {
		var j service.FingerprintJob
		if err := rows.Scan(&j.GroupID, &j.AccountID, &j.Model, &j.Lease); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	if err = rows.Close(); err != nil {
		return nil, err
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return jobs, nil
}

func (s *fingerprintStore) Owns(ctx context.Context, j service.FingerprintJob) (bool, error) {
	var owned bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM fingerprint_jobs j JOIN groups g ON g.id=j.group_id
 JOIN accounts a ON a.id=j.account_id WHERE j.group_id=$1 AND j.account_id=$2 AND j.model=$3 AND j.lease=$4::uuid AND j.lease_until>now()
 AND j.manual_epoch=a.fingerprint_manual_epoch AND (g.fingerprint_monitor->'models') ? j.model AND `+fpEnabled+` AND `+fpEligible+`)`, j.GroupID, j.AccountID, j.Model, j.Lease).Scan(&owned)
	return owned, err
}

func (s *fingerprintStore) Finish(ctx context.Context, j service.FingerprintJob, p service.FingerprintPoint) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	// Finish writes one result per cycle, including all retries. Both SET
	// expressions read the previous row, so the last point is the preceding
	// completed cycle for this group, account and model.
	_, err = s.db.ExecContext(ctx, `UPDATE fingerprint_jobs j SET lease=NULL,lease_until=NULL,next_at=GREATEST(j.next_at,COALESCE($7::timestamptz,j.next_at)),
	  history=(CASE WHEN jsonb_array_length(history)>=24 THEN history-0 ELSE history END) || jsonb_build_array($5::jsonb),
	  held=CASE
	    WHEN (g.fingerprint_monitor->>'pause_on_failure')::boolean IS NOT TRUE OR $6='pass' THEN false
	    WHEN $6='fail' THEN true
	    WHEN $6='unknown' AND j.history->-1->>'status'='unknown' THEN true
	    ELSE j.held
	  END
	  FROM groups g,accounts a WHERE g.id=j.group_id AND a.id=j.account_id AND `+fpEnabled+` AND `+fpEligible+`
	  AND j.manual_epoch=a.fingerprint_manual_epoch AND (g.fingerprint_monitor->'models') ? j.model AND j.group_id=$1 AND j.account_id=$2 AND j.model=$3 AND j.lease=$4::uuid`, j.GroupID, j.AccountID, j.Model, j.Lease, string(raw), p.Status, p.RetryNotBefore)
	return err
}

// Abandon never appends history or changes a hold; it only retires this lease.
func (s *fingerprintStore) Abandon(ctx context.Context, j service.FingerprintJob) error {
	_, err := s.db.ExecContext(ctx, `UPDATE fingerprint_jobs SET lease=NULL,lease_until=NULL WHERE group_id=$1 AND account_id=$2 AND model=$3 AND lease=$4::uuid`, j.GroupID, j.AccountID, j.Model, j.Lease)
	return err
}

func (s *fingerprintStore) History(ctx context.Context, ids []int64) (map[int64][]service.FingerprintTrack, error) {
	out := make(map[int64][]service.FingerprintTrack)
	if len(ids) == 0 {
		return out, nil
	}
	// Return enabled tracks even before the first worker tick, in one indexed page query.
	rows, err := s.db.QueryContext(ctx, `SELECT a.id,g.id,g.name,m.model,coalesce(j.held,false),coalesce(j.history,'[]'::jsonb)
	FROM account_groups ag JOIN groups g ON g.id=ag.group_id JOIN accounts a ON a.id=ag.account_id
	CROSS JOIN LATERAL jsonb_array_elements_text(g.fingerprint_monitor->'models') WITH ORDINALITY m(model,ord)
	LEFT JOIN fingerprint_jobs j ON (j.group_id,j.account_id,j.model)=(g.id,a.id,m.model)
	WHERE a.id=ANY($1) AND `+fpEnabled+` AND `+fpIdentityEligible+` ORDER BY a.id,g.id,m.ord`, pq.Array(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var t service.FingerprintTrack
		var raw []byte
		if err := rows.Scan(&id, &t.GroupID, &t.GroupName, &t.Model, &t.Held, &raw); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(raw, &t.History); err != nil {
			return nil, err
		}
		out[id] = append(out[id], t)
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	if service.CandyCompareEnabled() {
		s.appendCandyHistory(ctx, out)
	}
	return out, nil
}
