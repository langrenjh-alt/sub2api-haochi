package service

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
)

const fingerprintMaxAttempts = 3
const fingerprintJobTimeout = 9 * time.Minute
const fingerprintAttemptTimeout = 3 * time.Minute
const fingerprintMaxRetryAfter = 7 * 24 * time.Hour

func fingerprintRetryAfter(header string, now time.Time) time.Duration {
	v := strings.TrimSpace(header)
	if sec, err := strconv.ParseUint(v, 10, 64); err == nil {
		if sec > uint64(fingerprintMaxRetryAfter/time.Second) {
			return fingerprintMaxRetryAfter
		}
		return time.Duration(sec) * time.Second
	}
	if date, err := http.ParseTime(v); err == nil {
		if d := date.Sub(now); d > 0 {
			if d > fingerprintMaxRetryAfter {
				return fingerprintMaxRetryAfter
			}
			return d
		}
	}
	return 0
}
func retryFingerprintReason(reason string) bool {
	switch reason {
	case "transport_error", "invalid_stream", "timeout", "partial", "unscorable", "not_model", "low_confidence":
		return true
	}
	if code, err := strconv.Atoi(strings.TrimPrefix(reason, "http_")); strings.HasPrefix(reason, "http_") && err == nil {
		return code == 408 || code == 409 || code == 425 || code == 429 || (code >= 500 && code <= 599)
	}
	return false
}
func waitFingerprintBackoff(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-timer.C:
		return true
	case <-ctx.Done():
		return false
	}
}

// One history point per scheduled cycle. Only repeated strong evidence for
// the same unexpected fingerprint can create a hold. An ambiguous or transient
// outcome never changes an existing hold. No business slot is acquired here.
func runFingerprintAttempts(ctx context.Context, owns func(context.Context) (bool, error), probe func(context.Context) (fp.Verdict, time.Duration), wait func(context.Context, time.Duration) bool) (fp.Verdict, int) {
	var last fp.Verdict
	votes := map[string]int{}
	for n := 1; n <= fingerprintMaxAttempts; n++ {
		if ctx.Err() != nil {
			return last, n - 1
		}
		owned, err := owns(ctx)
		if err != nil || !owned {
			return fp.Verdict{}, 0
		} // canceled/reconfigured job: no stale history
		c, cancel := context.WithTimeout(ctx, fingerprintAttemptTimeout)
		v, retryAfter := probe(c)
		if c.Err() != nil {
			v = fp.Verdict{Status: fp.Unknown, Reason: "timeout"}
		}
		cancel()
		last = v
		switch v.Status {
		case fp.Pass:
			return v, n
		case fp.Fail:
			votes[v.Prediction]++
			if votes[v.Prediction] >= 2 {
				return v, n
			}
			last.Status = fp.Unknown
			last.Reason = "mismatch_unconfirmed"
		default:
			if !retryFingerprintReason(v.Reason) {
				return v, n
			}
		}
		if n == fingerprintMaxAttempts {
			return last, n
		}
		delay := []time.Duration{5 * time.Second, 15 * time.Second}[n-1]
		if retryAfter > delay {
			delay = retryAfter
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) <= delay {
			return last, n
		}
		if !wait(ctx, delay) {
			return last, n
		}
	}
	return last, fingerprintMaxAttempts
}
