//go:build unit

package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"entgo.io/ent/dialect"
	entsql "entgo.io/ent/dialect/sql"
	dbent "github.com/Wei-Shaw/sub2api/ent"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/stretchr/testify/require"
)

type stallSettingsGroup struct{}

func (stallSettingsGroup) GetByID(context.Context, int64) (*service.Group, error) {
	return &service.Group{ID: 2, Platform: service.PlatformOpenAI, Name: "Team5x"}, nil
}

func TestTeam5xStallSettingsPostgres(t *testing.T) {
	dsn := os.Getenv("TEAM5X_GUARD_TEST_DSN")
	if dsn == "" {
		t.Skip("isolated PostgreSQL only")
	}
	schema := fmt.Sprintf("stall_settings_%d", time.Now().UnixNano())
	db, err := sql.Open("postgres", dsn+" search_path="+schema)
	require.NoError(t, err)
	defer db.Close()
	ctx := t.Context()
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(ctx, query, args...)
		require.NoError(t, err)
	}
	exec("CREATE SCHEMA " + schema)
	defer exec("DROP SCHEMA " + schema + " CASCADE")
	exec(`
CREATE TABLE groups (id bigint PRIMARY KEY, name text, platform text, deleted_at timestamptz);
CREATE TABLE settings (id bigserial PRIMARY KEY, key varchar(100) UNIQUE, value text NOT NULL, updated_at timestamptz NOT NULL DEFAULT now());
INSERT INTO groups VALUES (2,'Team5x','openai',NULL);
INSERT INTO settings (key,value) VALUES ('team5x_429_guard:2','unchanged');`)
	client := dbent.NewClient(dbent.Driver(entsql.OpenDB(dialect.Postgres, db)))
	settings := NewSettingRepository(client)
	svc := service.NewSettingService(settings, nil)
	svc.SetDefaultSubscriptionGroupReader(stallSettingsGroup{})
	worker := newAccountRepositoryWithSQL(client, db, nil)
	check := func(want service.Team5xStallPolicy, marker string) string {
		t.Helper()
		admin, err := svc.GetTeam5xStallGuard(ctx)
		require.NoError(t, err)
		require.Equal(t, want, admin)
		p, rev, err := worker.Team5xStallSettings(ctx)
		require.NoError(t, err)
		require.Equal(t, want, p)
		values, err := settings.GetAll(ctx)
		require.NoError(t, err)
		require.Equal(t, marker, values[service.Team5xStallGuardSettingKey])
		require.Equal(t, rev, values[service.Team5xStallPolicySettingKey])
		require.Equal(t, "unchanged", values[service.Team5xGuardSettingKey])
		return rev
	}
	p := service.DefaultTeam5xStallPolicy()
	p.Enabled = false
	require.Empty(t, check(p, ""))
	exec("INSERT INTO settings (key,value) VALUES ('team5x_stall_guard:2','enabled')")
	p.Enabled = true
	require.Empty(t, check(p, "enabled"))
	exec("UPDATE settings SET value='enabled-v2' WHERE key='team5x_stall_guard:2'")
	require.Empty(t, check(p, "enabled-v2"))
	p.Threshold, p.Consecutive, p.MinSamples, p.Action = 66, 3, 80, "pause"
	prev := ""
	for _, enabled := range []bool{true, true, false, true} {
		p.Enabled = enabled
		require.NoError(t, svc.UpdateTeam5xStallGuard(ctx, p))
		marker := "disabled"
		if enabled {
			marker = "enabled-v2"
		}
		rev := check(p, marker)
		require.NotEmpty(t, rev)
		require.NotEqual(t, prev, rev)
		prev = rev
	}
	// Fail the second row. The switch and revision must both survive.
	exec(`ALTER TABLE settings ADD CONSTRAINT reject_policy CHECK (key <> 'team5x_stall_policy:2') NOT VALID`)
	off := p
	off.Enabled = false
	require.Error(t, svc.UpdateTeam5xStallGuard(ctx, off))
	require.Equal(t, prev, check(p, "enabled-v2"))
	exec("ALTER TABLE settings DROP CONSTRAINT reject_policy")
	// A rename after service validation must still fence the write.
	exec("UPDATE groups SET name='other' WHERE id=2")
	require.ErrorIs(t, svc.UpdateTeam5xStallGuard(ctx, off), service.ErrGroupNotFound)
	require.Equal(t, prev, check(p, "enabled-v2"))
	exec("UPDATE settings SET value='{}' WHERE key='team5x_stall_policy:2'")
	got, _, err := worker.Team5xStallSettings(ctx)
	require.Error(t, err)
	require.False(t, got.Enabled)
	_, err = svc.GetTeam5xStallGuard(ctx)
	require.Error(t, err)
}
