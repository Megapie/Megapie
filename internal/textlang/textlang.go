// Package textlang tells which of MegaPie's languages a text is written in,
// for a reply in the reader's own language.
package textlang

import "unicode"

// The languages told apart, by the locale the GUI names them by.
const (
	EN = "en"
	ZH = "zh"
)

// Of is the language s is written in, by its script: Han is Chinese, unless
// kana or Hangul beside it make it Japanese or Korean, and anything else is
// English. A mixed text is Chinese once it has two characters of it: a word
// of another script (a name, a quoted error) doesn't make the conversation
// that language.
func Of(s string) string {
	han, others := 0, 0
	for _, r := range s {
		switch {
		case unicode.Is(unicode.Han, r):
			han++
		case unicode.In(r, unicode.Hiragana, unicode.Katakana, unicode.Hangul) && r != 'ー' && r != '・':
			others++
		}
	}
	if han >= 2 && others < 2 {
		return ZH
	}
	return EN
}
