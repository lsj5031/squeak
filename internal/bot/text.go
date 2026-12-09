package bot

import (
	"strings"
	"unicode/utf8"
)

// units is the length Telegram counts, in UTF-16 code units.
func units(s string) int {
	n := 0
	for _, r := range s {
		if r > 0xFFFF {
			n += 2
		} else {
			n++
		}
	}
	return n
}

// firstChunk returns the longest prefix that fits in max units. It cuts at a
// space when there is one, so words stay whole.
func firstChunk(s string, max int) string {
	if max < 1 {
		return ""
	}

	count, end := 0, 0
	for i, r := range s {
		width := 1
		if r > 0xFFFF {
			width = 2
		}
		if count+width > max {
			break
		}
		count += width
		end = i + utf8.RuneLen(r)
	}

	if end < len(s) {
		if space := strings.LastIndexByte(s[:end], ' '); space > 0 {
			end = space + 1
		}
	}
	return s[:end]
}
