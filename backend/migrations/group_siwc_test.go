package migrations

import (
	"os"
	"strings"
	"testing"
)

func TestGroupSIWCMigration(t *testing.T) {
	raw, err := os.ReadFile("267_group_siwc.sql")
	if err != nil {
		t.Fatalf("read migration: %v", err)
	}
	sql := strings.TrimSpace(string(raw))
	for _, want := range []string{
		"ALTER TABLE groups",
		"ADD COLUMN IF NOT EXISTS siwc_enabled BOOLEAN NOT NULL DEFAULT false",
	} {
		if !strings.Contains(sql, want) {
			t.Fatalf("migration missing %q:\n%s", want, sql)
		}
	}
}
