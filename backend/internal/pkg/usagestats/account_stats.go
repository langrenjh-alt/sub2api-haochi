package usagestats

import "time"

// AccountStats 账号使用统计
//
// cost: 账号口径费用（使用 total_cost * account_rate_multiplier）
// standard_cost: 标准费用（使用 total_cost，不含倍率）
// user_cost: 用户/API Key 口径费用（使用 actual_cost，受分组倍率影响）
type AccountStats struct {
	Requests     int64   `json:"requests"`
	Tokens       int64   `json:"tokens"`
	Cost         float64 `json:"cost"`
	StandardCost float64 `json:"standard_cost"`
	UserCost     float64 `json:"user_cost"`
}

// AccountDayUsage is exclusive to the account list. Keep the additional
// aggregates out of the scheduler's general-purpose window query.
type AccountDayUsage struct {
	AccountStats
	AverageTPS        *float64
	CacheHitPct       *float64
	Successes5m       int64
	SuccessesToday    int64
	StallTotal10m     int64
	StallHits10m      int64
	StallLastAt       *time.Time
	StallMedianTailMs *float64
}

// Upstream includes recovered errors for the existing "today" counter.
// Failed5m and FailedToday count only terminal provider failures.
type AccountDayErrors struct {
	Upstream    int64
	Failed5m    int64
	FailedToday int64
}
