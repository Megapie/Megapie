package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

func TestTextWrittenCallSearchRouted(t *testing.T) {
	search := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			io.WriteString(w, `{"data":[{"id":"claude-haiku-4-5"}]}`)
		case "/v1/messages":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"id":"s","type":"message","role":"assistant","model":"claude-haiku-4-5","content":[
				{"type":"server_tool_use","id":"srv","name":"web_search","input":{"query":"go"}},
				{"type":"web_search_tool_result","tool_use_id":"srv","content":[{"type":"web_search_result","title":"Go downloads","url":"https://go.dev/dl/"}]},
				{"type":"text","text":"The latest Go is 1.27.1."}],"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":5}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer search.Close()
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(chunkOf("Let me look.\n\n"+issueDSML[:40]), chunkOf(issueDSML[40:]), stopChunk, `data: [DONE]`))
	}))
	defer model.Close()

	fresh(t)
	hosts := searchHosts[provider.Anthropic]
	searchHosts[provider.Anthropic] = append(hosts, provider.HostOf(search.URL))
	defer func() { searchHosts[provider.Anthropic] = hosts }()
	for _, p := range []provider.Provider{
		{ID: "srch", Name: "Search", Key: "k", Anthropic: search.URL},
		{ID: "deep", Name: "Deep", Key: "k", Chat: model.URL, Models: []string{"deep-chat"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	p, _ := provider.Find("srch")
	if _, err := p.Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name, path, body string
	}{
		{"messages", "/v1/messages", `{"model":"deep/deep-chat","max_tokens":1000,"stream":false,"messages":[{"role":"user","content":"What is the latest Go?"}],
			"tools":[{"name":"Bash","description":"run","input_schema":{"type":"object","properties":{"command":{"type":"string"}}}},{"type":"web_search_20250305","name":"web_search","max_uses":8}]}`},
		{"chat", "/v1/chat/completions", `{"model":"deep/deep-chat","stream":false,"messages":[{"role":"user","content":"What is the latest Go?"}],` + issueTools + `,"web_search_options":{}}`},
		{"responses", "/v1/responses", `{"model":"deep/deep-chat","stream":false,"input":"What is the latest Go?","tools":[{"type":"function","name":"Bash","parameters":{"type":"object","properties":{"command":{"type":"string"}}}},{"type":"web_search"}]}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			New().Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, c.path, strings.NewReader(c.body)))
			raw := rec.Body.String()
			if rec.Code != 200 {
				t.Fatalf("%d %s", rec.Code, raw)
			}
			path := map[string]string{"messages": "content.0.text", "chat": "choices.0.message.content", "responses": "output.0.content.0.text"}[c.name]
			if got := gjson.Get(raw, path).Str; got != "Let me look.\n\n"+issueDSML || strings.Contains(raw, `"tool_use"`) || strings.Contains(raw, `"function_call"`) || strings.Contains(raw, `"tool_calls"`) {
				t.Fatalf("reply %s", raw)
			}
		})
	}
}
