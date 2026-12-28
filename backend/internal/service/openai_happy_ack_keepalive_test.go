package service

import (
	"io"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
)

func TestHappyAckWaitsForCompleteUpstreamKeepalive(t *testing.T) {
	for _, tc := range []struct {
		name, prefix, suffix string
	}{
		{"between event and data", "event: keepalive\n", upstreamKeepaliveData + "\n\n"},
		{"before blank line", upstreamKeepaliveData + "\n", "\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				c, w, account := happyTestContext()
				c.Set(happyAckKey, &happyAck{start: w.start, deadline: w.start.Add(500 * time.Millisecond)})
				reader, writer := io.Pipe()
				go func() {
					defer writer.Close()
					_, _ = io.WriteString(writer, tc.prefix)
					// The deadline expires while the keepalive is on the wire.
					time.Sleep(600 * time.Millisecond)
					_, _ = io.WriteString(writer, tc.suffix+happyTest429)
				}()

				ttft, usage, err := happyTestRun(c, account, reader, false)
				var failover *UpstreamFailoverError
				require.ErrorAs(t, err, &failover)
				require.Equal(t, tc.prefix+tc.suffix+happyFrame(false, false), w.Body.String())
				require.Equal(t, 600*time.Millisecond, c.GetTime("happy_first_response_at").Sub(w.start))
				require.Equal(t, -1, OpenAICompactKeepaliveAdjustedWrittenSize(c))
				require.False(t, HappyReplayBlocked(c))
				require.Nil(t, ttft)
				require.Zero(t, usage)
			})
		})
	}
}
