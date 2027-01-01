package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// deepseekBodyCap is what DeepSeek's API answered a Codex user's long
// session with (celestial_eagle_99230 on Discord: "1017dp: 413 Request
// Entity Too Large: Failed to buffer the request body: length limit
// exceeded"): axum's text for a body past its byte limit, as text/plain.
// It is a cap on the request's bytes, which DeepSeek documents nowhere;
// its 1M-token window is not what was full.
const deepseekBodyCap = "Failed to buffer the request body: length limit exceeded"

// deepseekOverflow is DeepSeek's own 400 for a prompt past the model's
// window, OpenAI's words.
const deepseekOverflow = `{"error":{"message":"This model's maximum context length is 1048576 tokens. However, you requested 1100000 tokens (1100000 in the messages, 0 in the completion). Please reduce the length of the messages or completion.","type":"invalid_request_error","param":null,"code":"invalid_request_error"}}`

// capped is an upstream that refuses a body of more than most bytes with
// status and body (as ctype), and answers any other with a summary in its
// protocol's stream. Every body it is sent is kept.
type capped struct {
	proto  provider.Protocol
	most   int
	status int
	ctype  string
	body   string
	mu     sync.Mutex
	got    [][]byte
}

func (c *capped) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.got = append(c.got, b)
	c.mu.Unlock()
	if len(b) > c.most {
		w.Header().Set("Content-Type", c.ctype)
		w.WriteHeader(c.status)
		io.WriteString(w, c.body)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if c.proto == provider.Chat {
		io.WriteString(w, sse(
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","content":"SUMMARY"}}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":1}}`,
			`data: [DONE]`))
		return
	}
	io.WriteString(w, sse(
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"SUMMARY"}]}}`,
		`data: {"type":"response.completed","response":{"id":"resp_s","status":"completed","output":[]}}`))
}

func (c *capped) calls() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]byte(nil), c.got...)
}

// cappedOn saves provider "fake" (model m1) on c, as setup does.
func cappedOn(t *testing.T, c *capped) {
	t.Helper()
	noRests()
	t.Cleanup(noRests)
	// The hold before routing is not what these tests are about, and their
	// bodies are up to 42 MB: magpie's work on one before its first route
	// is ~0.6s, ~9s under -race on a loaded Mac, and past unroutedUnknown's
	// 30s on a loaded ubuntu runner under -race, which answered the
	// compaction 504 "held 30s without routing" (#5571). The hold's own
	// tests are in unrouted_test.go.
	unknownLimit(t, 10*time.Minute)
	unroutedLimits(t, unroutedShow, 10*time.Minute)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	up := httptest.NewServer(c)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "fake", Name: "1017dp", Key: "k", Models: []string{"m1"}}
	if c.proto == provider.Chat {
		p.Chat = up.URL + "/v1"
	} else {
		p.Responses = up.URL + "/v1"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

// bigCompaction is Codex's summary request (remote compaction v2: a
// /responses stream ending in compaction_trigger) of a session holding a
// pasted screenshot as base64 and a long tool output: well over the cap
// below, while the conversation as text is well under it.
func bigCompaction() string {
	img := strings.Repeat("iVBORw0KGgo", 60_000) // ~660KB of base64
	out := strings.Repeat("log line\\n", 40_000) // ~400KB of tool output
	return `{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"thread-ds","include":["reasoning.encrypted_content"],
  "input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"fix the login bug"},{"type":"input_image","image_url":"data:image/png;base64,` + img + `"}]},
  {"type":"function_call","call_id":"call_1","name":"shell","arguments":"{\"cmd\":\"cat build.log\"}"},
  {"type":"function_call_output","call_id":"call_1","output":"` + out + `"},
  {"type":"message","role":"assistant","content":[{"type":"output_text","text":"I fixed main.go"}]},
  {"type":"message","role":"user","content":[{"type":"input_text","text":"now add a test"}]},
  {"type":"compaction_trigger"}]}`
}

const cappedMost = 256 << 10

func TestCodexCompactTooLargePreservesOriginalRequest(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		for _, c := range []struct {
			name, ctype, body string
			status            int
		}{
			{"byte cap", "text/plain; charset=utf-8", deepseekBodyCap, 413},
			{"overflow", "application/json", deepseekOverflow, 400},
			{"input length 400", "application/json", `{"error":{"message":"Invalid request. Check the input length and parameters.","type":"invalid_request_error"}}`, 400},
			{"large ECONNRESET", "application/json", `{"error":{"message":"ECONNRESET: The socket connection was closed unexpectedly."}}`, 502},
		} {
			t.Run(string(proto)+" "+c.name, func(t *testing.T) {
				up := &capped{proto: proto, most: cappedMost, status: c.status, ctype: c.ctype, body: c.body}
				cappedOn(t, up)
				code, body := codexPost(t, bigCompaction())
				if code != c.status || body != c.body {
					t.Fatalf("compaction: %d %s", code, body)
				}
				calls := up.calls()
				if len(calls) != 1 || len(calls[0]) <= cappedMost {
					t.Fatalf("asked %d times", len(calls))
				}
				for _, want := range []string{"fix the login bug", "now add a test", "I fixed main.go"} {
					if !strings.Contains(string(calls[0]), want) {
						t.Errorf("request lacks %q", want)
					}
				}
			})
		}
	}
}

func TestCodexCompactTooLargeDoesNotReturnLocalSummary(t *testing.T) {
	up := &capped{proto: provider.Chat, most: 0, status: 413, ctype: "text/plain; charset=utf-8", body: deepseekBodyCap}
	cappedOn(t, up)
	code, body := codexPost(t, bigCompaction())
	if code != 413 || body != deepseekBodyCap || len(up.calls()) != 1 {
		t.Errorf("%d after %d calls: %s", code, len(up.calls()), body)
	}
}

func TestCodexCompactOtherRefusalStays(t *testing.T) {
	up := &capped{proto: provider.Chat, most: 0, status: 400, ctype: "application/json",
		body: `{"error":{"message":"Invalid tool schema","type":"invalid_request_error"}}`}
	cappedOn(t, up)
	code, body := codexPost(t, bigCompaction())
	if code != 400 || !strings.Contains(body, "Invalid tool schema") {
		t.Fatalf("%d %s", code, body)
	}
	for _, b := range up.calls() {
		if strings.Contains(string(b), "This is the conversation so far") {
			t.Fatalf("asked again as text: %.200s", b)
		}
	}
}

func TestCodexCompactConnectionFailures(t *testing.T) {
	t.Run("large ECONNRESET stays 502", func(t *testing.T) {
		up := &capped{proto: provider.Responses, most: 0, status: 502, ctype: "application/json",
			body: `{"error":{"message":"ECONNRESET: The socket connection was closed unexpectedly."}}`}
		cappedOn(t, up)
		code, body := codexPost(t, bigCompaction())
		if code != 502 || body != up.body || len(up.calls()) != 1 {
			t.Errorf("%d after %d calls: %s", code, len(up.calls()), body)
		}
	})
	t.Run("small ECONNRESET stays 502", func(t *testing.T) {
		up := &capped{proto: provider.Responses, most: 0, status: 502, ctype: "application/json",
			body: `{"error":{"message":"ECONNRESET: The socket connection was closed unexpectedly."}}`}
		cappedOn(t, up)
		small := `{"model":"fake/m1","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"short"}]},{"type":"compaction_trigger"}]}`
		code, body := codexPost(t, small)
		if code != 502 || body != up.body || len(up.calls()) != 1 {
			t.Fatalf("small ECONNRESET: %d %s", code, body)
		}
	})
	t.Run("large ECONNREFUSED stays 502", func(t *testing.T) {
		up := &capped{proto: provider.Responses, most: 0, status: 502, ctype: "application/json",
			body: `{"error":{"message":"dial tcp 127.0.0.1:1: connect: connection refused (ECONNREFUSED)"}}`}
		cappedOn(t, up)
		code, body := codexPost(t, bigCompaction())
		if code != 502 || body != up.body || len(up.calls()) != 1 {
			t.Fatalf("large ECONNREFUSED: %d %s", code, body)
		}
	})
}

func TestCodexCompactSessionTurnLimitIsReturned(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		t.Run(string(proto), func(t *testing.T) {
			up := &capped{proto: proto, status: http.StatusBadRequest, ctype: "application/json",
				body: `{"error":{"code":"session_turn_limit_exceeded","message":"This conversation has reached 105 model turns. Run /compact to continue with a summarized context, or /new to start a new session.","type":"invalid_request_error"}}`}
			cappedOn(t, up)
			code, body := codexPost(t, bigCompaction())
			if code != 400 || body != up.body {
				t.Fatalf("session turn limit: %d %s", code, body)
			}
			if calls := len(up.calls()); calls != 1 {
				t.Errorf("asked the capped upstream %d times, want 1", calls)
			}
		})
	}
}

func TestDeepSeekByteCapTurn(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Chat, provider.Responses} {
		t.Run(string(proto), func(t *testing.T) {
			fresh(t)
			up := &capped{proto: proto, most: 0, status: 413, ctype: "text/plain; charset=utf-8", body: deepseekBodyCap}
			cappedOn(t, up)
			code, headers, body := askCodexStream(t, New(), "fake/m1", codexUA)
			ctype := headers.Get("Content-Type")
			if code != 413 || ctype != up.ctype || body != deepseekBodyCap || len(up.calls()) != 1 {
				t.Fatalf("Codex: %d %s %s", code, ctype, body)
			}
			code, headers, body = askCodexStream(t, New(), "fake/m1", "opencode/1.4.0 ai-sdk/openai")
			ctype = headers.Get("Content-Type")
			if code != 413 || ctype != up.ctype || body != deepseekBodyCap || len(up.calls()) != 2 {
				t.Fatalf("OpenCode: %d %s %s", code, ctype, body)
			}
		})
	}
}
