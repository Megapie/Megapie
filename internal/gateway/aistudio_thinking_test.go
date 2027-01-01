package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// AI Studio's Gemini thinks silently unless asked for its thoughts: Claude
// Desktop waited 20 s for the first word of 你好. A client asking to see the
// model think has them asked for, at its effort, instead of reasoning_effort
// (which Google won't take with them); one that turned thinking off gets the
// least Gemini thinks; other hosts are asked as before.
func TestAIStudioThinking(t *testing.T) {
	type want struct {
		effort string // reasoning_effort, "" for none
		config string // extra_body.google.thinking_config as JSON, "" for none
	}
	for _, c := range []struct {
		name, host, model string
		req               Request
		want              want
	}{
		{"high", aiStudioHost, "gemini-3.8-flash", Request{GeminiCompat: true, Thinking: true, Effort: "high"}, want{"", `{"include_thoughts":true,"thinking_level":"high"}`}},
		{"xhigh", aiStudioHost, "gemini-3.8-flash", Request{GeminiCompat: true, Thinking: true, Effort: "xhigh"}, want{"", `{"include_thoughts":true,"thinking_level":"high"}`}},
		{"max", aiStudioHost, "gemini-3.8-flash", Request{GeminiCompat: true, Thinking: true, Effort: "max"}, want{"", `{"include_thoughts":true,"thinking_level":"high"}`}},
		{"gemini 4 xhigh", aiStudioHost, "gemini-4-neon", Request{GeminiCompat: true, Thinking: true, Effort: "xhigh"}, want{"", `{"include_thoughts":true,"thinking_level":"xhigh"}`}},
		{"gemini 4 hydrogen xhigh", aiStudioHost, "gemini-4-hydrogen", Request{GeminiCompat: true, Thinking: true, Effort: "xhigh"}, want{"", `{"include_thoughts":true,"thinking_level":"xhigh"}`}},
		{"gemini 4 prefixed xhigh", aiStudioHost, "google/gemini-4-neon", Request{GeminiCompat: true, Thinking: true, Effort: "xhigh"}, want{"", `{"include_thoughts":true,"thinking_level":"xhigh"}`}},
		{"gemini 4 max", aiStudioHost, "gemini-4-neon", Request{GeminiCompat: true, Thinking: true, Effort: "max"}, want{"", `{"include_thoughts":true,"thinking_level":"xhigh"}`}},
		{"low", aiStudioHost, "gemini-3.1-pro", Request{GeminiCompat: true, Thinking: true, Effort: "low"}, want{"", `{"include_thoughts":true,"thinking_level":"low"}`}},
		{"2.5 budget", aiStudioHost, "gemini-2.5-flash", Request{GeminiCompat: true, Thinking: true, Effort: "medium"}, want{"", `{"include_thoughts":true,"thinking_budget":8192}`}},
		{"2.5 xhigh budget", aiStudioHost, "gemini-2.5-flash", Request{GeminiCompat: true, Thinking: true, Effort: "xhigh"}, want{"", `{"include_thoughts":true,"thinking_budget":24576}`}},
		{"no effort", aiStudioHost, "gemini-3.8-flash", Request{GeminiCompat: true, Thinking: true}, want{"", `{"include_thoughts":true}`}},
		{"off", aiStudioHost, "gemini-3.8-flash", Request{GeminiCompat: true, ThinkOff: true}, want{"minimal", ""}},
		{"off at its lowest", aiStudioHost, "gemini-3.8-flash", Request{GeminiCompat: true, ThinkOff: true, OffLevel: "low"}, want{"low", ""}},
		{"effort unasked to show", aiStudioHost, "gemini-3.8-flash", Request{GeminiCompat: true, Effort: "medium"}, want{"medium", ""}},
		{"other host", "api.deepseek.com", "deepseek-chat", Request{Thinking: true, Effort: "high"}, want{"high", ""}},
		{"other host off", "api.deepseek.com", "deepseek-chat", Request{ThinkOff: true}, want{"", ""}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := c.req
			r.Messages = []Message{{Role: "user", Parts: []Part{{Kind: Text, Text: "你好"}}}}
			var out struct {
				Effort string `json:"reasoning_effort"`
				Extra  struct {
					Google struct {
						Config json.RawMessage `json:"thinking_config"`
					} `json:"google"`
				} `json:"extra_body"`
			}
			if err := json.Unmarshal(buildChat(&r, c.model, c.host, false), &out); err != nil {
				t.Fatal(err)
			}
			if out.Effort != c.want.effort {
				t.Errorf("reasoning_effort = %q, want %q", out.Effort, c.want.effort)
			}
			if got := string(out.Extra.Google.Config); got != c.want.config {
				t.Errorf("thinking_config = %s, want %s", got, c.want.config)
			}
		})
	}
}

// Asked for its thoughts, Gemini's OpenAI-compatible API may give them in
// the text as a leading <thought>…</thought>, the tags split anywhere across
// chunks: they are thinking, the rest the answer. Text that only looks like
// a tag's start, or has one later, is the answer as it came.
func TestChatThoughtTags(t *testing.T) {
	run := func(parts ...string) (think, text string, order []EventKind) {
		var d chatDecoder
		for i, p := range parts {
			delta := map[string]any{"content": p}
			ch := map[string]any{"index": 0, "delta": delta}
			if i == len(parts)-1 {
				ch["finish_reason"] = "stop"
			}
			b, _ := json.Marshal(map[string]any{"id": "x", "choices": []any{ch}})
			d.decode(string(b), func(ev Event) {
				switch ev.Kind {
				case KThink:
					think += ev.Text
				case KText:
					text += ev.Text
				default:
					return
				}
				if len(order) == 0 || order[len(order)-1] != ev.Kind {
					order = append(order, ev.Kind)
				}
			})
		}
		return
	}
	for _, c := range []struct {
		name        string
		parts       []string
		think, text string
	}{
		{"whole", []string{"<thought>Greeting.</thought>Hello"}, "Greeting.", "Hello"},
		{"<thinking> whole", []string{"<thinking>Let me think</thinking>Hi"}, "Let me think", "Hi"},
		{"<thinking> split tags", []string{"<thin", "king>Let me", " think</thin", "king>Hi"}, "Let me think", "Hi"},
		{"<thinking> the open tag a chunk alone", []string{"<thinking>", "Let me think", "</thinking>", "Hi"}, "Let me think", "Hi"},
		{"<thinking> never closed", []string{"<thinking>half", " a thought</thi"}, "half a thought</thi", ""},
		{"split tags", []string{"<tho", "ught>Let me", " think</tho", "ught>\n\nHello", " there"}, "Let me think", "Hello there"},
		{"one byte a chunk", strings.Split("<thought>ab</thought>cd", ""), "ab", "cd"},
		{"leading newline", []string{"\n", "<thought>x</thought>", "y"}, "x", "y"},
		{"not a thought", []string{"<b>bold</b>"}, "", "<b>bold</b>"},
		{"a lone <", []string{"<"}, "", "<"},
		{"a tag later", []string{"Hi ", "<thought>no</thought>"}, "", "Hi <thought>no</thought>"},
		{"never closed", []string{"<thought>half", " a thought</th"}, "half a thought</th", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			think, text, order := run(c.parts...)
			if think != c.think || text != c.text {
				t.Errorf("think %q text %q, want %q %q", think, text, c.think, c.text)
			}
			if c.think != "" && c.text != "" && (len(order) != 2 || order[0] != KThink) {
				t.Errorf("order %v, want thinking then text", order)
			}
		})
	}
}

// Claude Desktop sees the thoughts as a thinking block ahead of the answer,
// the first of them the moment it comes.
func TestChatThoughtTagsToAnthropic(t *testing.T) {
	rec := httptest.NewRecorder()
	enc := encoder("anthropic", newSSEWriter(rec), &Request{Model: "m"})
	var d chatDecoder
	for _, c := range []string{
		`{"id":"x","choices":[{"index":0,"delta":{"role":"assistant","content":"<thought>Greeting"}}]}`,
		`{"id":"x","choices":[{"index":0,"delta":{"content":" the user.</thought>你好！"}}]}`,
		`{"id":"x","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
	} {
		d.decode(c, enc.event)
		if strings.Contains(c, "<thought>Greeting") && !strings.Contains(rec.Body.String(), `"thinking_delta"`) {
			t.Fatalf("the first thought not sent at once:\n%s", rec.Body.String())
		}
	}
	enc.finish()
	body := rec.Body.String()
	th, tx := strings.Index(body, `"type":"thinking"`), strings.Index(body, `"type":"text"`)
	if th < 0 || tx < 0 || th > tx {
		t.Fatalf("want a thinking block then a text block:\n%s", body)
	}
	if strings.Contains(body, "<thought>") || strings.Contains(body, "</thought>") {
		t.Fatalf("tags left in the reply:\n%s", body)
	}
}

// Gemini's OpenAI-compatible API is AI Studio's own, or a Gemini model
// behind a proxy on this machine or the LAN (X @saoyan25's local proxy in
// front of AI Studio: no thoughts came); a relay elsewhere, or another
// model locally, is not taken for it.
func TestGeminiCompat(t *testing.T) {
	for _, c := range []struct {
		host, model string
		want        bool
	}{
		{aiStudioHost, "gemini-3.8-flash", true},
		{aiStudioHost, "gemma-4", true},
		{"127.0.0.1:8045", "gemini-3.8-flash", true},
		{"localhost:3000", "models/Gemini-3.1-Pro", true},
		{"192.168.1.20:8080", "gemini-2.5-flash", true},
		{"[::1]:9000", "gemini-3.8-flash", true},
		{"mac-mini.local", "gemini-3.8-flash", true},
		{"127.0.0.1:11434", "qwen3", false},
		{"openrouter.ai", "google/gemini-3.8-flash", false},
		{"relay.example", "gemini-3.8-flash", false},
	} {
		if got := geminiCompat(c.host, c.model); got != c.want {
			t.Errorf("geminiCompat(%q, %q) = %v, want %v", c.host, c.model, got, c.want)
		}
	}
}

func TestGeminiThoughtsThroughLocalProxy(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		name := "passed on"
		if refuse {
			name = "refused"
		}
		t.Run(name, func(t *testing.T) {
			fresh(t)
			var bodies []map[string]any
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var b map[string]any
				json.NewDecoder(r.Body).Decode(&b)
				bodies = append(bodies, b)
				if _, ok := b["extra_body"]; ok && refuse {
					w.WriteHeader(400)
					io.WriteString(w, `{"error":{"message":"Invalid JSON payload received. Unknown name \"extra_body\": Cannot find field.","code":400}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				content := "<thought>The user says hi.</thought>你好！"
				if _, ok := b["extra_body"]; !ok {
					content = "你好！"
				}
				for _, c := range []string{
					`{"id":"x","model":"gemini-3.8-flash","choices":[{"index":0,"delta":{"role":"assistant","content":` + strconv.Quote(content) + `}}]}`,
					`{"id":"x","model":"gemini-3.8-flash","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`,
				} {
					io.WriteString(w, "data: "+c+"\n\n")
				}
				io.WriteString(w, "data: [DONE]\n\n")
			}))
			t.Cleanup(up.Close)
			p := provider.Provider{ID: "ai-studio", Name: "AI Studio", Key: "k", Models: []string{"gemini-3.8-flash"}, Chat: up.URL}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			s := New()
			ask := func() string {
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"ai-studio/gemini-3.8-flash","max_tokens":32000,"stream":true,
					"thinking":{"type":"adaptive"},"output_config":{"effort":"high"},"messages":[{"role":"user","content":"你好"}]}`))
				s.Handler().ServeHTTP(rec, req)
				if refuse {
					checkReply(t, rec.Code, rec.Body.String(), 400, "extra_body")
				} else {
					checkReply(t, rec.Code, rec.Body.String(), 200, "你好！")
				}
				return rec.Body.String()
			}
			out := ask()
			first := bodies[0]
			tc, _ := first["extra_body"].(map[string]any)["google"].(map[string]any)["thinking_config"].(map[string]any)
			if tc["include_thoughts"] != true || tc["thinking_level"] != "high" || first["reasoning_effort"] != nil {
				t.Fatalf("first request asked %v, reasoning_effort %v", first["extra_body"], first["reasoning_effort"])
			}
			if !refuse {
				if len(bodies) != 1 || !strings.Contains(out, `"thinking_delta"`) || !strings.Contains(out, "The user says hi.") || strings.Contains(out, "<thought>") {
					t.Fatalf("%d requests; reply:\n%s", len(bodies), out)
				}
				return
			}
			if len(bodies) != 1 {
				t.Fatalf("refused turn sent %d requests", len(bodies))
			}
			ask()
			if len(bodies) != 2 || geminiLevel(bodies[1]) != "high" || geminiThinkingConfig(bodies[1])["include_thoughts"] != true {
				t.Fatalf("subsequent turn: %v", bodies)
			}
		})
	}
}

// aiStudioRefusal is AI Studio's 400 for a thinking level the model hasn't.
// The status and message are the literal bytes of its 400 for minimal on
// gemini-3.8-flash, captured 2026-10-06 at its OpenAI-compatible API; the
// capture kept only those two, so the envelope around them is Vertex AI's
// (vertexRefusal), and other levels are assumed to be refused in the same
// words.
func aiStudioRefusal(level string) string {
	return `[{"error":{"code":400,"message":"Thinking level ` + strings.ToUpper(level) + ` is not supported for this model. Please retry with other thinking level.","status":"INVALID_ARGUMENT"}}]`
}

// vertexRefusal is Vertex AI's 400 for minimal on gemini-3.8-flash, at its
// OpenAI-compatible API, as captured 2026-10-06.
const vertexRefusal = `[{
  "error": {
    "code": 400,
    "message": "Thinking level is unsupported: THINKING_LEVEL_MINIMAL",
    "status": "INVALID_ARGUMENT"
  }
}
]
`

// geminiThinkingConfig is the extra_body.google.thinking_config a Chat
// request carries, or nil.
func geminiThinkingConfig(b map[string]any) map[string]any {
	extra, _ := b["extra_body"].(map[string]any)
	google, _ := extra["google"].(map[string]any)
	tc, _ := google["thinking_config"].(map[string]any)
	return tc
}

// geminiLevel is the thinking level a Chat request asks Gemini for, in
// thinking_config or as reasoning_effort.
func geminiLevel(b map[string]any) string {
	if l, ok := geminiThinkingConfig(b)["thinking_level"].(string); ok {
		return l
	}
	l, _ := b["reasoning_effort"].(string)
	return l
}

// geminiUpstream stands for Gemini's OpenAI-compatible API, as provider
// ai-studio serving models. A request refusal gives a 400 for, by its model
// and the level it asks, is answered with it; any other with 你好！, after a
// thought where the thoughts are asked for. It returns the requests sent to
// it so far.
func geminiUpstream(t *testing.T, models []string, refusal func(model, level string) string) func() []map[string]any {
	t.Helper()
	var mu sync.Mutex
	var bodies []map[string]any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		model, _ := b["model"].(string)
		if no := refusal(model, geminiLevel(b)); no != "" {
			w.Header().Set("Content-Type", "application/json; charset=UTF-8")
			w.WriteHeader(400)
			io.WriteString(w, no)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		content := "你好！"
		if geminiThinkingConfig(b)["include_thoughts"] == true {
			content = "<thought>The user says hi.</thought>你好！"
		}
		for _, c := range []string{
			`{"id":"x","model":` + strconv.Quote(model) + `,"choices":[{"index":0,"delta":{"role":"assistant","content":` + strconv.Quote(content) + `}}]}`,
			`{"id":"x","model":` + strconv.Quote(model) + `,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`,
		} {
			io.WriteString(w, "data: "+c+"\n\n")
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "ai-studio", Name: "AI Studio", Key: "k", Models: models, Chat: up.URL}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return func() []map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(bodies)
	}
}

// how Claude Code turns reasoning off, and asks to see it at high
const geminiOff, geminiThink = `"thinking":{"type":"disabled"}`, `"thinking":{"type":"adaptive"},"output_config":{"effort":"high"}`

// askGemini is Claude Code saying 你好 to provider ai-studio's model, with
// the thinking given.
func askGemini(s *Server, model, thinking string) (int, string) {
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"ai-studio/`+model+`","max_tokens":32000,"stream":true,
		`+thinking+`,"messages":[{"role":"user","content":"你好"}]}`)))
	return rec.Code, rec.Body.String()
}

func TestGeminiThinkingOffAtItsLowest(t *testing.T) {
	for _, c := range []struct {
		name, refusal string
		known         bool
	}{
		{"levels known", aiStudioRefusal("minimal"), true},
		{"AI Studio, levels not known", aiStudioRefusal("minimal"), false},
		{"Vertex AI, levels not known", vertexRefusal, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			sent := geminiUpstream(t, []string{"gemini-3.8-flash"}, func(_, level string) string {
				if level == "minimal" {
					return c.refusal
				}
				return ""
			})
			if c.known {
				if err := provider.SetModelEfforts("ai-studio/gemini-3.8-flash", []string{"low", "medium", "high"}); err != nil {
					t.Fatal(err)
				}
			}
			s := New()
			level := "minimal"
			if c.known {
				level = "low"
			}
			ask := func(thinking string) string {
				code, out := askGemini(s, "gemini-3.8-flash", thinking)
				if thinking == geminiOff && !c.known {
					checkReply(t, code, out, 400, "MINIMAL")
				} else {
					checkReply(t, code, out, 200, "你好！")
				}
				return out
			}
			ask(geminiOff)
			var efforts []any
			for _, b := range sent() {
				if b["extra_body"] != nil {
					t.Fatalf("reasoning off asked for the thoughts: %v", b)
				}
				efforts = append(efforts, b["reasoning_effort"])
			}
			if !slices.Equal(efforts, []any{level}) {
				t.Fatalf("reasoning off went at %v", efforts)
			}
			n := len(efforts)
			out := ask(geminiThink)
			bodies := sent()
			last := bodies[len(bodies)-1]
			if tc := geminiThinkingConfig(last); len(bodies) != n+1 || tc["include_thoughts"] != true || tc["thinking_level"] != "high" || last["reasoning_effort"] != nil {
				t.Fatalf("the next turn, thinking, was sent %v (%d requests)", last, len(bodies)-n)
			}
			if !strings.Contains(out, `"thinking_delta"`) || !strings.Contains(out, "The user says hi.") {
				t.Fatalf("no thoughts in the reply:\n%s", out)
			}
			ask(geminiOff)
			if bodies := sent(); len(bodies) != n+2 || bodies[len(bodies)-1]["reasoning_effort"] != level {
				t.Fatalf("reasoning off again went at %v (%d requests)", bodies[len(bodies)-1]["reasoning_effort"], len(bodies)-n-1)
			}
		})
	}
}

// Asked for Gemini's thoughts, Vertex AI's OpenAI-compatible API gives each
// of them in its own chunk, marked in the delta's extra_content rather than
// with AI Studio's <thought> tags: these are its bytes, through a proxy on
// this machine. The thoughts are a thinking block, the rest the answer.
func TestGeminiThoughtsMarkedInExtraContent(t *testing.T) {
	fresh(t)
	sse, err := os.ReadFile("testdata/vertex_openai_thoughts.sse")
	if err != nil {
		t.Fatal(err)
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Write(sse)
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "vertex-proxy", Name: "Vertex proxy", Key: "k", Models: []string{"gemini-3.8-flash"}, Chat: up.URL}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"vertex-proxy/gemini-3.8-flash","max_tokens":32000,"stream":true,
		"thinking":{"type":"adaptive"},"output_config":{"effort":"high"},"messages":[{"role":"user","content":"你好"}]}`))
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	var think, text string
	var blocks []string
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		var ev struct {
			Type         string `json:"type"`
			ContentBlock struct {
				Type string `json:"type"`
			} `json:"content_block"`
			Delta struct {
				Thinking string `json:"thinking"`
				Text     string `json:"text"`
			} `json:"delta"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &ev) != nil {
			continue
		}
		if ev.Type == "content_block_start" {
			blocks = append(blocks, ev.ContentBlock.Type)
		}
		think += ev.Delta.Thinking
		text += ev.Delta.Text
	}
	if !strings.HasPrefix(think, "**Acknowledging Greeting**") || text != "你好！很高兴与你交流。请问有什么我可以帮你的吗？" {
		t.Fatalf("thinking %q, text %q", think, text)
	}
	if len(blocks) != 2 || blocks[0] != "thinking" || blocks[1] != "text" {
		t.Fatalf("blocks %v, want thinking then text", blocks)
	}
}

func TestGeminiThinkingLevelRefused(t *testing.T) {
	t.Run("medium", func(t *testing.T) {
		fresh(t)
		sent := geminiUpstream(t, []string{"gemini-3-pro-image-preview", "gemini-3.8-flash"}, func(model, level string) string {
			if model == "gemini-3-pro-image-preview" && level == "medium" {
				return aiStudioRefusal(level)
			}
			return ""
		})
		s := New()
		const medium = `"thinking":{"type":"adaptive"},"output_config":{"effort":"medium"}`
		for _, c := range []struct {
			model   string
			refused bool
		}{
			{"gemini-3-pro-image-preview", true},
			{"gemini-3-pro-image-preview", true},
			{"gemini-3.8-flash", false},
		} {
			n := len(sent())
			code, out := askGemini(s, c.model, medium)
			var levels []string
			for _, b := range sent()[n:] {
				if geminiThinkingConfig(b)["include_thoughts"] != true {
					t.Fatalf("%s: the thoughts weren't asked for: %v", c.model, b)
				}
				levels = append(levels, geminiLevel(b))
			}
			if c.refused {
				checkReply(t, code, out, 400, "MEDIUM")
			} else {
				checkReply(t, code, out, 200, "The user says hi.")
			}
			if !slices.Equal(levels, []string{"medium"}) {
				t.Fatalf("%s: %d at %v: %s", c.model, code, levels, out)
			}
		}
	})
	t.Run("lowest listed level", func(t *testing.T) {
		fresh(t)
		sent := geminiUpstream(t, []string{"gemini-3-pro-image-preview", "gemini-3.8-flash"}, func(model, level string) string {
			if model != "gemini-3-pro-image-preview" || level == "" {
				return ""
			}
			return aiStudioRefusal(level)
		})
		if err := provider.SetModelEfforts("ai-studio/gemini-3-pro-image-preview", []string{"low", "high"}); err != nil {
			t.Fatal(err)
		}
		s := New()
		code, out := askGemini(s, "gemini-3-pro-image-preview", geminiOff)
		var levels []string
		for _, b := range sent() {
			levels = append(levels, geminiLevel(b))
		}
		checkReply(t, code, out, 400, "LOW is not supported")
		if !slices.Equal(levels, []string{"low"}) {
			t.Fatalf("%d at %v: %s", code, levels, out)
		}
		if code, out := askGemini(s, "gemini-3.8-flash", geminiThink); code != 200 || !strings.Contains(out, "The user says hi.") {
			t.Fatalf("the provider's thoughts no longer asked for: %d %s", code, out)
		}
	})
}

func TestGeminiMinimalRefusedTwiceAtOnce(t *testing.T) {
	fresh(t)
	var minimal atomic.Int32
	second := make(chan struct{})
	sent := geminiUpstream(t, []string{"gemini-3.8-flash"}, func(_, level string) string {
		if level == "minimal" {
			switch minimal.Add(1) {
			case 1:
				select {
				case <-second:
				case <-time.After(5 * time.Second):
					t.Error("turns did not overlap")
				}
			case 2:
				close(second)
			}
			return aiStudioRefusal(level)
		}
		return ""
	})
	s := New()
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() {
			if code, out := askGemini(s, "gemini-3.8-flash", geminiOff); code != 400 || !strings.Contains(out, "MINIMAL") {
				t.Errorf("status %d: %s", code, out)
			}
		})
	}
	wg.Wait()
	var levels []string
	for _, b := range sent() {
		levels = append(levels, geminiLevel(b))
	}
	if !slices.Equal(levels, []string{"minimal", "minimal"}) {
		t.Fatalf("reasoning off went at %v", levels)
	}
	code, out := askGemini(s, "gemini-3.8-flash", geminiThink)
	bodies := sent()
	if last := bodies[len(bodies)-1]; code != 200 || len(bodies) != 3 || geminiThinkingConfig(last)["include_thoughts"] != true || !strings.Contains(out, "The user says hi.") {
		t.Fatalf("the next turn, thinking, was sent %v: %d %s", last, code, out)
	}
}

func TestPassthroughGeminiMinimalRefused(t *testing.T) {
	fresh(t)
	sent := geminiUpstream(t, []string{"gemini-3.8-flash", "gemini-3.5-flash", "gemini-3.7-flash"}, func(model, level string) string {
		if model != "gemini-3.5-flash" && level == "minimal" {
			return aiStudioRefusal(level)
		}
		return ""
	})
	s := New()
	for _, c := range []struct {
		model, effort string // effort "" is Claude Code turning reasoning off
		want          string
		refused       bool
	}{
		{"gemini-3.8-flash", "minimal", "minimal", true},
		{"gemini-3.8-flash", "minimal", "minimal", true},
		{"gemini-3.8-flash", "none", "none", false},
		{"gemini-3.8-flash", "", "minimal", true},
		{"gemini-3.5-flash", "minimal", "minimal", false},
		{"gemini-3.7-flash", "", "minimal", true},
		{"gemini-3.7-flash", "minimal", "minimal", true},
	} {
		n := len(sent())
		var code int
		var out string
		if c.effort == "" {
			code, out = askGemini(s, c.model, geminiOff)
		} else {
			code, out = postTo(t, s, "/v1/chat/completions", `{"model":"ai-studio/`+c.model+`","stream":true,"reasoning_effort":"`+c.effort+`","messages":[{"role":"user","content":"你好"}]}`)
		}
		var levels []string
		for _, b := range sent()[n:] {
			levels = append(levels, geminiLevel(b))
		}
		if c.refused {
			checkReply(t, code, out, 400, "MINIMAL")
		} else {
			checkReply(t, code, out, 200, "你好！")
		}
		if !slices.Equal(levels, []string{c.want}) {
			t.Fatalf("%s at %q: %d at %v: %s", c.model, c.effort, code, levels, out)
		}
	}
}

func TestGeminiGoogleFieldRefusedOnLocalRouter(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var bodies []map[string]any
	var returnGoogle400 atomic.Bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		bodies = append(bodies, b)
		mu.Unlock()
		model, _ := b["model"].(string)
		if model == "poe/gemini-4-hydrogen" && b["extra_body"] != nil {
			w.WriteHeader(400)
			io.WriteString(w, `[400]: This bot does not support these request fields: google`)
			return
		}
		if model == "ai-studio/gemini-3.8-flash" && returnGoogle400.Load() {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"code":400,"message":"Invalid argument. See https://ai.google.dev/gemini-api/docs","details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo"}]}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		content := "ok"
		if geminiThinkingConfig(b)["include_thoughts"] == true {
			content = "<thought>thinking</thought>ok"
		}
		for _, c := range []string{
			`{"id":"x","model":` + strconv.Quote(model) + `,"choices":[{"index":0,"delta":{"role":"assistant","content":` + strconv.Quote(content) + `}}]}`,
			`{"id":"x","model":` + strconv.Quote(model) + `,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`,
		} {
			io.WriteString(w, "data: "+c+"\n\n")
		}
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{
		ID:     "home-c",
		Name:   "OmniRoute",
		Key:    "k",
		Models: []string{"poe/gemini-4-hydrogen", "ai-studio/gemini-3.8-flash"},
		Chat:   up.URL,
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := New()
	askCodex := func(model string) (int, string) {
		return postTo(t, s, "/v1/responses", `{"model":"home-c/`+model+`","stream":true,"reasoning":{"effort":"xhigh","summary":"auto"},"input":[{"role":"user","content":"hi"}]}`)
	}

	for turn := 1; turn <= 2; turn++ {
		code, out := askCodex("poe/gemini-4-hydrogen")
		checkReply(t, code, out, 400, "does not support these request fields: google")
		mu.Lock()
		if len(bodies) != turn || geminiThinkingConfig(bodies[turn-1])["include_thoughts"] != true {
			t.Errorf("Poe turn %d: %v", turn, bodies)
		}
		mu.Unlock()
	}

	// Real Gemini model on the same router still gets extra_body.google.thinking_config.
	if code, out := askCodex("ai-studio/gemini-3.8-flash"); code != 200 || !strings.Contains(out, "thinking") {
		t.Fatalf("ai-studio turn 1: %d %s", code, out)
	}
	mu.Lock()
	if len(bodies) != 3 || geminiThinkingConfig(bodies[2])["include_thoughts"] != true {
		t.Fatalf("ai-studio turn 1 bodies (%d): last=%v", len(bodies), bodies)
	}
	mu.Unlock()

	// Unrelated Google 400 mentioning googleapis/google.dev does not disable thinking_config.
	returnGoogle400.Store(true)
	if code, _ := askCodex("ai-studio/gemini-3.8-flash"); code != 400 {
		t.Fatalf("ai-studio Google 400: got %d, want 400", code)
	}
	mu.Lock()
	if len(bodies) != 4 {
		t.Fatalf("Google 400 retried unexpectedly: %d requests", len(bodies))
	}
	mu.Unlock()

	returnGoogle400.Store(false)
	if code, out := askCodex("ai-studio/gemini-3.8-flash"); code != 200 || !strings.Contains(out, "thinking") {
		t.Fatalf("ai-studio after Google 400: %d %s", code, out)
	}
	mu.Lock()
	if len(bodies) != 5 || geminiThinkingConfig(bodies[4])["include_thoughts"] != true {
		t.Fatalf("ai-studio lost thinking_config after Google 400: %v", bodies[len(bodies)-1])
	}
	mu.Unlock()
}

func TestAIStudioGemini4XHigh(t *testing.T) {
	fresh(t)
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
	os.WriteFile(catalog.CachePath(), []byte(`{"google-vertex":{"models":{
	"gemini-4-neon":{"id":"gemini-4-neon","reasoning_options":[{"type":"effort","values":["low","medium","high","xhigh"]}]},
	"gemini-4-argon":{"id":"gemini-4-argon","reasoning_options":[{"type":"effort","values":["low","medium","high"]}]},
	"gemini-3.8-flash":{"id":"gemini-3.8-flash","reasoning_options":[{"type":"effort","values":["low","medium","high"]}]}}}}`), 0o644)
	catalog.Reset()
	t.Cleanup(catalog.Reset)

	var mu sync.Mutex
	var levels []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		json.NewDecoder(r.Body).Decode(&b)
		model, _ := b["model"].(string)
		lv := geminiLevel(b)
		mu.Lock()
		levels = append(levels, lv)
		mu.Unlock()
		if model == "gemini-4-refuses-xhigh" && lv == "xhigh" {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, aiStudioRefusal("xhigh"))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"id":"x","model":`+strconv.Quote(model)+`,"choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`+"\n\n")
		io.WriteString(w, "data: "+`{"id":"x","model":`+strconv.Quote(model)+`,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":3}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
	}))
	t.Cleanup(up.Close)

	if err := provider.Save(provider.Provider{
		ID:      "gc",
		Name:    "Gemini",
		Key:     "k",
		Catalog: "google-vertex",
		Chat:    up.URL + "/v1",
		Models:  []string{"gemini-4-neon", "gemini-4-argon", "gemini-3.8-flash", "gemini-4-refuses-xhigh"},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()
	ask := func(model, effort string) (int, []string) {
		mu.Lock()
		levels = nil
		mu.Unlock()
		code, out := postTo(t, s, "/v1/responses", `{"model":"gc/`+model+`","stream":true,"reasoning":{"effort":"`+effort+`","summary":"auto"},"input":[{"role":"user","content":"hi"}]}`)
		if model == "gemini-4-refuses-xhigh" {
			checkReply(t, code, out, 400, "XHIGH")
		} else {
			checkReply(t, code, out, 200, "response.completed")
		}
		mu.Lock()
		got := slices.Clone(levels)
		mu.Unlock()
		return code, got
	}

	// gemini-4-neon (catalog has xhigh): xhigh and max both go as xhigh.
	for _, effort := range []string{"xhigh", "max"} {
		_, got := ask("gemini-4-neon", effort)
		if !slices.Equal(got, []string{"xhigh"}) {
			t.Errorf("gemini-4-neon at %s: sent levels %v, want [xhigh]", effort, got)
		}
		loggedAt(t, s, "gemini-4-neon at "+effort, "xhigh")
	}

	// gemini-4-argon (catalog caps at high) and gemini-3.8-flash: stay at high.
	for _, model := range []string{"gemini-4-argon", "gemini-3.8-flash"} {
		_, got := ask(model, "xhigh")
		if !slices.Equal(got, []string{"high"}) {
			t.Errorf("%s at xhigh: sent levels %v, want [high]", model, got)
		}
		loggedAt(t, s, model+" at xhigh", "high")
	}

	for turn := 1; turn <= 2; turn++ {
		_, got := ask("gemini-4-refuses-xhigh", "xhigh")
		if !slices.Equal(got, []string{"xhigh"}) {
			t.Errorf("turn %d: sent levels %v", turn, got)
		}
		loggedAt(t, s, "gemini-4-refuses-xhigh", "xhigh")
	}
}
