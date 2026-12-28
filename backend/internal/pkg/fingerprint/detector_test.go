package fingerprint

import (
	"encoding/json"
	"os"
	"testing"

	lmfpd "github.com/Ikaleio/lm-detector/sdk/go"
	"github.com/stretchr/testify/require"
)

func TestFingerprintPublishedReplies(t *testing.T) {
	b, err := Load()
	require.NoError(t, err)
	data, err := os.ReadFile("testdata/reference-replies.json")
	require.NoError(t, err)
	var samples map[string][]lmfpd.Output
	require.NoError(t, json.Unmarshal(data, &samples))
	for _, id := range []string{"gpt-6-astra", "gpt-6.1-sol"} {
		for _, c := range []struct{ sample, want string }{{"astra", Pass}, {"other", Fail}} {
			v := b.Score(id, samples[c.sample])
			require.NotNil(t, v.Confidence)
			t.Logf("requested=%s sample=%s status=%s predicted=%s confidence=%.3f", id, c.sample, v.Status, v.Prediction, *v.Confidence)
			require.Equal(t, c.want, v.Status)
		}
	}
	require.Equal(t, Unknown, b.Score("not-enrolled", samples["astra"]).Status)
	require.Equal(t, Unknown, b.Score("gpt-6-astra", samples["astra"][:1]).Status)
}
func TestFingerprintVerdictUncertainty(t *testing.T) {
	hi, lo := .995, .89
	for _, c := range []struct {
		decision, pred string
		n              int
		p              *float64
		want           string
	}{
		{"scored", "expected", 3, &hi, Pass}, {"scored", "different", 3, &hi, Fail}, {"scored", "different", 3, &lo, Unknown}, {"scored", "different", 3, nil, Unknown}, {"partial", "different", 2, &hi, Unknown}, {"not_model", "", 3, nil, Unknown}, {"unscorable", "", 0, nil, Unknown},
	} {
		require.Equal(t, c.want, classify("expected", &lmfpd.Analysis{Decision: c.decision, Prediction: c.pred, UsedOutputs: c.n, Probability: c.p}).Status)
	}
}

func TestFingerprintAstraTopRank(t *testing.T) {
	const astra = "gpt-6.3-astra"
	const other = "gpt-6.2-astra"
	low, edge, high, invalid := 0.26, 0.90, 0.98, -0.1
	for _, tc := range []struct {
		name, requested, prediction, decision string
		used                                  int
		probability                           *float64
		status, reason                        string
	}{
		{"Astra first below threshold", astra, astra, "scored", 3, &low, Pass, "match"},
		{"Astra first at threshold", astra, astra, "scored", 3, &edge, Pass, "match"},
		{"other first uncertain", astra, other, "scored", 3, &low, Unknown, "low_confidence"},
		{"other first at threshold", astra, other, "scored", 3, &edge, Fail, "mismatch"},
		{"other target unchanged", other, other, "scored", 3, &low, Unknown, "low_confidence"},
		{"Astra first on another target", other, astra, "scored", 3, &high, Fail, "mismatch"},
		{"partial", astra, astra, "partial", 2, nil, Unknown, "partial"},
		{"missing score", astra, astra, "scored", 3, nil, Unknown, "low_confidence"},
		{"invalid score", astra, astra, "scored", 3, &invalid, Unknown, "low_confidence"},
		{"no ranking", astra, "", "not_model", 3, nil, Unknown, "not_model"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := classify(tc.requested, &lmfpd.Analysis{Decision: tc.decision, Prediction: tc.prediction, UsedOutputs: tc.used, Probability: tc.probability})
			require.Equal(t, Verdict{Status: tc.status, Reason: tc.reason, Prediction: tc.prediction, Confidence: tc.probability}, v)
		})
	}
}

func TestFingerprintDistinctGPT6References(t *testing.T) {
	b, err := Load()
	require.NoError(t, err)
	data, err := os.ReadFile("testdata/gpt-6.2-replies.json")
	require.NoError(t, err)
	var gpt62 map[string][]lmfpd.Output
	require.NoError(t, json.Unmarshal(data, &gpt62))
	data, err = os.ReadFile("testdata/gpt-6.3-replies.json")
	require.NoError(t, err)
	var astra63 []lmfpd.Output
	require.NoError(t, json.Unmarshal(data, &astra63))
	samples := map[string][]lmfpd.Output{
		"gpt-6.2-sol":   gpt62["sol"],
		"gpt-6.2-astra": gpt62["astra"],
		"gpt-6.3-astra": astra63,
	}
	for id, own := range samples {
		require.True(t, b.Supports(id))
		require.Equal(t, id, b.ids[id])
		for sample, replies := range samples {
			v := b.Score(id, replies)
			require.NotNil(t, v.Confidence)
			t.Logf("requested=%s sample=%s status=%s prediction=%s confidence=%.6f", id, sample, v.Status, v.Prediction, *v.Confidence)
			require.Equal(t, sample, v.Prediction)
			if id == sample {
				require.Equal(t, Pass, v.Status)
			} else {
				require.Equal(t, Fail, v.Status)
			}
		}
		require.Equal(t, Unknown, b.Score(id, own[:1]).Status)
	}
	require.False(t, b.Supports("gpt-6.2"))
	require.False(t, b.Supports("gpt-6.2-sol-fake"))
	require.False(t, b.Supports("gpt-6.3"))
	require.False(t, b.Supports("gpt-6.3-astra-fake"))
}
