package gateway

import (
	"bytes"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestEffortKeepsConversationBytes(t *testing.T) {
	const sent = `[ {"role":"user", "content": "<&>","n":9007199254740993}, {"role":"assistant","content":"ok"} ]`
	for _, c := range []struct {
		proto              provider.Protocol
		field, extra, want string
	}{
		{provider.Chat, "messages", `,"reasoning":{"effort":"low","nonce":9007199254740993}`, `"effort":"high"`},
		{provider.Responses, "input", `,"reasoning":{"effort":"low","nonce":9007199254740993}`, `"effort":"high"`},
		{provider.Anthropic, "messages", `,"max_tokens":32000,"output_config":{"effort":"low","nonce":9007199254740993}`, `"effort":"high"`},
		{provider.Gemini, "contents", `,"generation_config":{"nonce":9007199254740993,"thinking_config":{"thinkingLevel":"low"}}`, `"thinkingLevel":"high"`},
	} {
		t.Run(string(c.proto), func(t *testing.T) {
			body := []byte(`{"model":"m","` + c.field + `":` + sent + c.extra + `}`)
			got := withModelEffort(c.proto, body, "m", "high", nil)
			if !bytes.Contains(got, []byte(c.want)) || !bytes.Contains(got, []byte(`"nonce":9007199254740993`)) || !bytes.Contains(got, []byte(sent)) {
				t.Errorf("changing effort changed history or vendor fields: %s", got)
			}
		})
	}
}

func TestEffortUpdatesOnlyTheLastChoice(t *testing.T) {
	const start = `{"reasoning":{"effort":"low"}, "input":[{"type":"configuration_update", "reasoning":{"effort":"low"}}, {"role":"user", "content":"go on"}, {"type":"configuration_update", "reasoning":{"effort":`
	const end = `, "summary": "auto"}}]}`
	got := withBodyEffort(provider.Responses, []byte(start+`"medium"`+end), "high")
	if string(got) != start+`"high"`+end {
		t.Errorf("changed the cached prefix: %s", got)
	}
}

func TestEffortSetsTopAndTurnTogether(t *testing.T) {
	const head = `{"thinking":{"type":"adaptive"},"output_config":{"effort":"high","nonce":9007199254740993}, "messages":[`
	const user = `{"role":"user", "content":"go on", "metadata":{"effort":"low"}}`
	const first = `{"role":"system","output_config":{"effort":"low", "trace":9007199254740993}}`
	const last = `{"role":"system", "output_config":{"effort":"medium"}}`
	got := withEffort(provider.Anthropic, []byte(head+first+","+user+","+last+"]}"), "high")
	if string(got) != head+strings.Replace(first, `"low"`, `"high"`, 1)+","+user+","+strings.Replace(last, `"medium"`, `"high"`, 1)+"]}" {
		t.Errorf("changed more than the two turn levels: %s", got)
	}
	const thread = `{"reasoning":{"effort":"low","nonce":9007199254740993}, "input":[{"type":"configuration_update", "reasoning":{"effort":"medium"}}, {"type":"configuration_update", "reasoning":{"effort":"max"}}, {"type":"configuration_update", "reasoning":{"summary":"auto"}}]}`
	got = withFixedEffort(provider.Responses, []byte(thread), "high")
	want := strings.NewReplacer(`"low"`, `"high"`, `"max"`, `"high"`).Replace(thread)
	if string(got) != want {
		t.Errorf("changed more than the top and last level: %s", got)
	}
}

func BenchmarkRouteEffort(b *testing.B) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Anthropic, provider.Responses} {
		b.Run(string(proto), func(b *testing.B) {
			body := largeConversation(proto, "p/m", 50000)
			if rel := holdBodyScoped(body, nil); rel != nil {
				defer rel()
			}
			b.ReportAllocs()
			for b.Loop() {
				if got := withModelEffort(proto, body, "m", "high", nil); sameSlice(got, body) {
					b.Fatal("effort unchanged")
				}
			}
		})
	}
}

func TestBudgetKeepsThinkingDisplay(t *testing.T) {
	const body = `{"max_tokens":30000,"thinking":{"type":"enabled", "display":"omitted", "budget_tokens":4096},"messages":[]}`
	got := withEffort(provider.Anthropic, []byte(body), "high")
	if want := strings.Replace(body, "4096", "24000", 1); string(got) != want {
		t.Errorf("the budget changed the client's thinking display: %s", got)
	}
}

func TestFixedEffortLeavesUnknownConfigsAlone(t *testing.T) {
	for _, c := range []struct {
		proto provider.Protocol
		ask   string
	}{
		{provider.Responses, `{"reasoning":"vendor-auto","input":"hi"}`},
		{provider.Anthropic, `{"thinking":"vendor-auto","messages":[]}`},
		{provider.Anthropic, `{"thinking":{"type":"adaptive"},"output_config":"vendor-auto"}`},
	} {
		body := []byte(c.ask)
		if got := withFixedEffort(c.proto, body, "max"); string(got) != c.ask {
			t.Errorf("%s lost its config: %s", c.proto, got)
		}
	}
}
