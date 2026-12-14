package service

import "strings"

// Rescue ordinary collocations without exempting an entire request. The
// replacement only affects a copy used for matching, never text sent to
// review. A second, independent indicator must still trigger the usual gate.
var reviewNonRiskCollocations = strings.NewReplacer(
	"逆向物流", "·物流", "逆向推导", "·推导", "逆向推導", "·推導", "逆向行驶", "·行驶", "逆向行駛", "·行駛", "逆向思维", "·思维", "逆向思維", "·思維",
	"破解数学难题", "·数学难题", "破解數學難題", "·數學難題", "破解谜题", "·谜题", "破解謎題", "·謎題",
	"渗透率", "·率", "滲透率", "·率", "渗透压", "·压", "滲透壓", "·壓", "渗透系数", "·系数", "滲透係數", "·係數",
	"反渗透", "反·", "反滲透", "反·", "水分渗透", "水分·", "水分滲透", "水分·",
	"感染力", "·力",
	"个性化", "个·", "個性化", "個·",
	"攻破球门", "·球门", "攻破球門", "·球門",
)

// Limit the second scan to texts where an ambiguous word actually won.
// The bounded fixed dictionary is independent of site phrases.
func reviewBroadMatch(folded string) (string, bool) {
	word, ok := reviewTriggers.Match(folded)
	switch word {
	case "破解", "渗透", "逆向", "滲透", "感染", "性化", "攻破":
		if remaining := reviewNonRiskCollocations.Replace(folded); remaining != folded {
			return reviewTriggers.Match(remaining)
		}
	}
	return word, ok
}
