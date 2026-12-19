package handler

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/adminaccess"
	"github.com/gin-gonic/gin"
)

func trafficFixture(t *testing.T, dir string, start int64, rows []networkTrafficSample) {
	t.Helper()
	b, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, time.Unix(start, 0).UTC().Format("2006-01-02")+".json"), b, 0600); err != nil {
		t.Fatal(err)
	}
}
func trafficRequest(dir, role, query string, principal *adminaccess.Principal, now int64) *httptest.ResponseRecorder {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest("GET", "/api/v1/admin/network-traffic?"+query, nil)
	if role != "" {
		c.Set("user_role", role)
	}
	if principal != nil {
		c.Request = c.Request.WithContext(adminaccess.WithPrincipal(c.Request.Context(), principal))
	}
	serveNetworkTraffic(c, dir, now)
	return w
}
func TestNetworkTrafficAdminBoundary(t *testing.T) {
	now := int64(1800000000)
	query := fmt.Sprintf("start=%d&end=%d", now-300, now)
	for _, tc := range []struct {
		name, role string
		p          *adminaccess.Principal
		status     int
	}{
		{"unauthenticated", "", nil, 403}, {"ordinary_user", "user", nil, 403}, {"admin", "admin", nil, 200},
		{"restricted_admin", "admin", &adminaccess.Principal{}, 403}, {"full_access_key", "admin", &adminaccess.Principal{Policy: adminaccess.Policy{FullAccess: true}}, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := trafficRequest(t.TempDir(), tc.role, query, tc.p, now)
			if w.Code != tc.status {
				t.Fatalf("status=%d body=%s", w.Code, w.Body.String())
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("cache policy")
			}
		})
	}
}
func TestNetworkTrafficInvalidQueries(t *testing.T) {
	now := int64(1800000000)
	for _, query := range []string{"start=../../etc/passwd&end=1", "start=-1&end=10", "start=10&end=9", "start=1&end=1800000000", "start=1799999700&end=1800000000&granularity=month", "start=1799999700&end=1800000000&direction=secret", "start=1799999700&end=999999999999999999999"} {
		if w := trafficRequest(t.TempDir(), "admin", query, nil, now); w.Code != 400 {
			t.Fatalf("query=%s status=%d", query, w.Code)
		}
	}
}
func TestNetworkTrafficMissingPartialCurrentAndZero(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC).Unix()
	now := start + 720
	trafficFixture(t, dir, start, []networkTrafficSample{{Start: start, RX: 0, TX: 0, Covered: 300}, {Start: start + 600, RX: 1200, TX: 800, Covered: 60}})
	got := readNetworkTraffic(dir, start, start+900, now, 300, "5m", "both")
	if len(got.Buckets) != 3 {
		t.Fatal(len(got.Buckets))
	}
	a, b, c := got.Buckets[0], got.Buckets[1], got.Buckets[2]
	if a.State != "complete" || a.RX == nil || *a.RX != 0 {
		t.Fatalf("observed zero lost: %+v", a)
	}
	if b.State != "missing" || b.RX != nil || b.TX != nil {
		t.Fatalf("missing became zero: %+v", b)
	}
	if c.State != "partial" || !c.Current || c.Expected != 120 || c.Covered != 60 {
		t.Fatalf("current bucket: %+v", c)
	}
	if got.Summary.Covered != 360 || got.Summary.Expected != 720 || *got.Summary.RX != 1200 || got.Summary.State != "partial" {
		t.Fatalf("summary: %+v", got.Summary)
	}
}
func TestNetworkTrafficUTCDayAndAggregation(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 14, 23, 55, 0, 0, time.UTC).Unix()
	trafficFixture(t, dir, start, []networkTrafficSample{{Start: start, RX: 100, TX: 200, Covered: 300}})
	trafficFixture(t, dir, start+300, []networkTrafficSample{{Start: start + 300, RX: 300, TX: 400, Covered: 300}})
	got := readNetworkTraffic(dir, start, start+600, start+700, 86400, "day", "rx")
	if len(got.Buckets) != 2 || *got.Summary.RX != 400 || *got.Summary.TX != 600 || got.Summary.Covered != 600 || got.Timezone != "UTC" {
		t.Fatalf("bad day split %+v", got)
	}
}
func TestNetworkTrafficInvalidFileDoesNotInventData(t *testing.T) {
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC).Unix()
	for _, body := range []string{`not json`, `[{"start":1,"rx_bytes":1,"tx_bytes":2,"covered_seconds":300}]`, fmt.Sprintf(`[{"start":%d,"rx_bytes":-1,"tx_bytes":2,"covered_seconds":300}]`, start), fmt.Sprintf(`[{"start":%d,"rx_bytes":1,"tx_bytes":2,"covered_seconds":301}]`, start), fmt.Sprintf(`[{"start":%d,"rx_bytes":1,"tx_bytes":2,"covered_seconds":300,"secret":1}]`, start), `[] {}`} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "2026-12-15.json"), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
		got := readNetworkTraffic(dir, start, start+300, start+600, 300, "5m", "both")
		if got.Summary.RX != nil || got.Summary.State != "missing" || len(got.UnavailableDays) != 1 {
			t.Fatalf("invalid data leaked: %+v", got)
		}
	}
}
func TestNetworkTrafficDuplicateAndSymlinkRejected(t *testing.T) {
	dir := t.TempDir()
	start := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC).Unix()
	row := networkTrafficSample{Start: start, RX: 1, TX: 2, Covered: 300}
	trafficFixture(t, dir, start, []networkTrafficSample{row, row})
	if _, err := loadNetworkTrafficDay(dir, "2026-12-15"); err == nil {
		t.Fatal("duplicate accepted")
	}
	target := filepath.Join(dir, "2026-12-15.json")
	if err := os.Symlink(target, filepath.Join(dir, "2026-12-16.json")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := loadNetworkTrafficDay(dir, "2026-12-16"); err == nil || err.Error() != "invalid telemetry file" {
		t.Fatalf("expected rejection before reading symlink: %v", err)
	}
}
