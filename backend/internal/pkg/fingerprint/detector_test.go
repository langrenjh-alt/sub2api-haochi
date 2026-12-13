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

func TestFingerprintGPT62PublishedReplies(t *testing.T) {
	b, err := Load()
	require.NoError(t, err)
	data, err := os.ReadFile("testdata/gpt-6.2-replies.json")
	require.NoError(t, err)
	var samples map[string][]lmfpd.Output
	require.NoError(t, json.Unmarshal(data, &samples))
	for _, requested := range []string{"sol", "astra"} {
		id := "gpt-6.2-" + requested
		require.True(t, b.Supports(id))
		require.Equal(t, id, b.ids[id])
		for _, sample := range []string{"sol", "astra"} {
			v := b.Score(id, samples[sample])
			require.NotNil(t, v.Confidence)
			t.Logf("requested=%s sample=%s status=%s prediction=%s confidence=%.6f", id, sample, v.Status, v.Prediction, *v.Confidence)
			require.Equal(t, "gpt-6.2-"+sample, v.Prediction)
			if requested == sample {
				require.Equal(t, Pass, v.Status)
			} else {
				require.Equal(t, Fail, v.Status)
			}
		}
		require.Equal(t, Unknown, b.Score(id, samples[requested][:1]).Status)
	}
	require.False(t, b.Supports("gpt-6.2"))
	require.False(t, b.Supports("gpt-6.2-sol-fake"))
}
