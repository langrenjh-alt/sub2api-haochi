package service

import (
	"fmt"
	"strings"
	"testing"
)

func jsonoptMultiBody(n int, edits bool) []byte {
	items := make([]string, n)
	for i := range items {
		if edits {
			items[i] = `{"type":"agent_message","content":[{"type":"encrypted_content","encrypted_content":"` + strings.Repeat("opaque ", 585) + `"}]}`
		} else {
			items[i] = `{"type":"message","content":"` + strings.Repeat("history ", 512) + `"}`
		}
	}
	return []byte(`{"tools":[{"type":"namespace","name":"collaboration","tools":[{"type":"function","name":"spawn_agent","parameters":{"properties":{"message":{"type":"string","encrypted":true}}}}]}],"input":[` + strings.Join(items, ",") + `],"large":9007199254740993}`)
}
func BenchmarkJSONOptMulti(b *testing.B) {
	for _, n := range []int{16, 256, 512} {
		for _, edits := range []bool{false, true} {
			body := jsonoptMultiBody(n, edits)
			b.Run(fmt.Sprintf("history_%d_edits_%v", n, edits), func(b *testing.B) {
				b.SetBytes(int64(len(body)))
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					_, _, err := transformOpenAIMultiAgentV2(body, false)
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}

func BenchmarkJSONOptMultiBaseline(b *testing.B) {
	for _, n := range []int{16, 256, 512} {
		for _, edits := range []bool{false, true} {
			body := jsonoptMultiBody(n, edits)
			b.Run(fmt.Sprintf("history_%d_edits_%v", n, edits), func(b *testing.B) {
				b.SetBytes(int64(len(body)))
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					_, _, err := transformOpenAIMultiAgentV2Legacy(body, false)
					if err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
