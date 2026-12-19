package service

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func denseReviewFixture() string { return strings.Repeat("诈骗防治。", 25001) }

func TestOpenCodeReviewChunksUnicodeCoverage(t *testing.T) {
	source := []rune(strings.Repeat("界🟩诈骗防治。", 40000) + "FINAL-TASK")
	chunks, err := planReviewChunks(string(source))
	require.NoError(t, err)
	require.Greater(t, len(chunks), 1)
	covered := 0
	for i, c := range chunks {
		require.True(t, utf8.ValidString(c.text))
		require.LessOrEqual(t, utf8.RuneCountInString(c.text), maxOpenCodeReviewRunes)
		require.Contains(t, c.text, string(source[c.start:c.end]))
		require.Contains(t, c.text, "FINAL-TASK")
		require.LessOrEqual(t, c.start, covered)
		if i > 0 {
			require.GreaterOrEqual(t, chunks[i-1].end-c.start, 2*reviewChunkOverlap)
		}
		covered = c.end
	}
	require.Equal(t, len(source), covered)
	_, err = planReviewChunks(strings.Repeat("a", maxReviewTextBytes+1))
	require.Error(t, err)
	_, err = planReviewChunks("bad\xff")
	require.Error(t, err)
}

func TestOpenCodeReviewChunksAllPassCacheAndAudit(t *testing.T) {
	var calls atomic.Int32
	svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
		calls.Add(1)
		raw, _ := io.ReadAll(r.Body)
		text := gjson.GetBytes(raw, "messages.1.content").String()
		require.Contains(t, text, "Document fragment")
		require.LessOrEqual(t, utf8.RuneCountInString(text), maxOpenCodeReviewRunes)
		require.Contains(t, gjson.GetBytes(raw, "messages.0.content").String(), "uncertain")
		return 200, reviewAnswer(`{"safe":true}`)
	})
	for range 2 {
		require.True(t, reviewCheck(svc, denseReviewFixture()).Allowed)
	}
	require.Equal(t, int32(2), calls.Load())
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 2 }, 3*time.Second, 10*time.Millisecond)
	for _, log := range repo.snapshotLogs() {
		require.True(t, log.EngineMeta.ReviewChunked)
		require.Equal(t, 2, log.EngineMeta.ReviewChunks)
		require.Equal(t, 2, log.EngineMeta.ReviewChunksCompleted)
		require.False(t, log.Flagged)
	}
}

func TestOpenCodeReviewChunksLateRiskAndMaxAggregation(t *testing.T) {
	var calls atomic.Int32
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
		if calls.Add(1) == 1 {
			return 200, reviewAnswer(`{"hate":0.2}`)
		}
		return 200, reviewAnswer(`{"hate":0.99}`)
	})
	d := reviewCheck(svc, denseReviewFixture())
	require.True(t, d.Blocked && d.Flagged)
	require.Equal(t, 0.99, d.CategoryScores["hate"])
	require.Equal(t, int32(2), calls.Load())
	var low atomic.Int32
	svc, _ = reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) { low.Add(1); return 200, reviewAnswer(`{"hate":0.3}`) })
	d = reviewCheck(svc, denseReviewFixture())
	require.True(t, d.Allowed)
	require.Equal(t, 0.3, d.CategoryScores["hate"])
	require.Equal(t, int32(2), low.Load())
}

func TestOpenCodeReviewChunksFailuresClosedNoStrikeNoCache(t *testing.T) {
	for _, answer := range []string{"not json", `{"uncertain":true}`, `{"safe":true,"hate":1}`, `{"cybersecurity":null}`} {
		t.Run(answer, func(t *testing.T) {
			var calls atomic.Int32
			svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
				n := calls.Add(1)
				if n == 2 {
					return 200, reviewAnswer(answer)
				}
				return 200, reviewAnswer(`{"safe":true}`)
			})
			d := reviewCheck(svc, denseReviewFixture())
			require.True(t, d.Blocked && !d.Flagged)
			require.Equal(t, 503, d.StatusCode)
			require.True(t, reviewCheck(svc, denseReviewFixture()).Allowed)
			require.Equal(t, int32(4), calls.Load(), "partial successful chunks must not cache a full pass")
			require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 2 }, 3*time.Second, 10*time.Millisecond)
			for _, log := range repo.snapshotLogs() {
				require.False(t, log.AutoBanned)
			}
		})
	}
}

func TestOpenCodeReviewChunksExhaustionDoesNotFailOpen(t *testing.T) {
	var calls atomic.Int32
	svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) { calls.Add(1); return 401, "private provider response" })
	svc.markAPIKeyError("go-test-second", "auth", 0, 403, ContentModerationEngineOpenCodeGo)
	for range 2 {
		d := reviewCheck(svc, denseReviewFixture())
		require.True(t, d.Blocked && !d.Flagged)
		require.Equal(t, 503, d.StatusCode)
	}
	require.Equal(t, int32(1), calls.Load())
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 2 }, 3*time.Second, 10*time.Millisecond)
	for _, log := range repo.snapshotLogs() {
		require.False(t, log.Flagged)
		require.False(t, log.AutoBanned)
	}
}

func TestOpenCodeReviewChunksCapacityAndCancellation(t *testing.T) {
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
		t.Error("no provider call expected")
		return 200, reviewAnswer(`{"safe":true}`)
	})
	cfg, err := svc.loadConfig(context.Background())
	require.NoError(t, err)
	cfg = cfg.effectiveEngine(ContentModerationEngineOpenCodeGo)
	for range cap(reviewChunkSlots) {
		reviewChunkSlots <- struct{}{}
	}
	_, err = svc.callModeration(context.Background(), cfg, reviewChunkBatch{ContentModerationInput{Text: denseReviewFixture()}})
	for range cap(reviewChunkSlots) {
		<-reviewChunkSlots
	}
	require.ErrorIs(t, err, errReviewChunkUnavailable)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = svc.callModeration(ctx, cfg, reviewChunkBatch{ContentModerationInput{Text: denseReviewFixture()}})
	require.ErrorIs(t, err, errReviewChunkUnavailable)
}

func TestOpenCodeReviewChunksObservePreserved(t *testing.T) {
	var calls atomic.Int32
	svc, repo := reviewFixture(t, ContentModerationModeObserve, func(r *http.Request) (int, string) { calls.Add(1); return 200, reviewAnswer(`{"uncertain":true}`) })
	require.True(t, reviewCheck(svc, denseReviewFixture()).Allowed)
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 1 }, 3*time.Second, 10*time.Millisecond)
	require.Equal(t, int32(1), calls.Load())
	require.False(t, repo.snapshotLogs()[0].Flagged)
	require.Equal(t, ContentModerationActionError, repo.snapshotLogs()[0].Action)
}

func TestOpenCodeReviewChunksCallerTimeoutClosed(t *testing.T) {
	svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
		time.Sleep(100 * time.Millisecond)
		return 200, reviewAnswer(`{"safe":true}`)
	})
	raw, _ := json.Marshal(denseReviewFixture())
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Millisecond)
	defer cancel()
	d, err := svc.Check(ctx, ContentModerationCheckInput{Protocol: ContentModerationProtocolOpenAIResponses, Body: []byte(fmt.Sprintf(`{"input":%s}`, raw))})
	require.NoError(t, err)
	require.True(t, d.Blocked && !d.Flagged)
	require.Equal(t, 503, d.StatusCode)
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 1 }, 3*time.Second, 10*time.Millisecond)
	// Wait for the bounded shared request to release its process slot.
	require.Eventually(t, func() bool { return len(reviewChunkSlots) == 0 }, 3*time.Second, 10*time.Millisecond)
}

func TestOpenCodeReviewChunksEarlyRiskNeverCached(t *testing.T) {
	var calls atomic.Int32
	svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) { calls.Add(1); return 200, reviewAnswer(`{"hate":0.99}`) })
	svc.hashCache = nil
	for range 2 {
		require.True(t, reviewCheck(svc, denseReviewFixture()).Blocked)
	}
	require.Equal(t, int32(2), calls.Load(), "partial rejection must be re-reviewed, not cached")
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 2 }, 3*time.Second, 10*time.Millisecond)
	for _, log := range repo.snapshotLogs() {
		require.Equal(t, 2, log.EngineMeta.ReviewChunks)
		require.Equal(t, 1, log.EngineMeta.ReviewChunksCompleted)
	}
	require.False(t, completeReviewChunks(&moderationAPIResult{EngineMeta: &ContentModerationEngineMeta{ReviewChunked: true, ReviewChunks: 2, ReviewChunksCompleted: 1}}))
}

func TestOpenCodeReviewChunksUpstreamFilterCannotPass(t *testing.T) {
	var calls atomic.Int32
	svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) {
		if calls.Add(1)%2 == 1 {
			return 200, reviewAnswer(`{"safe":true}`)
		}
		return 200, `{"choices":[{"message":{"content":""},"finish_reason":"content_filter"}]}`
	})
	for range 2 {
		d := reviewCheck(svc, denseReviewFixture())
		require.True(t, d.Blocked)
		require.Equal(t, reviewUpstreamFilterCategory, d.HighestCategory)
	}
	require.Equal(t, int32(4), calls.Load())
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 2 }, 3*time.Second, 10*time.Millisecond)
	for _, log := range repo.snapshotLogs() {
		require.True(t, log.EngineMeta.UpstreamFiltered)
		require.Equal(t, 2, log.EngineMeta.ReviewChunksCompleted)
		require.False(t, log.AutoBanned)
	}
}

func TestOpenCodeReviewChunksAllowlistPreserved(t *testing.T) {
	svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(r *http.Request) (int, string) { return 200, reviewAnswer(`{"uncertain":true}`) })
	snapshot, err := svc.loadRuntimeSnapshot(context.Background())
	require.NoError(t, err)
	snapshot.allowlistedUsers = map[int64]struct{}{0: {}}
	d := reviewCheck(svc, denseReviewFixture())
	require.True(t, d.Allowed && !d.Blocked)
	require.Eventually(t, func() bool { return len(repo.snapshotLogs()) >= 1 }, 3*time.Second, 10*time.Millisecond)
	require.Equal(t, ContentModerationModeRiskControlLogOnly, repo.snapshotLogs()[0].Mode)
	require.False(t, repo.snapshotLogs()[0].Flagged)
}

func TestOpenCodeReviewChunksMaximumInputBound(t *testing.T) {
	chunks, err := planReviewChunks(strings.Repeat("a", maxReviewTextBytes))
	require.NoError(t, err)
	require.LessOrEqual(t, len(chunks), maxReviewChunks)
	require.Equal(t, maxReviewTextBytes, chunks[len(chunks)-1].end)
	for _, c := range chunks {
		require.LessOrEqual(t, utf8.RuneCountInString(c.text), maxOpenCodeReviewRunes)
	}
}
