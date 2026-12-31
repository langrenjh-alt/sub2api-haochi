package repository

import (
	"encoding/json"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Keep timing and recovery state private to the scheduler. The public history
// decoder reads only FingerprintPoint. A retry within a cycle is not a recheck.
func marshalFingerprintCycle(j service.FingerprintJob, p service.FingerprintPoint) ([]byte, error) {
	if !j.Team5x {
		return json.Marshal(p)
	}
	failed := 0
	if j.Recheck && p.Status != fp.Pass {
		failed = min(j.RecheckFailures+1, 3)
	}
	return json.Marshal(struct {
		service.FingerprintPoint
		ElapsedMS int64 `json:"team5x_elapsed_ms"`
		Failures  int   `json:"team5x_failed_rechecks"`
	}{p, max(1, time.Since(j.StartedAt).Milliseconds()), failed})
}

// Lane 0 is the original shared queue. Lane 1 is healthy Team5x traffic and
// lane 2 is automatic holds. A held model must clear before unheld siblings
// can run. Only one lease can be outstanding for an account across all lanes.
//
// next_at remains the configured start-to-start minimum and Retry-After floor.
// Apply extra cooldown only while paused, from the last *completed* cycle:
// a manual release must not inherit an artificial half-hour wait. Existing
// holds without recheck metadata begin conservatively at 15 minutes.
const fpClaimSQL = `WITH pool AS MATERIALIZED (
 SELECT j.group_id,j.account_id,j.model,j.next_at,j.lease_until,j.held,
        a.fingerprint_manual_epoch,(g.fingerprint_monitor->>'interval_minutes')::int minutes,
        CASE WHEN g.id=2 AND g.platform='openai' AND lower(trim(g.name))='team5x'
             THEN CASE WHEN a.schedulable AND NOT j.held THEN 1 ELSE 2 END ELSE 0 END lane,
        CASE WHEN g.id=2 THEN j.history->-1 END AS last_point
 FROM fingerprint_jobs j JOIN groups g ON g.id=j.group_id JOIN accounts a ON a.id=j.account_id
 WHERE (g.fingerprint_monitor->'models') ? j.model AND ` + fpEnabled + ` AND ` + fpEligible + `
), paused AS (
 -- Use the latest cycle across models so siblings cannot poll a paused
 -- account back-to-back. A 429-only pause still gets the lower-priority lane.
 SELECT DISTINCT ON (account_id) account_id, last_point AS latest
 FROM pool WHERE lane=2
 ORDER BY account_id,(last_point->>'at')::timestamptz DESC NULLS LAST,model
), cycles AS (
 SELECT p.*,latest,
        CASE WHEN latest->>'team5x_failed_rechecks' IN ('1','2','3')
             THEN (latest->>'team5x_failed_rechecks')::int ELSE 0 END failures,
        CASE WHEN lane=2 AND latest->>'team5x_failed_rechecks'='3' THEN 30
             WHEN lane=2 THEN 15 ELSE minutes END period_min
 FROM pool p LEFT JOIN paused ON p.lane=2 AND paused.account_id=p.account_id
 WHERE lane<>2 OR held OR NOT EXISTS (
   SELECT 1 FROM pool h WHERE h.group_id=p.group_id AND h.account_id=p.account_id AND h.held)
), timed AS MATERIALIZED (
 SELECT c.*,
        CASE WHEN lane=2 THEN greatest(next_at,(latest->>'at')::timestamptz + make_interval(mins=>period_min))
             ELSE next_at END due_at
 FROM cycles c
), capacity AS (
 -- Size each Team5x lane by its eligible jobs and observed time per cycle,
 -- including retries. Allow 25% headroom and expand for overdue work.
 SELECT lane, (CASE WHEN lane=0 THEN $3::int ELSE
   least(CASE WHEN lane=1 THEN $4::int ELSE $5::int END,
     greatest(CASE WHEN lane=1 THEN 8 ELSE 4 END,
              ceil(round(coalesce(avg((last_point->>'team5x_elapsed_ms')::numeric),45000)
                   * 1.25 * sum(1.0/(60000*greatest(period_min,1))),6)),
              count(*) FILTER(WHERE due_at<=now()-interval '15 seconds' AND coalesce(lease_until<=now(),true))))
   END) - count(*) FILTER(WHERE lease_until>now()) AS slots
 FROM timed GROUP BY lane
), candidates AS (
 SELECT DISTINCT ON (account_id) t.*,cap.slots
 FROM timed t JOIN capacity cap USING(lane)
 WHERE cap.slots>0 AND due_at<=now()
   AND NOT EXISTS (SELECT 1 FROM fingerprint_jobs running WHERE running.account_id=t.account_id AND running.lease_until>now())
 ORDER BY account_id,due_at,group_id,model
), priorities AS (
 -- Start with new arrivals, then interleave them with the oldest normal
 -- cycles. A large import cannot starve ordinary due jobs.
 SELECT c.*,row_number() OVER(PARTITION BY lane,(lane=1 AND last_point IS NULL)
   ORDER BY due_at,account_id) AS turn
 FROM candidates c
), ranked AS (
 SELECT p.*,row_number() OVER(PARTITION BY lane ORDER BY turn,
   (lane=1 AND last_point IS NULL) DESC) AS pos
 FROM priorities p
), due AS (
 SELECT * FROM ranked WHERE pos<=slots ORDER BY lane=2,pos,lane DESC LIMIT $1
)
UPDATE fingerprint_jobs j SET lease=$2,lease_until=now()+interval '10 minutes',
 next_at=now()+make_interval(mins=>d.minutes),manual_epoch=d.fingerprint_manual_epoch,lease_generation=1
FROM due d WHERE (j.group_id,j.account_id,j.model)=(d.group_id,d.account_id,d.model)
RETURNING j.group_id,j.account_id,j.model,j.lease,d.lane<>0,d.lane=2,d.failures`
