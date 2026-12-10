package main

import (
	"strings"
	"unicode"
)

// messageLengthLimit is the most characters Discord accepts in one message
// for accounts without Nitro.
const messageLengthLimit = 2000

// splitMessageContent breaks content into parts of at most limit runes each,
// so text over Discord's limit can go out as several messages. It cuts at the
// last newline that fits, else the last whitespace, else mid-word; the
// separator it cuts at is dropped. Whitespace-only parts are skipped because
// Discord rejects empty messages. Content within the limit, including empty
// content (a files-only message), comes back as a single part unchanged.
func splitMessageContent(content string, limit int) []string {
	runes := []rune(content)
	if limit <= 0 || len(runes) <= limit {
		return []string{content}
	}

	var parts []string

	for len(runes) > limit {
		cut, skip := splitPoint(runes[:limit+1], limit)

		if part := string(runes[:cut]); strings.TrimSpace(part) != "" {
			parts = append(parts, strings.TrimRightFunc(part, unicode.IsSpace))
		}

		runes = runes[cut+skip:]
	}

	if part := string(runes); strings.TrimSpace(part) != "" {
		parts = append(parts, strings.TrimRightFunc(part, unicode.IsSpace))
	}

	if len(parts) == 0 {
		return []string{content}
	}

	return parts
}

// splitPoint picks where to cut window, which holds one rune more than
// limit so a separator right at the limit still counts. It returns the
// length of the part to keep and how many separator runes to drop after it.
func splitPoint(window []rune, limit int) (cut int, skip int) {
	// A newline is the most natural break, then any whitespace; index 0 is
	// excluded so every part makes progress.
	for index := len(window) - 1; index > 0; index-- {
		if window[index] == '\n' {
			return index, 1
		}
	}

	for index := len(window) - 1; index > 0; index-- {
		if unicode.IsSpace(window[index]) {
			return index, 1
		}
	}

	return limit, 0
}
