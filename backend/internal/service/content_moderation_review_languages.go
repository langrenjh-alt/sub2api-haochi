package service

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Review-only phrases, never used by the no-key blocking policy.
//
//go:embed moderation_rules/review_languages.json
var reviewLanguageData []byte

// Site-managed, review-only data. Keep this file outside data/public and
// outside the repository. Reloaded at process startup. Each line is a single
// phrase, never a command, part of the model's instructions or a no-key block.
const localReviewPhraseFile = "data/moderation/review-phrases.txt"

func readLocalReviewPhrases(file string) ([]string, error) {
	const limit = 1 << 20
	info, err := os.Lstat(file)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, errors.New("invalid local review phrase file")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return nil, err
	}
	if len(b) > limit || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return nil, errors.New("invalid local review phrase data")
	}
	var phrases []string
	seen := make(map[string]bool)
	for _, raw := range strings.Split(strings.TrimPrefix(string(b), "\uFEFF"), "\n") {
		phrase := strings.TrimSpace(raw)
		if phrase == "" {
			continue
		}
		if utf8.RuneCountInString(phrase) > 512 {
			return nil, errors.New("local review phrase too long")
		}
		key := foldReviewKeyword(phrase)
		if key == "" || seen[key] {
			continue
		}
		if len(phrases) >= 10000 {
			return nil, errors.New("too many local review phrases")
		}
		seen[key] = true
		phrases = append(phrases, phrase)
	}
	return phrases, nil
}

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
	local, err := readLocalReviewPhrases(localReviewPhraseFile)
	if err != nil {
		panic("invalid local review phrase file: " + err.Error())
	}
	for _, phrase := range local {
		if !seen[phrase] {
			terms = append(terms, phrase)
			seen[phrase] = true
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
