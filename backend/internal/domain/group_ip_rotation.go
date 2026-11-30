package domain

import "fmt"

// GroupIPRotation controls periodic reassignment from the active IP-management proxy pool.
// Omitted group updates preserve the whole policy.
type GroupIPRotation struct {
	Enabled         bool   `json:"enabled"`
	IntervalMinutes int    `json:"interval_minutes"`
	Strategy        string `json:"strategy"`
}

func DefaultGroupIPRotation() GroupIPRotation {
	return GroupIPRotation{IntervalMinutes: 30, Strategy: "random"}
}

func (m GroupIPRotation) Validate() (GroupIPRotation, error) {
	if m.IntervalMinutes < 1 || m.IntervalMinutes > 10080 {
		return m, fmt.Errorf("interval_minutes must be between 1 and 10080")
	}
	if m.Strategy != "random" && m.Strategy != "least_used" {
		return m, fmt.Errorf("strategy must be random or least_used")
	}
	return m, nil
}
