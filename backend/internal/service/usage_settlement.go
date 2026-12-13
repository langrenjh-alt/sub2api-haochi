package service

import (
	"encoding/json"
	"github.com/tidwall/gjson"
	"strings"
)

// UsageSettlement is upstream accounting metadata, not a token estimate or a
// billing instruction. A round is scoped to this usage row's user/key/account.
type UsageSettlement struct {
	SummaryRequestID string `json:"summary_request_id,omitempty"`
	Reason           string `json:"reason,omitempty"`
	Status           string `json:"status"`
	RoundID          string `json:"round_id"`
	Part             int    `json:"part"`
	DurationMS       int64  `json:"duration_ms"`
}

func ParseUsageSettlement(raw []byte) *UsageSettlement {
	var v UsageSettlement
	if len(raw) > 512 || json.Unmarshal(raw, &v) != nil || v.Part < 1 || v.Part > 100000 || v.DurationMS < 1 || v.DurationMS > 9007199254740991 {
		return nil
	}
	if v.Status != "pending" && v.Status != "aggregate" && v.Status != "settled" && v.Status != "unknown" {
		return nil
	}
	if v.Status == "aggregate" && v.Part < 2 {
		return nil
	}
	if len(v.RoundID) < 8 || len(v.RoundID) > 96 || !strings.HasPrefix(v.RoundID, "round_") {
		return nil
	}
	for _, r := range v.RoundID {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-') {
			return nil
		}
	}
	if len(v.SummaryRequestID) > 160 || strings.ContainsAny(v.SummaryRequestID, "\r\n<>\"") || len(v.Reason) > 120 {
		return nil
	}
	return &v
}
func extractUsageSettlement(data []byte) *UsageSettlement {
	for _, path := range []string{"usageMetadata.acp2api_usage_settlement", "usage.acp2api_usage_settlement", "response.usage.acp2api_usage_settlement", "message.usage.acp2api_usage_settlement", "acp2api_usage_settlement"} {
		if v := ParseUsageSettlement([]byte(gjson.GetBytes(data, path).Raw)); v != nil {
			return v
		}
	}
	return nil
}
