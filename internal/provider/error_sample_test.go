package provider

import (
	"bytes"
	"testing"
)

// #10857: a lone UTF-16 surrogate before another \uXXXX escape must not
// consume the following escape when building the decoded error view.
func TestAppendDecodedUnicodeLoneSurrogate(t *testing.T) {
	// Lone high surrogate before \u7528\u91cf ("用量")
	in := []byte(`{"error":"\uD83D\u7528\u91cf\u4e0d\u8db3"}`)
	got := appendDecodedUnicode(in)
	if !bytes.Contains(got, []byte("用量不足")) {
		t.Fatalf("lone high surrogate swallowed following escape: %q", got)
	}
	// Lone low surrogate before \u4f59\u989d\u4e0d\u8db3 ("余额不足")
	inLow := []byte(`{"error":"\uDC00\u4f59\u989d\u4e0d\u8db3"}`)
	if gotLow := appendDecodedUnicode(inLow); !bytes.Contains(gotLow, []byte("余额不足")) {
		t.Fatalf("lone low surrogate swallowed following escape: %q", gotLow)
	}
	// Lone high surrogate immediately before a valid surrogate pair (\uD83D\uDE00 = 😀)
	inPairAfterLone := []byte(`{"error":"\uD83D\uD83D\uDE00\u7528\u91cf"}`)
	if gotPair := appendDecodedUnicode(inPairAfterLone); !bytes.Contains(gotPair, []byte("\uFFFD😀用量")) {
		t.Fatalf("lone high surrogate before valid pair: %q", gotPair)
	}
}
