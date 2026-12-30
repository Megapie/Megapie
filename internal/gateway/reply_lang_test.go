package gateway

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/yetone/magpie/internal/provider"
)

// The language is the user's words', not a tool's output (a Chinese file
// read in an English conversation), the agent's prompt, or a block the
// agent adds to a user turn; and the newest of them, found however far
// back the user last spoke.
func TestConversationLangReadsTheUsersWords(t *testing.T) {
	zhFile := func(i int) (string, string) {
		return `{"cmd":"cat README.zh.md"}`, fmt.Sprintf("这是一个解析器。它会读取源代码并生成语法树 %d", i)
	}
	for _, from := range []provider.Protocol{provider.Responses, provider.Chat, provider.Anthropic, provider.Gemini} {
		body := toolTurns(from, 70, zhFile, false)
		if got := conversationLang(from, []byte(body)); got != langEN {
			t.Errorf("%s: a Chinese tool output in an English conversation read as %s", from, got)
		}
		zh := strings.Replace(toolTurns(from, 70, codexRead, false), "why does parse panic?", "parse 为什么会 panic？", 1)
		if got := conversationLang(from, []byte(zh)); got != langZH {
			t.Errorf("%s: a Chinese ask 70 turns back read as %s", from, got)
		}
	}
	// Claude Code's reminder beside a Chinese ask, in one user turn
	zh := `{"messages":[{"role":"user","content":[{"type":"text","text":"<system-reminder>\nThe user's CLAUDE.md says: always answer briefly and run the tests.\n</system-reminder>"},{"type":"text","text":"查一下测试为什么失败"}]}]}`
	if got := conversationLang(provider.Anthropic, []byte(zh)); got != langZH {
		t.Errorf("a Chinese ask beside a reminder read as %s", got)
	}
	// the agent's English prompt and a Chinese system prompt aren't the user's
	sys := `{"system":"你是一个编程助手","messages":[{"role":"user","content":"why does parse panic?"}]}`
	if got := conversationLang(provider.Anthropic, []byte(sys)); got != langEN {
		t.Errorf("a Chinese system prompt made the conversation %s", got)
	}
	if got := conversationLang(provider.Responses, []byte(`{"input":"parse 为什么会 panic？"}`)); got != langZH {
		t.Errorf("Responses' one-string input read as %s", got)
	}
	if got := conversationLang(provider.Chat, []byte(`{"messages":[]}`)); got != langEN {
		t.Errorf("an empty conversation read as %s", got)
	}
}

// tenacious_eagle_96548 on Discord: a Chinese conversation's loop is told
// in Chinese, any other in English, on every protocol; the notice names
// neither magpie nor a quota, since it goes upstream with the next turn.
func TestToolLoopNoticeInTheConversationsLanguage(t *testing.T) {
	const en, zh = "This turn was stopped", "这一轮在发给模型之前已被停止"
	asks := []struct{ name, lang, ask, says string }{
		{"English", langEN, "why does parse panic?", en},
		{"Chinese", langZH, "parse 为什么会 panic？帮我看看", zh},
		{"Traditional", langZH, "parse 為什麼會 panic？幫我看看這個", zh},
		{"Japanese", langEN, "parse がパニックするのはなぜ？", en},
	}
	tested := map[string]bool{}
	for _, a := range asks {
		tested[a.lang] = true
		f := toolLoopNotices[a.lang]
		if strings.Contains(strings.ToLower(f), "magpie") || strings.Contains(strings.ToLower(f), "quota") || strings.Count(f, "%d") != 1 || strings.Count(f, "%s") != 1 {
			t.Fatalf("%s notice: %q", a.lang, f)
		}
		for _, x := range toolLoopAsks {
			t.Run(a.name+"/"+x.name, func(t *testing.T) {
				v := &countingVendor{}
				gw := toolLoopOn(t, v)
				// the ask far back, past the turns the guard reads
				turn := func(i int) (string, string) {
					if i < 60 {
						return pollJob(i)
					}
					return codexRead(i)
				}
				body := strings.Replace(toolTurns(x.from, 60+toolLoopStops, turn, x.stream), "why does parse panic?", a.ask, 1)
				got := askAgent(t, gw+x.path, body)
				if !strings.Contains(got, a.says) || !strings.Contains(got, "sed -n 1,200p src/parser.rs") || v.asked.Load() != 0 {
					t.Fatalf("not told in %s (vendor asked %d):\n%s", a.lang, v.asked.Load(), got)
				}
			})
		}
	}
	if len(tested) != len(toolLoopNotices) {
		t.Fatalf("%d notices, %d tested", len(toolLoopNotices), len(tested))
	}
}

// The sample is the first langSample runes of the user's newest words,
// cut where they lie: a pasted text was turned into runes whole to keep
// 4000 of them, four times its size on every streamed try (precis1onz on
// X: a 512 MiB container went over).
func TestLangWordsSamplesWithoutCopyingTheText(t *testing.T) {
	zh := strings.Repeat("这是", 3000) // 6000 runes
	body := `{"messages":[{"role":"user","content":"older ask"},{"role":"user","content":"` + zh + `"}]}`
	got := langWords(provider.Chat, []byte(body))
	if want := strings.Repeat("这是", 2000) + "\n"; got != want {
		t.Fatalf("sample is %d runes, want the text's first %d and a newline", utf8.RuneCountInString(got), langSample)
	}
	short := `{"messages":[{"role":"user","content":"older ask"},{"role":"user","content":"新的问题"}]}`
	if got := langWords(provider.Chat, []byte(short)); got != "新的问题\nolder ask\n" {
		t.Fatalf("two short asks sampled as %q", got)
	}

	big := []byte(`{"messages":[{"role":"user","content":"` + strings.Repeat("why does parse panic? ", 200_000) + `"}]}`)
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	langWords(provider.Chat, big)
	runtime.ReadMemStats(&after)
	if used := after.TotalAlloc - before.TotalAlloc; used > uint64(2*len(big)) {
		t.Fatalf("sampling a %d MB text allocated %d MB", len(big)>>20, used>>20)
	}
}
