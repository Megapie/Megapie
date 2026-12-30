package sessions

import (
	"strings"

	"unicode/utf16"
)

// claudeSlug is p as Claude Code names a project folder after it, before it
// cuts a long one: each UTF-16 unit that isn't a letter or digit is "-".
func claudeSlug(p string) string {
	var b strings.Builder
	for _, c := range utf16.Encode([]rune(p)) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
			b.WriteByte(byte(c))
		} else {
			b.WriteByte('-')
		}
	}
	return b.String()
}
