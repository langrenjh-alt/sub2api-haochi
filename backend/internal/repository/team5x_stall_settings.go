package repository

import (
	"context"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// Read both rows in a single snapshot. The worker must not cache a previous
// revision or start an observation from a mixture of old and new settings.
func (r *accountRepository) Team5xStallSettings(ctx context.Context) (service.Team5xStallPolicy, string, error) {
	rows, err := r.sql.QueryContext(ctx, "SELECT key, value FROM settings WHERE key IN ($1, $2)",
		service.Team5xStallGuardSettingKey, service.Team5xStallPolicySettingKey)
	if err != nil {
		return service.Team5xStallPolicy{}, "", err
	}
	defer rows.Close()
	values := make(map[string]string, 2)
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return service.Team5xStallPolicy{}, "", err
		}
		values[key] = value
	}
	if err := rows.Err(); err != nil {
		return service.Team5xStallPolicy{}, "", err
	}
	return service.ParseTeam5xStallSettings(values)
}

// The group lock conflicts with the worker's FOR UPDATE in lockTeam5xGuardSQL,
// including on first save when there is no policy row to lock. Write the two
// keys in a stable order and one statement so an error rolls back both.
const setTeam5xStallSettingsSQL = `
WITH live AS (
 SELECT id FROM groups WHERE id=2 AND platform='openai'
   AND lower(btrim(name))='team5x' AND deleted_at IS NULL
 FOR SHARE
)
INSERT INTO settings (key, value, updated_at)
SELECT cfg.key, cfg.value, statement_timestamp() FROM live
CROSS JOIN (VALUES ($1::text, $2::text), ($3::text, $4::text)) AS cfg(key, value)
ORDER BY cfg.key
ON CONFLICT (key) DO UPDATE SET value=EXCLUDED.value, updated_at=EXCLUDED.updated_at`

func (r *settingRepository) SetTeam5xStallSettings(ctx context.Context, enabled bool, policy string) error {
	switchValue := "disabled"
	if enabled {
		switchValue = service.Team5xStallEnabledV2
	}
	result, err := r.client.ExecContext(ctx, setTeam5xStallSettingsSQL,
		service.Team5xStallGuardSettingKey, switchValue, service.Team5xStallPolicySettingKey, policy)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n != 2 {
		return service.ErrGroupNotFound
	}
	return nil
}
