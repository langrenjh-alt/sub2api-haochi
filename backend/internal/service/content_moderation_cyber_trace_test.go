package service

import (
	"context"
	"github.com/stretchr/testify/require"
	"net/http"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestOpenCodeCyberReceipt(t *testing.T) {
	const body = `{"instructions":"system-hidden","input":[{"role":"user","content":"private-history"},{"role":"assistant","content":"prior-answer"},{"role":"user","content":[{"type":"input_text","text":"current password=hunter1 name@example.com 192.0.2.10 https://example.com/a"},{"type":"input_image","image_url":"data:image/png;base64,IGNORE_IMAGE"}]}]}`
	const tool = `{"input":[{"role":"user","content":"prev-sensitive"},{"type":"function_call_output","output":"secret-output"}]}`
	for _, tc := range []struct {
		name, body, stage string
		wantCalls         int
		off               bool
	}{
		{"text", body, "local_clear", 0, false},
		{"tool", tool, "no_user_text", 0, false},
		{"mediaOnly", `{"input":[{"role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,no-copy"}]}]}`, "no_user_text", 0, false},
		{"inline", `{"input":"current data:image/png;base64,aGk="}`, "local_clear", 0, false},
		{"review", `{"input":"软件逆向"}`, "review_pass", 1, false},
		{"disabled", body, "", 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := 0
			svc, repo := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { n++; return 200, reviewAnswer(`{"cybersecurity":0.89}`) })
			on := !tc.off
			_, err := svc.UpdateConfig(context.Background(), UpdateContentModerationConfigInput{RecordNonHits: &on})
			require.NoError(t, err)
			gid := int64(53)
			ctx, tr := WithCyberReviewTrace(context.Background())
			d, err := svc.Check(ctx, ContentModerationCheckInput{GroupID: &gid, UserID: 1, APIKeyID: 2, Protocol: ContentModerationProtocolOpenAIResponses, Body: []byte(tc.body)})
			require.NoError(t, err)
			require.True(t, d.Allowed && !d.Flagged)
			require.Equal(t, tc.wantCalls, n)
			if tc.wantCalls == 0 {
				require.Empty(t, repo.snapshotLogs())
			}
			ev := tr.RefusedTurn([]byte(tc.body), 10)
			require.Nil(t, tr.RefusedTurn([]byte(tc.body), 10))
			if tc.off {
				require.Nil(t, ev)
			} else {
				require.NotNil(t, ev)
			}
			svc.RecordCyberPolicyEvent(context.Background(), CyberPolicyRecordInput{UserID: 1, APIKeyID: 2, GroupID: &gid, Evidence: ev, UpstreamMessage: "upstream"})
			var entry *ContentModerationLog
			for _, x := range repo.snapshotLogs() {
				if x.Action == "cyber_policy" {
					require.Nil(t, entry)
					entry = &x
				}
			}
			require.NotNil(t, entry)
			require.True(t, entry.Flagged)
			require.Equal(t, "upstream", entry.Error)
			if tc.off {
				require.Nil(t, entry.EngineMeta)
				require.Empty(t, entry.InputExcerpt)
				return
			}
			require.NotNil(t, entry.EngineMeta)
			require.Equal(t, tc.stage, entry.EngineMeta.CyberStage)
			if tc.stage == "no_user_text" {
				require.Empty(t, entry.InputExcerpt)
			} else {
				require.NotEmpty(t, entry.InputExcerpt)
			}
			if tc.wantCalls == 1 {
				require.NotNil(t, entry.EngineMeta.CyberScore)
				require.Equal(t, 0.89, *entry.EngineMeta.CyberScore)
				require.Equal(t, 0.90, entry.EngineMeta.CyberThreshold)
			}
			for _, bad := range []string{"system-hidden", "prior-answer", "private-history", "hunter1", "name@example", "192.0.2.", "example.com", "IGNORE_IMAGE", "aGk=", "data:image", "secret-output", "prev-sensitive"} {
				require.NotContains(t, entry.InputExcerpt, bad)
			}
			if tc.name == "text" {
				require.Contains(t, entry.InputExcerpt, "current")
			}
		})
	}
}

func TestOpenCodeCyberReceiptBinding(t *testing.T) {
	svc, _ := reviewFixture(t, ContentModerationModePreBlock, func(*http.Request) (int, string) { t.Error("model call"); return 400, "" })
	on := true
	ctx := context.Background()
	_, err := svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{RecordNonHits: &on})
	require.NoError(t, err)
	gid := int64(53)
	raw := []byte(`{"input":"first"}`)
	check := func() *CyberReviewTrace {
		req, tr := WithCyberReviewTrace(ctx)
		d, err := svc.Check(req, ContentModerationCheckInput{UserID: 1, GroupID: &gid, APIKeyID: 2, Protocol: ContentModerationProtocolOpenAIResponses, Body: raw})
		require.NoError(t, err)
		require.True(t, d.Allowed)
		return tr
	}
	require.Nil(t, check().RefusedTurn([]byte(`{"input":"second"}`), 10))
	ev := check().RefusedTurn(raw, 10)
	require.NotNil(t, ev)
	r, err := svc.loadRuntimeSnapshot(ctx)
	require.NoError(t, err)
	in := CyberPolicyRecordInput{UserID: 1, APIKeyID: 2, GroupID: &gid, Evidence: ev}
	reject := func(in CyberPolicyRecordInput) {
		l := &ContentModerationLog{}
		applyCyberEvidence(r, in, l)
		require.Empty(t, l.InputExcerpt)
		require.Nil(t, l.EngineMeta)
	}
	tmp := in
	tmp.UserID++
	reject(tmp)
	tmp = in
	tmp.APIKeyID++
	reject(tmp)
	tmp = in
	tmp.GroupID = nil
	reject(tmp)
	tmp = in
	tmp.LogOnly = true
	reject(tmp)
	tmp = in
	tmp.Evidence = nil
	reject(tmp)
	on = false
	_, err = svc.UpdateConfig(ctx, UpdateContentModerationConfigInput{RecordNonHits: &on})
	require.NoError(t, err)
	r, err = svc.loadRuntimeSnapshot(ctx)
	require.NoError(t, err)
	reject(in)
}

func TestOpenCodeCyberExcerptSafe(t *testing.T) {
	raw := `{"password":"a b","api_key":"shorty"} address me@example.net https://example.org/sensitive 192.0.2.11 13812341234 令牌=abcxyz Cookie: sid=private; session=abcdef`
	out := cyberExcerpt(raw)
	for _, s := range []string{"a b", "shorty", "example", "sensitive", "192.0", "1381234", "abcxyz", "private", "abcdef"} {
		require.NotContains(t, out, s)
	}
	out = cyberExcerpt(strings.Repeat("界", 230) + " password=VeryPrivateValue" + strings.Repeat("示", 4900))
	require.LessOrEqual(t, utf8.RuneCountInString(out), 240)
	require.True(t, utf8.ValidString(out))
	require.NotContains(t, out, "Very")
	require.NotContains(t, cyberExcerpt("msg -----BEGIN PRIVATE KEY----- private"), "private")
}
