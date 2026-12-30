//go:build !nogui

package tray

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
)

func TestNoticeWordsAreText(t *testing.T) {
	const body = `<a href="https://x.example">Sign in</a> <img src="file:///x"> R&D`
	if _, got := gateway.NotifyWords("t", body); got != body {
		t.Errorf("notification body = %q, want %q", got, body)
	}
	title, text := gateway.NotifyWords(strings.Repeat("名", 3000), strings.Repeat("字", 3000))
	if title != strings.Repeat("名", 256/3) || text != strings.Repeat("字", 1024/3) {
		t.Errorf("notification cut to %d title bytes and %d body bytes", len(title), len(text))
	}
}
