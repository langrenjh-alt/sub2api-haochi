package migrations

import (
	"os"
	"strings"
	"testing"
)

func TestGroupIPRotationMigration(t *testing.T) {
	raw, err := os.ReadFile("264_group_ip_rotation.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		`"enabled":false`, `"interval_minutes":30`, `"strategy":"random"`,
		"BETWEEN 1 AND 10080", "('random','least_used')", "account_id bigint PRIMARY KEY",
		"FOREIGN KEY(account_id,group_id)", "ON DELETE CASCADE", "group_ip_rotation_jobs_due",
	} {
		if !strings.Contains(string(raw), fragment) {
			t.Errorf("missing %q", fragment)
		}
	}
}
