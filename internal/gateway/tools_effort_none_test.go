package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// toolsEffortChat is JJ-Lin's mock of a Chat-only relay (#2670): function
// tools with any reasoning_effort but okEffort are refused as Bedrock's
// are (#176), with "set reasoning_effort to 'none'"; none itself is refused
// naming the levels the model takes (gpt-6.1-sol there), unless noneOK
// (gpt-6-astra there). serves answers everything.
type toolsEffortChat struct {
	mu       sync.Mutex
	efforts  []string
	okEffort string
	noneOK   bool
	serves   bool
	model    string
	// newWords refuses in OpenAI's newer words (toolsConflictRefusal)
	newWords bool
}

// toolsConflictRefusal is OpenAI's newer refusal of tools with reasoning on
// Chat Completions, as skygunner's upstream answered it (#2670): said of
// the effort a request asks, or of the default when it asks none.
func toolsConflictRefusal(effort string) string {
	which := "requested"
	if effort == "" {
		which = "default"
	}
	return `{"error":{"type":"invalid_request_error","message":"On this model, function tools conflict with the ` + which + ` 'reasoning_effort' in Chat Completions. To disable reasoning in Chat, set 'reasoning_effort' to 'none'. For reasoning across tool turns, check whether /v1/responses supports your model and settings."}}`
}

func (c *toolsEffortChat) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	var m map[string]any
	json.Unmarshal(body, &m)
	e, _ := m["reasoning_effort"].(string)
	c.mu.Lock()
	c.efforts = append(c.efforts, e)
	c.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, tools := m["tools"]
	switch {
	case c.serves:
	case e == "none" && !c.noneOK:
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"Unsupported value: 'none' is not supported with the '`+c.model+`' model. Supported values are: 'low', 'medium', 'high', 'xhigh', and 'max'.","type":"invalid_request_error"}}`)
		return
	case tools && e != c.okEffort && c.newWords:
		w.WriteHeader(400)
		io.WriteString(w, toolsConflictRefusal(e))
		return
	case tools && e != c.okEffort:
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"code":null,"message":"Function tools with reasoning_effort are not supported for `+c.model+` in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'.","param":null,"type":"invalid_request_error"}}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, sse(
		`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"ok from relay"}}]}`,
		`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`,
		`data: [DONE]`))
}

// asked returns the efforts asked since the last call, and forgets them.
func (c *toolsEffortChat) asked() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.efforts
	c.efforts = nil
	return out
}

// toolsEffortOn saves a Chat-only provider id serving model from up.
func toolsEffortOn(t *testing.T, id, model string, up http.Handler) {
	t.Helper()
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Chat: srv.URL + "/v1", Models: []string{model}}); err != nil {
		t.Fatal(err)
	}
}

func codexToolsAt(model, effort string) string {
	return strings.Replace(fmt.Sprintf(codexToolsBody, model), `"effort":"high"`, `"effort":"`+effort+`"`, 1)
}

func TestToolsEffortNoneRefused(t *testing.T) {
	fresh(t)
	up := &toolsEffortChat{okEffort: "never", model: "gpt-6.1-sol"}
	toolsEffortOn(t, "relay", "gpt-6.1-sol", up)
	s := New()
	for i, effort := range []string{"xhigh", "high", "high"} {
		code, body := postTo(t, s, "/v1/responses", codexToolsAt("relay/gpt-6.1-sol", effort))
		got := up.asked()
		if code != 400 || !strings.Contains(body, "Function tools with reasoning_effort") || strings.Contains(body, "'none' is not supported") || strings.Contains(body, "which RELAY has no URL for") {
			t.Fatalf("request %d: %d %s", i+1, code, body)
		}
		if !slices.Equal(got, []string{effort}) {
			t.Fatalf("request %d asked %v, want %v", i+1, got, []string{effort})
		}
	}

	// a chat client's, relayed: the same
	fresh(t)
	toolsEffortOn(t, "relay", "gpt-6.1-sol", up)
	s = New()
	up.asked()
	for i, want := range [][]string{{"high"}, {"high"}} {
		code, body := postTo(t, s, "/v1/chat/completions", fmt.Sprintf(chatToolsBody, "relay/gpt-6.1-sol"))
		if got := up.asked(); code != 400 || !strings.Contains(body, "Function tools with reasoning_effort") || !slices.Equal(got, want) {
			t.Fatalf("chat request %d: %d %s, asked %v", i+1, code, body, got)
		}
	}
}

func TestToolsEffortNeverChangedToNone(t *testing.T) {
	fresh(t)
	up := &toolsEffortChat{okEffort: "none", noneOK: true, model: "gpt-6-astra"}
	toolsEffortOn(t, "relay", "gpt-6-astra", up)
	s := New()
	for i, effort := range []string{"xhigh", "high", "high"} {
		code, body := postTo(t, s, "/v1/responses", codexToolsAt("relay/gpt-6-astra", effort))
		if got := up.asked(); code != 400 || !strings.Contains(body, "Function tools with reasoning_effort") || !slices.Equal(got, []string{effort}) {
			t.Fatalf("request %d: %d %s, asked %v", i+1, code, body, got)
		}
	}

	plain := &toolsEffortChat{okEffort: "never", model: "gpt-6.1-sol"}
	toolsEffortOn(t, "plain", "gpt-6.1-sol", plain)
	for i := 0; i < 2; i++ {
		code, body := postTo(t, s, "/v1/chat/completions", `{"model":"plain/gpt-6.1-sol","stream":true,"reasoning_effort":"xhigh","messages":[{"role":"user","content":"hi"}]}`)
		if got := plain.asked(); code != 200 || !slices.Equal(got, []string{"xhigh"}) {
			t.Fatalf("plain %d: %d %s, asked %v", i+1, code, body, got)
		}
	}
}

func TestGroupReturnsToolsRefusedOnChat(t *testing.T) {
	fresh(t)
	relay := &toolsEffortChat{okEffort: "never", model: "gpt-6.1-sol"}
	other := &toolsEffortChat{serves: true}
	toolsEffortOn(t, "relay", "gpt-6.1-sol", relay)
	toolsEffortOn(t, "other", "gpt-6.1-sol", other)
	orderedTestGroup(t, "gpt-6.1-sol", "relay/gpt-6.1-sol", "other/gpt-6.1-sol")
	s := New()
	for i, effort := range []string{"xhigh", "high", "high"} {
		code, body := postTo(t, s, "/v1/responses", codexToolsAt("auto/gpt-6.1-sol", effort))
		if got := relay.asked(); code != 400 || !strings.Contains(body, "Function tools with reasoning_effort") || !slices.Equal(got, []string{effort}) {
			t.Fatalf("request %d: %d %s, relay asked %v", i+1, code, body, got)
		}
		if got := other.asked(); len(got) != 0 {
			t.Fatalf("request %d: other asked %v", i+1, got)
		}
		r := s.trace.routes[len(s.trace.routes)-1]
		if len(r.Tries) != 1 || r.Tries[0].Status != 400 || r.Tries[0].Fail != failOther || r.Tries[0].Rest != nil {
			t.Fatalf("request %d: tries %+v", i+1, r.Tries)
		}
	}
	tools := []byte(`{"error":{"message":"Function tools with reasoning_effort are not supported for gpt-6.1-sol in /v1/chat/completions. To use function tools, use /v1/responses or set reasoning_effort to 'none'."}}`)
	checkErrorOutput(t, 400, tools)
}

func TestToolsConflictStaysOnChat(t *testing.T) {
	messages := `{"model":"%s","stream":true,"max_tokens":512,"tools":[{"name":"shell","input_schema":{"type":"object","properties":{}}}],"messages":[{"role":"user","content":"hi"}]}`
	for _, tc := range []struct{ name, path, body, effort string }{
		{"requested", "/v1/chat/completions", chatToolsBody, "high"},
		{"default", "/v1/chat/completions", strings.Replace(chatToolsBody, `"reasoning_effort":"high",`, "", 1), ""},
		{"translated", "/v1/messages", messages, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			up := &gptBedrock{responses: true, refusal: toolsConflictRefusal}
			srv := httptest.NewServer(up)
			t.Cleanup(srv.Close)
			base := srv.URL + "/openai/v1"
			if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: base, Responses: base, Models: []string{"gpt-6-luna"}}); err != nil {
				t.Fatal(err)
			}
			s := New()
			for i := range 2 {
				if code, reply := postTo(t, s, tc.path, fmt.Sprintf(tc.body, "relay/gpt-6-luna")); code != 400 || !strings.Contains(reply, "function tools conflict with the") {
					t.Fatalf("request %d: %d %s", i+1, code, reply)
				}
			}
			up.mu.Lock()
			defer up.mu.Unlock()
			var paths []string
			for _, c := range up.calls {
				paths = append(paths, strings.TrimPrefix(c.path, "/openai/v1"))
			}
			if want := []string{"/chat/completions", "/chat/completions"}; !slices.Equal(paths, want) {
				t.Fatalf("asked %v, want %v", paths, want)
			}
			got := up.calls[1].body
			tools, _ := got["tools"].([]any)
			if len(tools) != 1 || tools[0].(map[string]any)["function"].(map[string]any)["name"] != "shell" {
				t.Fatalf("lost the tools: %v", got["tools"])
			}
			if tc.effort != "" && got["reasoning_effort"] != tc.effort {
				t.Fatalf("lost the effort: %v", got["reasoning_effort"])
			}
		})
	}
}

func TestToolsConflictOnChatAlone(t *testing.T) {
	fresh(t)
	takes := &toolsEffortChat{okEffort: "none", noneOK: true, model: "gpt-6-astra", newWords: true}
	never := &toolsEffortChat{okEffort: "never", model: "gpt-6.1-sol", newWords: true}
	other := &toolsEffortChat{serves: true}
	toolsEffortOn(t, "takes", "gpt-6-astra", takes)
	toolsEffortOn(t, "never", "gpt-6.1-sol", never)
	toolsEffortOn(t, "other", "gpt-6.1-sol", other)
	orderedTestGroup(t, "gpt-6.1-sol", "never/gpt-6.1-sol", "other/gpt-6.1-sol")
	s := New()
	for _, tt := range []struct {
		path, ask string
		relay     *toolsEffortChat
	}{
		{"/v1/responses", codexToolsAt("takes/gpt-6-astra", "high"), takes},
		{"/v1/chat/completions", fmt.Sprintf(chatToolsBody, "takes/gpt-6-astra"), takes},
		{"/v1/responses", codexToolsAt("never/gpt-6.1-sol", "high"), never},
		{"/v1/responses", codexToolsAt("auto/gpt-6.1-sol", "high"), never},
	} {
		code, body := postTo(t, s, tt.path, tt.ask)
		if got := tt.relay.asked(); code != 400 || !strings.Contains(body, "function tools conflict") || !slices.Equal(got, []string{"high"}) || len(other.asked()) != 0 {
			t.Fatalf("%s: %d %s, asked %v", tt.ask, code, body, got)
		}
		r := s.trace.routes[len(s.trace.routes)-1]
		if len(r.Tries) != 1 || r.Tries[0].Status != 400 || r.Tries[0].Rest != nil {
			t.Fatalf("tries %+v", r.Tries)
		}
	}
}
