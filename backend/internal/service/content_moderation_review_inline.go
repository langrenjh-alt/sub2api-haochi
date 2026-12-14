package service

import "strings"

// splitReviewInlineImages visits only an already-selected text field. Recognize
// explicit, contiguous data:image/<subtype>;base64,... URLs, including Markdown
// and HTML attributes. No guesses about bare Base64, no remote URL fetches, no
// regex/backtracking. The text-only pass never decodes or copies image bytes.
func splitReviewInlineImages(text string, write func(string) bool, image func(string)) {
	const prefix = "data:image/"
	const marker = ";base64,"
	start := 0
	for i := 0; i+len(prefix)+len(marker) < len(text); {
		if text[i] != 'd' && text[i] != 'D' {
			i++
			continue
		}
		if !strings.EqualFold(text[i:i+len(prefix)], prefix) {
			i++
			continue
		}
		subtype := i + len(prefix)
		end := subtype
		for end < len(text) && end-subtype < 127 && reviewImageSubtypeByte(text[end]) {
			end++
		}
		if end == subtype || end+len(marker) >= len(text) || !strings.EqualFold(text[end:end+len(marker)], marker) {
			i = subtype
			continue
		}
		payload := end + len(marker)
		next := payload
		for next < len(text) && reviewBase64Byte(text[next]) {
			next++
		}
		if next < len(text) && text[next] == '=' {
			next++
			if next < len(text) && text[next] == '=' {
				next++
			}
		}
		// Leave incomplete markers and non-Base64 prose visible to the text
		// matcher. Actual type, padding bits, pixels and size are validated by
		// the same bounded image pipeline as native image parts after a hit.
		if next-payload < 4 || (next-payload)%4 != 0 {
			i = payload
			continue
		}
		if !write(text[start:i]) {
			return
		}
		if image != nil {
			url := text[i:next]
			if len(url) > maxContentModerationTestImageDataURLBytes {
				// Charge a size skip without allocating an oversized normalized URL.
				image(url)
			} else if header := text[i:payload]; header != strings.ToLower(header) {
				image(strings.ToLower(header) + text[payload:next])
			} else {
				image(url)
			}
		}
		start, i = next, next
	}
	_ = write(text[start:])
}

func reviewImageSubtypeByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '-' || c == '.'
}

func reviewBase64Byte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '+' || c == '/'
}
