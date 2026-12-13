//go:build unit
package service
import ("encoding/json";"testing";"bytes")
func TestACPUsageSettlementWire(t *testing.T) {
 b:=[]byte(`{"usageMetadata":{"promptTokenCount":49840,"cachedContentTokenCount":40161,"candidatesTokenCount":4903,"acp2api_usage_settlement":{"status":"aggregate","round_id":"round_fixture123","part":3,"duration_ms":24958}}}`)
 u:=extractGeminiUsage(b);if u==nil || u.InputTokens!=9679 || u.OutputTokens!=4903 || u.CacheReadInputTokens!=40161 {t.Fatalf("token counters changed: %+v",u)}
 out,_:=json.Marshal(u)
 if !bytes.Contains(out,[]byte(`"acp2api_usage_settlement":{"status":"aggregate"`)) {t.Fatalf("settlement metadata discarded: %s",out)}
}
