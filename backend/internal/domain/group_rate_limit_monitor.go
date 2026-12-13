package domain

import "fmt"

// RateLimitMonitor is an independent group policy; omitted updates preserve it.
type RateLimitMonitor struct {
	Enabled       bool `json:"enabled"`
	WindowMinutes int  `json:"window_minutes"`
	Threshold     int  `json:"threshold"`
	PauseMinutes  int  `json:"pause_minutes"`
}

func DefaultRateLimitMonitor() RateLimitMonitor {
	return RateLimitMonitor{WindowMinutes: 10, Threshold: 3, PauseMinutes: 10}
}
func (m RateLimitMonitor) Validate() (RateLimitMonitor, error) {
	if m.WindowMinutes < 1 || m.WindowMinutes > 10080 {
		return m, fmt.Errorf("window_minutes must be between 1 and 10080")
	}
	if m.Threshold < 1 || m.Threshold > 10000 {
		return m, fmt.Errorf("threshold must be between 1 and 10000")
	}
	if m.PauseMinutes < -1 || m.PauseMinutes > 525600 {
		return m, fmt.Errorf("pause_minutes must be between -1 and 525600")
	}
	return m, nil
}
