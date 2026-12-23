package repository

import (
	"context"

	dbent "github.com/Wei-Shaw/sub2api/ent"
)

// ResumeScheduling releases the local monitor holds on one account. Keep the
// switch, hold counters and scheduler notifications in the same transaction.
// Neither upstream cooldowns nor the monitor policies are changed.
func (r *accountRepository) ResumeScheduling(ctx context.Context, id int64) error {
	tx, err := r.client.Tx(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	client := tx.Client()

	// Match the lock order of policy edits and probe completion: group, job,
	// account. An older probe must not undo a later click.
	for _, lock := range []string{
		`SELECT g.id FROM groups g JOIN account_groups ag ON ag.group_id=g.id
		 WHERE ag.account_id=$1 ORDER BY g.id FOR SHARE OF g`,
		`SELECT group_id FROM fingerprint_jobs WHERE account_id=$1 ORDER BY group_id,model FOR UPDATE`,
	} {
		if _, err := client.ExecContext(ctx, lock, id); err != nil {
			return err
		}
	}

	result, err := client.ExecContext(ctx, `UPDATE accounts
		SET fingerprint_manual_epoch=fingerprint_manual_epoch+1
		WHERE id=$1 AND deleted_at IS NULL AND NOT schedulable AND status='active'
		  AND NOT (auto_pause_on_expired AND coalesce(expires_at<=clock_timestamp(),false))`, id)
	if err != nil {
		return err
	}
	changed, err := result.RowsAffected()
	if err != nil {
		return err
	}
	// Keep existing manual intent, stall handling and the old 429 sampling fence.
	// The transaction-scoped repository defers the cache refresh until commit.
	if err := r.SetSchedulable(dbent.NewTxContext(ctx, tx), id, true); err != nil {
		return err
	}
	if changed > 0 {
		// The existing triggers recompute effective scheduling. Do not fabricate
		// a passing result or reset counters for unaffected groups.
		if _, err := client.ExecContext(ctx, `UPDATE fingerprint_jobs
			SET held=false,lease=NULL,lease_until=NULL
			WHERE account_id=$1 AND (held OR lease IS NOT NULL)`, id); err != nil {
			return err
		}
		if _, err := client.ExecContext(ctx, `DELETE FROM group_rate_limit_states
			WHERE account_id=$1 AND (permanent OR paused_until>clock_timestamp())`, id); err != nil {
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	r.syncSchedulerAccountSnapshot(ctx, id)
	return nil
}
