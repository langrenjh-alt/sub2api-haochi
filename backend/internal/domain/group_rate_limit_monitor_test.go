package domain

import "testing"

func TestRateLimitMonitorValidation(t *testing.T) {
	p := DefaultRateLimitMonitor()
	if p.Enabled {
		t.Fatal("must default off")
	}
	for _, n := range []int{-1, 0, 10, 525600} {
		p.PauseMinutes = n
		if _, e := p.Validate(); e != nil {
			t.Fatal(e)
		}
	}
	for _, p := range []RateLimitMonitor{{WindowMinutes: 0, Threshold: 1}, {WindowMinutes: 1, Threshold: 0}, {WindowMinutes: 10081, Threshold: 1}, {WindowMinutes: 1, Threshold: 10001}, {WindowMinutes: 1, Threshold: 1, PauseMinutes: -2}} {
		if _, e := p.Validate(); e == nil {
			t.Fatalf("accepted invalid %+v", p)
		}
	}
}
