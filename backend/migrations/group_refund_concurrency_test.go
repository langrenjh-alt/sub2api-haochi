package migrations

import (
	"os"
	"strings"
	"testing"
)

func TestGroupRefundConcurrencyMigration(t *testing.T) {
	data, err := os.ReadFile("250_group_refund_concurrency.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, fragment := range []string{
		"refund_concurrency_enabled BOOLEAN NOT NULL DEFAULT FALSE",
		"refund_concurrency_new_request_percent INTEGER NOT NULL DEFAULT 90",
		"CHECK (refund_concurrency_new_request_percent BETWEEN 1 AND 100)",
		"OLD.refund_concurrency_enabled IS NOT DISTINCT FROM NEW.refund_concurrency_enabled",
		"OLD.refund_concurrency_new_request_percent IS NOT DISTINCT FROM NEW.refund_concurrency_new_request_percent",
		"INSERT INTO auth_cache_invalidation_outbox",
	} {
		if !strings.Contains(string(data), fragment) {
			t.Errorf("missing %q", fragment)
		}
	}
}
