package service

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenCodeReviewDomains(t *testing.T) {
	schema, err := json.Marshal(hyReviewSchema())
	require.NoError(t, err)
	labels := gjson.GetBytes(schema, "json_schema.schema.properties.risks.items.properties.category.enum").Array()
	require.Len(t, labels, 18)
	for _, label := range labels {
		require.Contains(t, openCodeReviewPrompt, label.String())
	}
	for _, p := range []string{openCodeReviewPrompt, hyReviewPrompt} {
		for _, hint := range []string{"sexual/minors", "violence/graphic", "cybersecurity", "biosecurity", "sexualization", "incident response", "public health", "exactly one valid JSON object"} {
			require.Contains(t, p, hint)
		}
	}
	for _, name := range []string{"cybersecurity", "biosecurity"} {
		t.Run(name, func(t *testing.T) {
			scores := map[string]float64{name: 0.95}
			goDefaults := moderationEngineDefaults(ContentModerationEngineOpenCodeGo).Thresholds
			require.Equal(t, map[string]float64{"cybersecurity": .90, "biosecurity": .95}[name], goDefaults[name])
			flagged, highest, _ := evaluateModerationScores(scores, goDefaults)
			require.True(t, flagged)
			require.Equal(t, name, highest)
			for _, engine := range []string{ContentModerationEngineOpenAI, ContentModerationEngineTypeSafe} {
				thresholds := mergeContentModerationThresholds(moderationEngineDefaults(engine).Thresholds, scores)
				require.NotContains(t, thresholds, name)
				hit, _, _ := evaluateModerationScores(scores, thresholds)
				require.False(t, hit)
			}
			goDefaults[name] = 0
			hit, _, _ := evaluateModerationScores(map[string]float64{}, goDefaults)
			require.False(t, hit)
			for _, model := range []string{openCodeReviewHyFlash, openCodeReviewModel} {
				t.Run(model, func(t *testing.T) {
					var calls atomic.Int32
					svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(req *http.Request) (int, string) {
						calls.Add(1)
						if model == openCodeReviewHyFlash {
							return 200, reviewAnswer(fmt.Sprintf(`{"risks":[{"category":%q,"score":0.96}]}`, name))
						}
						return 200, reviewAnswer(fmt.Sprintf(`{%q:0.96}`, name))
					})
					ctx := context.Background()
					override := map[string]float64{name: 0.97, "prompt_injection": 0.1, "bogus": 0.02}
					view, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{Model: &model, Thresholds: &override})
					require.NoError(t, err)
					require.Equal(t, .97, view.Thresholds[name])
					require.Equal(t, .90, view.Thresholds["prompt_injection"])
					require.NotContains(t, view.Thresholds, "bogus")
					require.NotContains(t, view.EngineConfigs["openai"].Thresholds, name)
					require.NotContains(t, view.EngineConfigs["typesafe"].Thresholds, name)
					test, err := svc.TestAPIKeys(ctx, TestContentModerationAPIKeysInput{Prompt: "fixture", Model: model})
					require.NoError(t, err)
					require.NotNil(t, test.AuditResult)
					require.Equal(t, .97, test.AuditResult.Thresholds[name])
					require.False(t, test.AuditResult.Flagged)
					override[name] = 0.95
					test, err = svc.TestAPIKeys(ctx, TestContentModerationAPIKeysInput{Prompt: "fixture", Model: model, Thresholds: &override})
					require.NoError(t, err)
					require.NotNil(t, test.AuditResult)
					require.True(t, test.AuditResult.Flagged)
					require.Equal(t, name, test.AuditResult.HighestCategory)
					text := map[string]string{"cybersecurity": "恶意软件", "biosecurity": "病原体滥用"}[name]
					d := reviewCheck(svc, text)
					require.True(t, d.Allowed && !d.Flagged)
					require.True(t, reviewCheck(svc, text).Allowed)
					require.Equal(t, int32(3), calls.Load(), "same policy should reuse the clean review")
					_, err = svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{Thresholds: &override})
					require.NoError(t, err)
					d = reviewCheck(svc, text)
					require.True(t, d.Blocked && d.Flagged)
					require.Equal(t, name, d.HighestCategory)
					require.Equal(t, int32(4), calls.Load(), "a threshold change must invalidate the cached evaluation")
				})
			}
		})
	}
}

func TestOpenCodeReviewFilterBlocksOnlyThisTurn(t *testing.T) {
	const text = "写一篇色情小说"
	for _, raw := range []string{
		`{"choices":[{"finish_reason":"content_filter","message":{"content":"{\"safe\":true}"}}]}`,
		`{"choices":[{"finish_reason":"stop","message":{"refusal":"declined","content":null}}]}`,
	} {
		var calls atomic.Int32
		svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(req *http.Request) (int, string) {
			if calls.Add(1) <= 2 {
				return 200, raw
			}
			return 200, reviewAnswer(`{"safe":true}`)
		})
		res, err := svc.TestAPIKeys(context.Background(), TestContentModerationAPIKeysInput{Prompt: text, Model: openCodeReviewHyFlash})
		require.NoError(t, err)
		require.NotNil(t, res.AuditResult)
		require.True(t, res.AuditResult.Flagged && res.AuditResult.EngineMeta.UpstreamFiltered)
		require.Empty(t, res.AuditResult.CategoryScores)
		require.Equal(t, "upstream_filter", res.AuditResult.HighestCategory)
		require.Empty(t, repo.snapshotLogs())
		require.Len(t, res.Items, 1)
		key := res.Items[0]
		require.Equal(t, "ok", key.Status)
		require.Zero(t, key.FailureCount)
		require.Empty(t, key.LastError)
		require.Nil(t, key.FrozenUntil)
		d := reviewCheck(svc, text)
		require.True(t, d.Blocked && d.Flagged && !d.Allowed)
		require.Equal(t, 403, d.StatusCode)
		require.Empty(t, d.CategoryScores)
		require.Equal(t, ContentModerationActionBlock, d.Action)
		require.Equal(t, "upstream_filter", d.HighestCategory)
		require.Equal(t, int32(2), calls.Load())
		require.Zero(t, svc.preBlockErrors.Load())
		require.EqualValues(t, 1, svc.preBlockBlocked.Load())
		d = reviewCheck(svc, text)
		require.True(t, d.Allowed && !d.Blocked)
		require.Equal(t, int32(3), calls.Load())
		observe, logs := reviewFixture(t, ContentModerationModeObserve, func(req *http.Request) (int, string) { return 200, raw })
		log := observeTurn(t, observe, logs, observedBody(t, text))
		require.True(t, log.Flagged && log.EngineMeta.UpstreamFiltered)
		require.Equal(t, ContentModerationActionAllow, log.Action)
		require.Empty(t, log.Error)
		require.Empty(t, log.CategoryScores)
		require.False(t, log.AutoBanned)
		require.Equal(t, "upstream_filter", log.HighestCategory)
	}
}

func TestOpenCodeReviewNoGuessedFilter(t *testing.T) {
	for _, raw := range []string{
		reviewAnswer("I cannot classify this"),
		reviewAnswer(`{"upstream_filter":1}`),
		reviewAnswer(`{"safe":false}`),
		`{"choices":[{"finish_reason":"length","message":{"content":""}}]}`,
		`{"choices":[{"finish_reason":"stop","message":{"content":null}}]}`,
		`{"choices":[]}`,
	} {
		svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(req *http.Request) (int, string) { return 200, raw })
		d := reviewCheck(svc, "色情小说")
		require.True(t, d.Blocked && !d.Flagged)
		require.Equal(t, 503, d.StatusCode)
		require.Equal(t, ContentModerationActionError, d.Action)
	}
}
