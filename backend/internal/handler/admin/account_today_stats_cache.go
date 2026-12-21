package admin

import (
	"strconv"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/pkg/timezone"
)

var accountTodayStatsBatchCache = newSnapshotCache(30 * time.Second)

func buildAccountTodayStatsBatchCacheKey(accountIDs []int64) string {
	if len(accountIDs) == 0 {
		return "accounts_today_stats_empty"
	}
	var b strings.Builder
	b.Grow(32 + len(accountIDs)*6)
	_, _ = b.WriteString("accounts_today_stats:")
	// Do not show yesterday's totals for the rest of a cached 30-second window.
	_, _ = b.WriteString(timezone.Today().Format(time.DateOnly))
	_ = b.WriteByte(':')
	for i, id := range accountIDs {
		if i > 0 {
			_ = b.WriteByte(',')
		}
		_, _ = b.WriteString(strconv.FormatInt(id, 10))
	}
	return b.String()
}
