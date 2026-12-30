package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

func besideFakeChatOnly(t *testing.T, id string, up http.Handler) string {
	t.Helper()
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Setenv("FAKE_ID", id)
	t.Setenv("FAKE_CHAT_ONLY", "1")
	t.Cleanup(plugin.Settle)
	testenv.FakeVendor(t, up)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.APIKey(ctx, id, 0, nil, "k1", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	pid := provider.PluginID(id)
	if p, err := provider.Find(pid); err != nil || !p.IsPlugin() || p.PluginProvider() != id {
		t.Fatalf("Find(%s) = %+v, %v", pid, p, err)
	}
	return pid
}

// A plugin whose only API is chat completions (Cursor's) can say its
// upstream answers a client's web search by itself (searches: true,
// feature-detected through magpie.chatSearches): the gateway passes the
// client's search on to it instead of offering magpie's web_search beside
// it, respects SearchAll, never picks or lists it as a searcher for other
// models, and reports it to another magpie as "magpie" rather than "native"
// so a peer magpie forwards direct searches for its models without picking
// them as a searcher.
func TestChatOnlyPluginSearchesWhenSaid(t *testing.T) {
	t.Setenv("FAKE_CHAT_SEARCHES", "1")
	var mu sync.Mutex
	var bodies []string
	pid := besideFakeChatOnly(t, "cursor", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		var q struct {
			Stream   bool              `json:"stream"`
			Tools    []json.RawMessage `json:"tools"`
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		_ = json.Unmarshal(b, &q)
		hasToolResult := slices.ContainsFunc(q.Messages, func(m struct {
			Role string `json:"role"`
		}) bool {
			return m.Role == "tool"
		})
		if q.Stream && strings.Contains(string(b), `"name":"web_search"`) && !hasToolResult {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(
				`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"web_search","arguments":"{\"query\":\"latest go\"}"}}]},"finish_reason":"tool_calls"}]}`,
				`data: [DONE]`))
			return
		}
		if q.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(
				`data: {"id":"c2","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"Go 1.27.1 is out."},"finish_reason":"stop"}]}`,
				`data: [DONE]`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c3","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"Go 1.27.1 is out."},"finish_reason":"stop"}]}`)
	}))

	p, err := provider.Find(pid)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Speaks(), []provider.Protocol{provider.Chat}) {
		t.Fatalf("Speaks = %v, want [chat]", p.Speaks())
	}
	if !searchesItself(*p, provider.Chat) || searchesItself(*p, provider.Anthropic) || searchesItself(*p, provider.Responses) {
		t.Fatalf("searchesItself: chat=%v anthropic=%v responses=%v",
			searchesItself(*p, provider.Chat), searchesItself(*p, provider.Anthropic), searchesItself(*p, provider.Responses))
	}
	if got := webSearchOf(provider.Entry{Provider: p, Model: "fake-1"}); got != searchNative {
		t.Fatalf("web_search %q", got)
	}
	post := func(path, body string) string {
		t.Helper()
		mu.Lock()
		bodies = nil
		mu.Unlock()
		rec := httptest.NewRecorder()
		New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(body)))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "Go 1.27.1 is out.") {
			t.Fatalf("%s: %d %s", path, rec.Code, rec.Body.String())
		}
		mu.Lock()
		defer mu.Unlock()
		if len(bodies) == 0 {
			t.Fatalf("%s: plugin received no request", path)
		}
		return bodies[0]
	}

	// 1. Streamed Chat with web_search_options: {} goes straight through without magpie's tool.
	got := post("/v1/chat/completions", `{"model":"`+pid+`/fake-1","stream":true,"web_search_options":{},"messages":[{"role":"user","content":"latest go?"}]}`)
	if !strings.Contains(got, `"web_search_options":{}`) || strings.Contains(got, `"function"`) {
		t.Fatalf("chat stream web_search_options: body=%s", got)
	}

	// 2. Streamed Chat with tools: [{type: "web_search_preview"}] relays as sent without magpie's tool.
	got = post("/v1/chat/completions", `{"model":"`+pid+`/fake-1","stream":true,"tools":[{"type":"web_search_preview"}],"messages":[{"role":"user","content":"latest go?"}]}`)
	if !strings.Contains(got, `"web_search_preview"`) || strings.Contains(got, `"function"`) {
		t.Fatalf("chat stream web_search_preview: body=%s", got)
	}

	// 3. Chat with Google-shaped search tools takes the translation path: strips the nameless Google tool and sends web_search_options: {}.
	for _, gtool := range []string{`{"googleSearch":{}}`, `{"type":"google_search"}`} {
		got = post("/v1/chat/completions", `{"model":"`+pid+`/fake-1","stream":true,"tools":[`+gtool+`],"messages":[{"role":"user","content":"latest go?"}]}`)
		if !strings.Contains(got, `"web_search_options":{}`) || strings.Contains(got, `"tools"`) {
			t.Fatalf("chat google tool %s: body=%s", gtool, got)
		}
	}

	// 4. Anthropic /v1/messages and Responses /v1/responses translate to Chat with web_search_options: {}.
	got = post("/v1/messages", `{"model":"`+pid+`/fake-1","max_tokens":200,"stream":false,"tools":[{"type":"web_search_20250305","name":"web_search"}],"messages":[{"role":"user","content":"latest go?"}]}`)
	if !strings.Contains(got, `"web_search_options":{}`) || strings.Contains(got, `"tools"`) {
		t.Fatalf("anthropic to chat plugin: body=%s", got)
	}
	got = post("/v1/responses", `{"model":"`+pid+`/fake-1","stream":false,"tools":[{"type":"web_search"}],"input":"latest go?"}`)
	if !strings.Contains(got, `"web_search_options":{}`) || strings.Contains(got, `"tools"`) {
		t.Fatalf("responses to chat plugin: body=%s", got)
	}
	got = post("/v1beta/models/"+pid+"/fake-1:generateContent", `{"tools":[{"googleSearch":{}}],"contents":[{"role":"user","parts":[{"text":"latest go?"}]}]}`)
	if !strings.Contains(got, `"web_search_options":{}`) || strings.Contains(got, `"tools"`) {
		t.Fatalf("gemini to chat plugin: body=%s", got)
	}

	// 5. Chat without search (omitted or null web_search_options) sends no active web_search_options.
	got = post("/v1/chat/completions", `{"model":"`+pid+`/fake-1","stream":false,"messages":[{"role":"user","content":"hi"}]}`)
	if strings.Contains(got, `"web_search_options"`) {
		t.Fatalf("chat without search added web_search_options: %s", got)
	}

}

// A chat-only plugin that doesn't set searches: true still gets magpie's
// web_search tool, and a custom key+URL provider with Searches: true keeps
// searching on Anthropic/Responses rather than Chat (and a chat-only custom
// key+URL provider with Searches: true stays in RelaysSaidToSearch).
func TestChatPluginWithoutSearchesAndCustomRelayUnchanged(t *testing.T) {
	var mu sync.Mutex
	var got string
	pid := besideFakeChatOnly(t, "plainchat", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		if got == "" {
			got = string(b)
		}
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`,
			`data: [DONE]`))
	}))
	p, err := provider.Find(pid)
	if err != nil {
		t.Fatal(err)
	}
	if searchesItself(*p, provider.Chat) {
		t.Fatal("plain chat plugin without searches: true reported searchesItself on Chat")
	}
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(`{"model":"`+pid+`/fake-1","stream":true,"web_search_options":{},"messages":[{"role":"user","content":"latest go?"}]}`)))
	if rec.Code != 200 || !strings.Contains(got, `"name":"web_search"`) {
		t.Fatalf("plain chat plugin: %d body=%s", rec.Code, got)
	}

	relay := provider.Provider{ID: "myrelay", Name: "MyRelay", Key: "sk-x", Chat: "https://relay.invalid/v1", Anthropic: "https://relay.invalid", Models: []string{"claude-sonnet-5"}, Searches: true}
	if searchesItself(relay, provider.Chat) || !searchesItself(relay, provider.Anthropic) {
		t.Fatalf("custom relay searchesItself: chat=%v anthropic=%v", searchesItself(relay, provider.Chat), searchesItself(relay, provider.Anthropic))
	}
}
