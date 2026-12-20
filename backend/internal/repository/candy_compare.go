package repository

import (
	"context"
	"database/sql"
	"errors"
	"regexp"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/lib/pq"
)

// Only the observation table is writable in this lane. Never call the
// fingerprint Claim/Finish methods: they own the live leases and holds.
const claimCandySQL = `
WITH eligible AS (
 SELECT j.group_id,j.account_id,j.model,(j.history->-1->>'at')::timestamptz AS fp_at,
        j.history->-1->>'status' AS fp_status,j.history->-1->>'reason' AS fp_reason
 FROM fingerprint_jobs j JOIN accounts a ON a.id=j.account_id JOIN groups g ON g.id=j.group_id
 WHERE g.id=2 AND g.name='team5x' AND g.platform='openai' AND j.model='gpt-6.3-astra'
   AND (g.fingerprint_monitor->'models') ? j.model AND ` + fpEnabled + ` AND ` + fpEligible + `
   AND j.manual_epoch=a.fingerprint_manual_epoch AND j.lease IS NULL
   AND NOT a.rate_limit_monitor_permanent
   AND (a.rate_limit_monitor_until IS NULL OR a.rate_limit_monitor_until<=now())
   AND (a.rate_limit_reset_at IS NULL OR a.rate_limit_reset_at<=now())
   AND (a.expires_at IS NULL OR a.expires_at>now())
   AND (a.overload_until IS NULL OR a.overload_until<=now())
   AND (a.temp_unschedulable_until IS NULL OR a.temp_unschedulable_until<=now())
   AND NOT EXISTS (
     SELECT 1 FROM (VALUES (a.extra->>'codex_5h_used_percent'),(a.extra->>'codex_7d_used_percent')) q(pct)
     WHERE CASE WHEN pct IS NULL THEN false WHEN pct ~ '^[0-9]+([.][0-9]+)?$' THEN pct::numeric>=100 ELSE true END)
   AND NOT EXISTS (SELECT 1 FROM fingerprint_jobs r WHERE r.account_id=j.account_id AND r.lease_until>now())
)
INSERT INTO team5x_candy_observations (group_id,account_id,model,fp_at,fp_status,fp_reason)
SELECT e.group_id,e.account_id,e.model,e.fp_at,e.fp_status,
       CASE WHEN e.fp_reason ~ '^[a-z0-9_]{1,64}$' THEN e.fp_reason ELSE 'unclassified' END
FROM eligible e
WHERE e.fp_at BETWEEN now()-interval '120 seconds' AND now()
 AND e.fp_status IN ('pass','fail','unknown') AND e.fp_reason IS DISTINCT FROM 'http_429'
 AND (SELECT count(*) FROM team5x_candy_observations WHERE status='running') < 2
 AND NOT EXISTS (SELECT 1 FROM team5x_candy_observations o
   WHERE o.group_id=e.group_id AND o.account_id=e.account_id AND o.model=e.model AND o.fp_at=e.fp_at)
 AND NOT EXISTS (SELECT 1 FROM team5x_candy_observations o WHERE o.account_id=e.account_id AND o.status='running')
 AND NOT EXISTS (SELECT 1 FROM team5x_candy_observations o WHERE o.account_id=e.account_id AND o.retry_until>now())
ORDER BY e.fp_at,e.account_id LIMIT 1
ON CONFLICT DO NOTHING RETURNING account_id,fp_at`

func (s *fingerprintStore) ClaimCandy(ctx context.Context) (*service.CandyPair, error) {
	if !service.CandyCompareEnabled() {
		return nil, nil
	}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	// Separate from the main runner's two advisory locks. Claims only, never
	// network I/O, are serialized across overlapping admin/server processes.
	var acquired bool
	if err = tx.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(782617742503::bigint)").Scan(&acquired); err != nil || !acquired {
		return nil, err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM team5x_candy_observations WHERE started_at<now()-interval '7 days'`); err != nil {
		return nil, err
	}
	// A request has a 90-second deadline. An orphan must not consume capacity
	// forever, nor permit a second request for that same fingerprint.
	if _, err = tx.ExecContext(ctx, `UPDATE team5x_candy_observations
 SET status='unknown',reason='worker_timeout',finished_at=now()
 WHERE status='running' AND started_at<=now()-interval '120 seconds'`); err != nil {
		return nil, err
	}
	var pair service.CandyPair
	err = tx.QueryRowContext(ctx, claimCandySQL).Scan(&pair.AccountID, &pair.FingerprintAt)
	if errors.Is(err, sql.ErrNoRows) {
		// Retention and orphan cleanup also apply while the pool is idle.
		return nil, tx.Commit()
	}
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &pair, nil
}

var candyCode = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

func (s *fingerprintStore) FinishCandy(ctx context.Context, p service.CandyPair, v fp.Verdict, elapsed time.Duration, retryAfter time.Duration) error {
	// No upstream text, confidence, model predictions or raw error messages.
	if !candyCode.MatchString(v.Reason) || (v.Status != fp.Pass && v.Status != fp.Fail && v.Status != fp.Unknown) {
		v.Status, v.Reason = fp.Unknown, "unclassified"
	}
	if v.Reason == "http_429" && retryAfter <= 0 {
		retryAfter = 3 * time.Minute
	}
	retryAfter = min(retryAfter, 7*24*time.Hour)
	_, err := s.db.ExecContext(ctx, `UPDATE team5x_candy_observations
 SET status=$3,reason=$4,latency_ms=$5,finished_at=now(),
     retry_until=CASE WHEN $6::bigint>0 THEN now()+$6::bigint * interval '1 millisecond' END
 WHERE group_id=2 AND account_id=$1 AND model='gpt-6.3-astra' AND fp_at=$2 AND status='running'`,
		p.AccountID, p.FingerprintAt, v.Status, v.Reason, max(0, elapsed.Milliseconds()), retryAfter.Milliseconds())
	return err
}

// The caller already filtered the original tracks for account membership,
// identity, enabled groups and selected models. Only use that same population.
func (s *fingerprintStore) appendCandyHistory(ctx context.Context, out map[int64][]service.FingerprintTrack) {
	targets := make([]int64, 0, len(out))
	for id, tracks := range out {
		for _, tr := range tracks {
			if tr.GroupID == 2 && tr.GroupName == "team5x" && tr.Model == "gpt-6.3-astra" {
				targets = append(targets, id)
				break
			}
		}
	}
	if len(targets) == 0 {
		return
	}
	// Optional reporting must not break or delay the original track if the
	// comparison table is absent or temporarily unavailable.
	ctx, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	defer cancel()
	rows, err := s.db.QueryContext(ctx, `SELECT a.id,p.fp_at,p.status,p.reason
 FROM unnest($1::bigint[]) a(id) CROSS JOIN LATERAL (
   SELECT fp_at,status,reason FROM team5x_candy_observations o
   WHERE group_id=2 AND account_id=a.id AND model='gpt-6.3-astra'
     AND finished_at IS NOT NULL AND started_at>=now()-interval '7 days'
   ORDER BY fp_at DESC LIMIT 24
 ) p ORDER BY a.id,p.fp_at`, pq.Array(targets))
	if err != nil {
		return
	}
	defer rows.Close()
	points := make(map[int64][]service.FingerprintPoint, len(targets))
	for rows.Next() {
		var id int64
		p := service.FingerprintPoint{Mode: "candy", Attempts: 1}
		if err := rows.Scan(&id, &p.At, &p.Status, &p.Reason); err != nil {
			return
		}
		points[id] = append(points[id], p)
	}
	if rows.Err() != nil {
		return
	}
	for _, id := range targets {
		history := points[id]
		if history == nil {
			history = []service.FingerprintPoint{}
		}
		out[id] = append(out[id], service.FingerprintTrack{
			Mode: "candy", GroupID: 2, GroupName: "team5x", Model: "gpt-6.3-astra", History: history,
		})
	}
}
