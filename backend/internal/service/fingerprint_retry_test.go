package service

import (
	"context"
	"net/http"
	"testing"
	"time"

	fp "github.com/Wei-Shaw/sub2api/internal/pkg/fingerprint"
	"github.com/stretchr/testify/require"
)

func TestFingerprintFiniteRetries(t *testing.T) {
	good := fp.Verdict{Status: fp.Pass, Reason: "match"}
	bad := fp.Verdict{Status: fp.Fail, Prediction: "other", Reason: "mismatch"}
	different := bad
	different.Prediction = "another"
	u := func(reason string) fp.Verdict { return fp.Verdict{Status: fp.Unknown, Reason: reason} }
	for _, c := range []struct {
		name   string
		seq    []fp.Verdict
		want   fp.Verdict
		delays []time.Duration
	}{
		{"pass", []fp.Verdict{good}, good, nil},
		{"retry recovers", []fp.Verdict{u("http_429"), good}, good, []time.Duration{5 * time.Second}},
		{"transient cap", []fp.Verdict{u("timeout"), u("http_503"), u("transport_error")}, u("transport_error"), []time.Duration{5 * time.Second, 15 * time.Second}},
		{"confirm mismatch", []fp.Verdict{bad, bad}, bad, []time.Duration{5 * time.Second}},
		{"false alarm", []fp.Verdict{bad, good}, good, []time.Duration{5 * time.Second}},
		{"mixed confidence", []fp.Verdict{bad, u("timeout"), different}, fp.Verdict{Status: fp.Unknown, Prediction: "another", Reason: "mismatch_unconfirmed"}, []time.Duration{5 * time.Second, 15 * time.Second}},
		{"no reference", []fp.Verdict{u("no_reference")}, u("no_reference"), nil},
		{"unauthorized", []fp.Verdict{u("http_401")}, u("http_401"), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			idx := 0
			var waits []time.Duration
			v, n := runFingerprintAttempts(context.Background(), func(context.Context) (bool, error) { return true, nil }, func(context.Context) (fp.Verdict, time.Duration) { v := c.seq[idx]; idx++; return v, 0 }, func(_ context.Context, d time.Duration) bool { waits = append(waits, d); return true })
			require.Equal(t, len(c.seq), n)
			require.Equal(t, c.want, v)
			require.Equal(t, c.delays, waits)
		})
	}
}
func TestFingerprintRetryAfterAndCanceledLease(t *testing.T) {
	now := time.Now().Truncate(time.Second)
	require.Equal(t, 22*time.Second, fingerprintRetryAfter("22", now))
	require.Equal(t, 31*time.Second, fingerprintRetryAfter(now.Add(31*time.Second).UTC().Format(http.TimeFormat), now))
	require.Zero(t, fingerprintRetryAfter("invalid", now))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	owned := true
	tries := 0
	v, n := runFingerprintAttempts(ctx, func(context.Context) (bool, error) { return owned, nil }, func(context.Context) (fp.Verdict, time.Duration) {
		tries++
		return fp.Verdict{Status: fp.Unknown, Reason: "http_429"}, 22 * time.Second
	}, func(_ context.Context, d time.Duration) bool {
		require.Equal(t, 22*time.Second, d)
		owned = false
		return true
	})
	require.Zero(t, n)
	require.Zero(t, v)
	require.Equal(t, 1, tries)
	v, n = runFingerprintAttempts(ctx, func(context.Context) (bool, error) { return true, nil }, func(context.Context) (fp.Verdict, time.Duration) {
		return fp.Verdict{Status: fp.Unknown, Reason: "http_429"}, 3 * time.Minute
	}, func(context.Context, time.Duration) bool { t.Fatal("must not retry before Retry-After"); return false })
	require.Equal(t, 1, n)
	require.Equal(t, "http_429", v.Reason)
}
