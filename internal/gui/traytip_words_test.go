package gui

import (
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// yi_time on Discord, magpie in Chinese on Windows (v0.1.2777): the tray
// icon's tooltip said "WorkBuddy / Credits 0 / 500 credits · 已用 0% · 27
// 天 13 小时 后重置". The window's name and unit come from the WorkBuddy
// plugin in English; the Usage page's card says them in the page's
// language (t(w.name), t(w.unit)), and the tooltip says them as the card
// does.
func TestTrayTooltipSaysWindowWordsAsTheCard(t *testing.T) {
	now := time.Date(2026, 11, 3, 12, 0, 0, 0, time.UTC)
	at := now.Add(27*24*time.Hour + 13*time.Hour + 20*time.Minute)
	card := provider.SubscriptionQuota{Provider: "workbuddy", Name: "WorkBuddy",
		Windows: []provider.QuotaWindow{{Name: "Credits", Used: 0, ResetsAt: &at, Display: "0 / 500", Amount: 0, Limit: 500, Unit: "credits"}}}
	want := map[string]string{
		"en": "WorkBuddy\nCredits 0 / 500 credits · 0% used · resets in 27d 13h",
		"zh": "WorkBuddy\n积分 0 / 500 积分 · 已用 0% · 27 天 13 小时 后重置",
	}
	for lang, w := range want {
		if _, tip := trayCardText(lang, card, now, nil); tip != w {
			t.Errorf("%s tooltip =\n%q, want\n%q", lang, tip, w)
		}
	}

	// a pool's window, named with its pool (trayShared): the pool's name
	// is the vendor's, its window's the page's
	pooled := provider.SubscriptionQuota{Provider: "antigravity", Name: "Antigravity",
		Windows: []provider.QuotaWindow{{Name: "5 hours", Pool: "Gemini", Used: 10, Aside: true}}}
	if _, tip := trayCardText("zh", pooled, now, nil); !strings.Contains(tip, "Gemini · 5 小时 已用 10%") {
		t.Errorf("zh pooled tooltip = %q", tip)
	}

	// #10969: a Remote magpie key's issuer-limit window translates the
	// "issuer" tag too, keeping model patterns
	// verbatim and respecting "window: Daily" over the update channel word.
	issuerWant := map[string][2]string{
		"en": {"Tokens today · issuer", "Spend this week · issuer · codex/*"},
		"zh": {"今日 Token · 签发密钥", "本周花费 · 签发密钥 · codex/*"},
	}
	for lang, want := range issuerWant {
		if got := trayWindowName(lang, "Tokens today · issuer"); got != want[0] {
			t.Errorf("%s trayWindowName(Tokens today · issuer) = %q, want %q", lang, got, want[0])
		}
		if got := trayWindowName(lang, "Spend this week · issuer · codex/*"); got != want[1] {
			t.Errorf("%s trayWindowName(Spend this week · issuer · codex/*) = %q, want %q", lang, got, want[1])
		}
	}
	if got := trayWindowName("zh", "Daily"); got != "每日" {
		t.Errorf("zh trayWindowName(Daily) = %q, want 每日", got)
	}

	// a window counting one model's tokens says its words for any model,
	// the one its plugin adds next too, and keeps the id (0xMixiaoxiao's
	// WorkBuddy AI card said DeepSeek's in Chinese and Kimi's in English)
	for lang, want := range map[string][2]string{
		"en": {"{m} tokens (est.)", "{m} tokens"},
		"zh": {"{m} token（估算）", "{m} token"},
	} {
		for _, m := range []string{"deepseek-v4.1-flash", "kimi-k3.2-flash", "vendor/next-9"} {
			for i, name := range []string{m + " tokens (est.)", m + " tokens"} {
				says := strings.ReplaceAll(want[i], "{m}", m)
				if got := trayWindowName(lang, name); got != says {
					t.Errorf("%s trayWindowName(%s) = %q, want %q", lang, name, got, says)
				}
				if got := trayWindowName(lang, "WorkBuddy · "+name); got != "WorkBuddy · "+says {
					t.Errorf("%s trayWindowName(WorkBuddy · %s) = %q, want %q", lang, name, got, "WorkBuddy · "+says)
				}
			}
		}
	}
	// a name that isn't a model's id is left as given
	if got := trayWindowName("zh", "Bonus tokens"); got != "Bonus tokens" {
		t.Errorf("zh trayWindowName(Bonus tokens) = %q", got)
	}
}

// The words plugins name and count their usage windows in are said in
// Chinese, so neither the card nor the tray's tooltip shows
// one in English (the names and units in magpie-community/plugins'
// usage() results, 2026-11-03; a model's or a plan's own name stays as
// given).
func TestPluginWindowWordsSaidInEveryLanguage(t *testing.T) {
	words := []string{
		// units
		"credits", "tokens", "requests", "questions",
		// window names
		"Credits", "Extra credits", "Prepaid credits", "Free model tokens", "{model} tokens (est.)", "{model} tokens", "tokens (est.)", // workbuddy
		"Add-on credits", "Dedicated credits", "Shared credits", "Total credits", // qoder
		"Monthly credits", "Purchased credits", "5-hour window", // agnes
		"Promotional Credits",                         // gcp-ai
		"Free models",                                 // devin
		"Free usage", "Monthly", "Included", "Weekly", // cursor
		"Free trial",                   // kiro
		"Dollar Usage",                 // trae
		"Neurons/day (free allowance)", // cloudflare-workers-ai
		"AI Q&A",                       // orcaterm
		"5 hours", "7 days",
		"Spending limit", // a ChatGPT workspace seat's (provider.CodexSpendLimit, #8431)
		"window: issuer", // Remote magpie issued key's issuer-limit tag (#10969)
	}
	for _, w := range words {
		if _, ok := pageWords("zh")[w]; !ok {
			t.Errorf("i18n.js's Chinese doesn't say %q", w)
		}
	}
}

// parsePageWords reads every entry of a block, two to a line too, with
// its escapes, and leaves out what isn't an entry.
func TestParsePageWords(t *testing.T) {
	src := "const I18N = {\n  zh: {\n    // a comment: \"not\": \"this\"\n    \"Repository\": \"仓库\", \"Branch\": \"分支\",\n    \"say \\\"{n}\\\"\": \"说「{n}」\",\n  },\n  \"zh-TW\": {\n    \"Credits\": \"積分\",\n  },\n};\nconst NOTICES = [\n  \"Credits\": \"no\",\n];\n"
	got := parsePageWords(src)
	if got["zh"]["Repository"] != "仓库" || got["zh"]["Branch"] != "分支" || got["zh"][`say "{n}"`] != "说「{n}」" || got["zh-TW"]["Credits"] != "積分" {
		t.Errorf("parsed %v", got)
	}
	if _, ok := got["zh"]["not"]; ok || len(got) != 2 {
		t.Errorf("parsed a comment or past the table: %v", got)
	}
}

// parsePageWordsIn reads only the language asked for.
func TestParsePageWordsInOneLanguage(t *testing.T) {
	src := "const I18N = {\n  zh: {\n    \"Credits\": \"积分\",\n  },\n  \"zh-TW\": {\n    \"Credits\": \"積分\",\n  },\n};\n"
	got := parsePageWordsIn(src, "zh-TW")
	if len(got) != 1 || got["zh-TW"]["Credits"] != "積分" {
		t.Errorf("parsed %v", got)
	}
	if pageWords("zh")["Credits"] != "积分" || len(pageWords("en")) != 0 {
		t.Errorf("zh says %q, en has %d words", pageWords("zh")["Credits"], len(pageWords("en")))
	}
}

// The tray keeps the words it asked for, not the language's whole table:
// a word asked again is not looked up again, and the table a lookup
// parsed is let go a minute later.
func TestPageWordKeepsOnlyAskedWords(t *testing.T) {
	wordsMu.Lock()
	wordsLang, wordsAsked, wordsTable = "", nil, nil
	wordsMu.Unlock()
	t.Cleanup(func() {
		wordsMu.Lock()
		wordsLang, wordsAsked, wordsTable = "", nil, nil
		wordsMu.Unlock()
	})
	parsed := func() int {
		wordsMu.Lock()
		defer wordsMu.Unlock()
		return wordsParsed
	}
	now := time.Now()
	start := parsed()
	if askWord("zh", "Credits", now) == "" || askWord("zh", "5 hours", now) == "" {
		t.Fatal("zh has Credits and 5 hours")
	}
	if askWord("zh", "no such words", now) != "" {
		t.Fatal("a word the page doesn't have")
	}
	if n := parsed() - start; n != 1 {
		t.Fatalf("one card's words parsed the table %d times, want 1", n)
	}
	later := now.Add(wordsTableFor)
	for range 3 {
		askWord("zh", "Credits", later)
		askWord("zh", "no such words", later)
	}
	wordsMu.Lock()
	held := wordsTable != nil
	wordsMu.Unlock()
	if held {
		t.Fatal("the table is still held a minute after the lookup")
	}
	if n := parsed() - start; n != 1 {
		t.Fatalf("words asked before were looked up again: %d parses", n)
	}
	if askWord("en", "Credits", later) != "" {
		t.Fatal("en answered with zh's word")
	}
}
