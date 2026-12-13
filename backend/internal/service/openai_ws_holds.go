package service

import "context"

const FastDegradeCheckExtraKey = "fast_degrade_check"

func (s *OpenAIGatewayService) GroupDegradeAccountStopped(ctx context.Context, a *Account) bool {
	if s == nil || a == nil || s.schedulerSnapshot == nil {
		return false
	}
	latest, err := s.schedulerSnapshot.GetAccount(ctx, a.ID)
	if err != nil || latest == nil || latest.Schedulable {
		return false
	}
	if latest.FingerprintHoldCount > 0 {
		return true
	}
	raw, ok := latest.Extra[FastDegradeCheckExtraKey]
	if !ok || raw == nil {
		return false
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return false
	}
	autoPaused, _ := m["auto_paused"].(bool)
	// A later normal fingerprint clears the badge, but must not allow new
	// turns on an existing socket before the administrator resumes scheduling.
	return autoPaused
}
