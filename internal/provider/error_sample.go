package provider

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/plugin/compat"
)

// ErrorSample keeps structured error codes separate from the decoded
// words used to recognize a refusal. Both reads have the same bound.
func ErrorSample(body []byte) (sample, words []byte) {
	sample = ErrorExcerpt(body)
	if len(body) > errScanCap {
		words = appendDecodedUnicode(sample)
	} else {
		words = catalog.Words(sample)
	}
	return sample, compat.VendorWords(words)
}

// errScanCap bounds how much of an oversized failed reply error
// classifiers scan (#10841): a plain 24MB error body spent ~13s in
// failure()'s regexes (demanded/demandRefused and the rest). Real
// upstream errors put their message, code, or trailing summary near the
// start or end; keeping the first and last half preserves both without
// scanning megabytes of filler. Bodies up to errScanCap are returned as
// is, with zero allocation.
const errScanCap = 16 << 10

func ErrorExcerpt(b []byte) []byte {
	if len(b) <= errScanCap {
		return b
	}
	half := errScanCap / 2
	head := b[:half]
	for trim := 0; trim < utf8.UTFMax-1 && len(head) > 0; trim++ {
		r, sz := utf8.DecodeLastRune(head)
		if r != utf8.RuneError || sz != 1 {
			break
		}
		head = head[:len(head)-1]
	}
	tail := b[len(b)-half:]
	for trim := 0; trim < utf8.UTFMax-1 && len(tail) > 0 && !utf8.RuneStart(tail[0]); trim++ {
		tail = tail[1:]
	}
	out := make([]byte, 0, len(head)+1+len(tail))
	out = append(out, head...)
	out = append(out, '\n')
	out = append(out, tail...)
	return out
}

// appendDecodedUnicode appends a \uXXXX-decoded view of b when b was cut
// by ErrorExcerpt and therefore may no longer be valid JSON for
// catalog.Words. Handles surrogate pairs too.
func appendDecodedUnicode(b []byte) []byte {
	if !bytes.Contains(b, []byte(`\u`)) {
		return b
	}
	out := make([]byte, len(b), len(b)*2+1)
	copy(out, b)
	out = append(out, '\n')
	hex4 := func(s []byte) (rune, bool) {
		if len(s) < 4 {
			return 0, false
		}
		var v rune
		for i := range 4 {
			c := s[i]
			switch {
			case c >= '0' && c <= '9':
				v = v*16 + rune(c-'0')
			case c >= 'a' && c <= 'f':
				v = v*16 + rune(c-'a'+10)
			case c >= 'A' && c <= 'F':
				v = v*16 + rune(c-'A'+10)
			default:
				return 0, false
			}
		}
		return v, true
	}
	for i := 0; i < len(b); {
		if b[i] == '\\' && i+6 <= len(b) && b[i+1] == 'u' {
			if r1, ok := hex4(b[i+2 : i+6]); ok {
				i += 6
				if utf16.IsSurrogate(r1) && i+6 <= len(b) && b[i] == '\\' && b[i+1] == 'u' {
					if r2, ok := hex4(b[i+2 : i+6]); ok {
						if dec := utf16.DecodeRune(r1, r2); dec != utf8.RuneError {
							r1 = dec
							i += 6
						}
					}
				}
				out = utf8.AppendRune(out, r1)
				continue
			}
		}
		out = append(out, b[i])
		i++
	}
	return out
}

// VendorMessage is the message of a vendor's error, or its body.
func VendorMessage(b []byte) string {
	var e struct {
		Error  json.RawMessage `json:"error"`
		Errors struct {
			Message string `json:"message"`
		} `json:"errors"` // ModelScope's
		Code json.RawMessage `json:"code"` // WorkBuddy's {code, msg}
		Msg  string          `json:"msg"`
	}
	if json.Unmarshal(b, &e) == nil {
		if e.Errors.Message != "" {
			return e.Errors.Message
		}
		if len(e.Error) == 0 && e.Msg != "" {
			if code := strings.Trim(string(e.Code), `"`); code != "" && code != "0" && code != "null" {
				return e.Msg + " (" + code + ")"
			}
		}
		if len(e.Error) > 0 {
			var m struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(e.Error, &m) == nil && m.Message != "" {
				return m.Message
			}
			var s string
			if json.Unmarshal(e.Error, &s) == nil {
				return s
			}
		}
	}
	// a web page is said for what it is, not as markup
	if said, ok := WebPage(b); ok {
		return said
	}
	return string(b)
}
