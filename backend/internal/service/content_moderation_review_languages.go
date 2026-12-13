package service

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Review-only phrases, never used by the no-key blocking policy.
//
//go:embed moderation_rules/review_languages.json
var reviewLanguageData []byte

var reviewLanguageTerms, reviewLocales = loadReviewLanguages()

func loadReviewLanguages() ([]string, []string) {
	var rows map[string]map[string][]string
	if err := json.Unmarshal(reviewLanguageData, &rows); err != nil {
		panic(err)
	}
	terms := make([]string, 0)
	locales := make([]string, 0, len(rows))
	seen := make(map[string]bool)
	for language, row := range rows {
		locales = append(locales, language)
		for _, phrases := range row {
			for _, phrase := range phrases {
				if !seen[phrase] {
					terms = append(terms, phrase)
					seen[phrase] = true
				}
			}
		}
	}
	sort.Strings(terms)
	sort.Strings(locales)
	return terms, locales
}

// Use identical folding for multilingual phrases and the current turn.
// Do not pass folded text to the provider. The offline matcher retains
// its original NFKC behavior and smaller, independent list.
func foldReviewKeyword(text string) string {
	var b strings.Builder
	for _, r := range norm.NFKD.String(text) {
		if r != '\u0640' && (unicode.IsLetter(r) || unicode.IsNumber(r)) {
			_, _ = b.WriteRune(unicode.ToLower(r))
		}
	}
	return b.String()
}

func compileReviewTriggers() *contentModerationKeywordMatcher {
	words := strings.Fields(reviewCommunityTerms + " " + reviewAdditionalTerms)
	words = append(words, reviewLanguageTerms...)
	keys := make([]string, 0, len(words))
	seen := make(map[string]bool, len(words))
	for _, word := range words {
		key := foldReviewKeyword(word)
		if key != "" && !seen[key] {
			keys = append(keys, key)
			seen[key] = true
		}
	}
	return newContentModerationKeywordMatcher(keys)
}
