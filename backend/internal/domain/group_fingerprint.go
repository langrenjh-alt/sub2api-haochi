package domain

import (
	"fmt"
	"regexp"
	"strings"
)

// FingerprintMonitor is admin-only. Omitted group updates preserve the whole policy.
type FingerprintMonitor struct {
	Enabled         bool     `json:"enabled"`
	IntervalMinutes int      `json:"interval_minutes"`
	Models          []string `json:"models"`
	PauseOnFailure  bool     `json:"pause_on_failure"`
}

func DefaultFingerprintMonitor() FingerprintMonitor {
	return FingerprintMonitor{
		IntervalMinutes: 10,
		Models:          []string{"gpt-6-astra", "gpt-6.1-sol", "gpt-6.2-sol", "gpt-6.2-astra", "gpt-6.3-astra"},
	}
}

var fingerprintModelID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`)

func (m FingerprintMonitor) Validate() (FingerprintMonitor, error) {
	if m.IntervalMinutes < 1 || m.IntervalMinutes > 1440 {
		return m, fmt.Errorf("interval_minutes must be between 1 and 1440")
	}
	if len(m.Models) < 1 || len(m.Models) > 8 {
		return m, fmt.Errorf("models must contain 1 to 8 distinct model IDs")
	}
	seen := make(map[string]bool)
	ids := make([]string, 0, len(m.Models))
	for _, id := range m.Models {
		id = strings.TrimSpace(id)
		if !fingerprintModelID.MatchString(id) || seen[id] {
			return m, fmt.Errorf("invalid or duplicate model ID: %q", id)
		}
		seen[id] = true
		ids = append(ids, id)
	}
	m.Models = ids
	return m, nil
}
