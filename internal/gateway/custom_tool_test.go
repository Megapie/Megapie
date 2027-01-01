package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// deepSeekCustomRefusal is DeepSeek's Responses API turning Codex's exec
// away, the message as #2656's reporter got it from api.deepseek.com.
const deepSeekCustomRefusal = `{"error":{"message":"Unsupported custom tool: 'exec'. Only 'apply_patch' is supported.","type":"invalid_request_error","param":null,"code":null}}`

const vllmGrammarRefusal = `{"error":{"message":"Custom tools with a grammar format are not supported; only free-form text custom tools are accepted.","type":"invalid_request_error","param":"tools","code":null}}`

// customExecRequest is #2656's request: Codex's exec offered as a custom
// tool, nothing called yet.
const customExecRequest = `{"model":%q,"stream":%t,"input":[{"role":"user","content":"Return ok."}],` +
	`"tools":[{"type":"custom","name":"exec","description":"Execute source text.","format":{"type":"text"}}]}`

// customUpstream is a Responses API that, like DeepSeek's, takes no custom
// tool but apply_patch, or like vLLM's, refuses grammar custom tools.
// It calls exec when it is offered as a function.
type customUpstream struct {
	mu      sync.Mutex
	asked   []map[string]any
	paths   []string
	grammar bool
}

func (u *customUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var q map[string]any
	json.Unmarshal(b, &q)
	u.mu.Lock()
	u.asked = append(u.asked, q)
	u.paths = append(u.paths, r.URL.Path)
	u.mu.Unlock()
	tools, _ := q["tools"].([]any)
	for _, t := range tools {
		tm, _ := t.(map[string]any)
		format, _ := tm["format"].(map[string]any)
		if tm["type"] == "custom" && ((!u.grammar && tm["name"] != "apply_patch") || (u.grammar && format["type"] == "grammar")) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			if u.grammar {
				io.WriteString(w, vllmGrammarRefusal)
			} else {
				io.WriteString(w, deepSeekCustomRefusal)
			}
			return
		}
	}
	call := `{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec","arguments":"{\"input\":\"print(1)\"}","status":"completed"}`
	if q["stream"] == true {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","status":"in_progress","output":[]}}`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"function_call","id":"fc_1","call_id":"call_1","name":"exec","arguments":""}}`,
			`data: {"type":"response.function_call_arguments.delta","output_index":0,"item_id":"fc_1","delta":"{\"input\":\"print(1)\"}"}`,
			`data: {"type":"response.output_item.done","output_index":0,"item":`+call+`}`,
			`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[`+call+`],"usage":{"input_tokens":9,"output_tokens":3}}}`))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"r1","object":"response","status":"completed","output":[`+call+`],"usage":{"input_tokens":9,"output_tokens":3}}`)
}

func TestCustomToolRefusalPreservesFormat(t *testing.T) {
	for _, tt := range []struct {
		name    string
		stream  bool
		grammar bool
	}{
		{"text", false, false},
		{"text stream", true, false},
		{"grammar", false, true},
		{"grammar stream", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			stream := tt.stream
			request := customExecRequest
			if tt.grammar {
				request = strings.Replace(request, `"type":"text"`, `"type":"grammar","syntax":"lark","definition":"start: /.+/"`, 1)
			}
			fresh(t)
			noRests()
			t.Cleanup(noRests)
			refusing := &customUpstream{grammar: tt.grammar}
			ds := httptest.NewServer(refusing)
			t.Cleanup(ds.Close)
			var taking []map[string]any
			var mu sync.Mutex
			lax := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var q map[string]any
				json.Unmarshal(b, &q)
				mu.Lock()
				taking = append(taking, q)
				mu.Unlock()
				answer(w, r)
			}))
			t.Cleanup(lax.Close)
			for _, p := range []provider.Provider{
				// Chat and Responses both, as DeepSeek's preset has them
				{ID: "ds", Name: "DeepSeek", Key: "k", Models: []string{"deepseek-flash"}, Chat: ds.URL + "/v1", Responses: ds.URL + "/v1"},
				{ID: "lax", Name: "Lax", Key: "k", Models: []string{"m1"}, Responses: lax.URL + "/v1"},
			} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			s := New()
			ask := func(model string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(fmt.Sprintf(request, model, stream))))
				return rec
			}
			var rec *httptest.ResponseRecorder
			want := deepSeekCustomRefusal
			if tt.grammar {
				want = vllmGrammarRefusal
			}
			for turn := range 2 {
				rec = ask("ds/deepseek-flash")
				if rec.Code != 400 || rec.Body.String() != want || len(refusing.asked) != turn+1 || refusing.paths[turn] != "/v1/responses" {
					t.Fatalf("turn %d: %d %s via %v", turn+1, rec.Code, rec.Body, refusing.paths)
				}
				tool := refusing.asked[turn]["tools"].([]any)[0].(map[string]any)
				format := tool["format"].(map[string]any)
				if tool["type"] != "custom" || tool["name"] != "exec" || (!tt.grammar && format["type"] != "text") || tt.grammar && (format["type"] != "grammar" || format["syntax"] != "lark" || format["definition"] != "start: /.+/") {
					t.Errorf("turn %d changed custom tool: %v", turn+1, tool)
				}
			}

			// an upstream that takes them gets them as sent, the body not
			// read for them: it never turned them away (#8033)
			scans := customToolScans.Load()
			if rec = ask("lax/m1"); rec.Code != 200 || len(taking) != 1 {
				t.Fatalf("lax: %d, asked %d times", rec.Code, len(taking))
			}
			if n := customToolScans.Load() - scans; n != 0 {
				t.Fatalf("lax's body read %d times for custom tools it never turned away", n)
			}
			if tool, _ := taking[0]["tools"].([]any)[0].(map[string]any); tool["type"] != "custom" {
				t.Fatalf("lax offered %v", tool)
			}
		})
	}
}

func TestCustomToolRefusalInGroup(t *testing.T) {
	fresh(t)
	noRests()
	t.Cleanup(noRests)
	refusing := &customUpstream{}
	ds := httptest.NewServer(refusing)
	t.Cleanup(ds.Close)
	asked := 0
	next := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		answer(w, r)
	}))
	t.Cleanup(next.Close)
	for _, p := range []provider.Provider{
		{ID: "ds", Name: "DeepSeek", Key: "k", Models: []string{"deepseek-flash"}, Responses: ds.URL + "/v1"},
		{ID: "next", Name: "Next", Key: "k", Models: []string{"deepseek-flash"}, Responses: next.URL + "/v1"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "deepseek-flash", "ds/deepseek-flash", "next/deepseek-flash")
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(fmt.Sprintf(customExecRequest, "auto/deepseek-flash", false))))
	if rec.Code != 400 || rec.Body.String() != deepSeekCustomRefusal {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(refusing.asked) != 1 || asked != 0 {
		t.Fatalf("ds asked %d times, next %d", len(refusing.asked), asked)
	}
}

// beforeHasCustomTool is hasCustomTool as it was before #8033: the whole
// body decoded into a map[string]any.
func beforeHasCustomTool(body []byte) bool {
	if !bodyHas(body, `"custom"`) {
		return false
	}
	var m map[string]any
	if json.Unmarshal(body, &m) != nil {
		return false
	}
	if beforeCustomIn(m["tools"]) {
		return true
	}
	items, _ := m["input"].([]any)
	for _, it := range items {
		if im, _ := it.(map[string]any); im != nil && beforeCustomIn(im["tools"]) {
			return true
		}
	}
	return false
}

func beforeCustomIn(v any) bool {
	tools, _ := v.([]any)
	for _, t := range tools {
		tm, _ := t.(map[string]any)
		if tm == nil {
			continue
		}
		if tm["type"] == "custom" || tm["type"] == "namespace" && beforeCustomIn(tm["tools"]) {
			return true
		}
	}
	return false
}

// customToolBodies are bodies hasCustomTool must read as the decode did:
// custom tools where Codex puts them, "custom" where it means nothing, a
// type written with an escape, names given twice, and bodies that are
// not an object.
var customToolBodies = []string{
	`{"tools":[{"type":"custom","name":"apply_patch"}],"input":[]}`,
	`{"tools":[{"type":"function","name":"ls"},{"type":"custom","name":"exec"}]}`,
	`{"tools":[{"type":"namespace","name":"ns","tools":[{"type":"custom","name":"x"}]}],"input":[]}`,
	`{"tools":[{"type":"namespace","name":"a","tools":[{"type":"namespace","name":"b","tools":[{"type":"custom","name":"x"}]}]}]}`,
	`{"tools":[{"type":"namespace","name":"a","tools":[{"type":"function","name":"custom"}]}]}`,
	`{"tools":[{"type":"namespace","name":"a","tools":{"type":"custom"}}]}`,
	`{"tools":[],"input":[{"type":"additional_tools","tools":[{"type":"custom","name":"exec"}]}]}`,
	`{"input":[{"type":"tool_search_output","tools":[{"type":"namespace","tools":[{"type":"custom"}]}]}]}`,
	`{"input":[{"type":"message","content":[{"type":"input_text","text":"\"custom\""}],"tools":[{"type":"function"}]}]}`,
	`{"tools":[{"type":"function","name":"ls"}],"input":[{"type":"message","role":"user","content":"a \"custom\" string"}]}`,
	`{"tools":[{"type":"function","name":"custom"}],"input":[{"type":"message","meta":{"type":"custom"}}]}`,
	`{"tools":[{"type":"cust` + `\` + `u006fm","name":"custom"}]}`,
	`{"tools":[{"type":"cust` + `\` + `u006fm","name":"exec"}]}`,
	`{"tools":[{"t` + `\` + `u0079pe":"custom","name":"exec"}]}`,
	`{"t` + `\` + `u006fols":[{"type":"custom","name":"exec"}]}`,
	`{"tools":[{"type":"function","name":"custom"},{"type":"cust` + `\` + `u006fm","name":"exec"}]}`,
	`{"input":[{"type":"additional_tools","tools":[{"type":"namespace","tools":[{"type":"cust` + `\` + `u006fm"}]}]}],"note":"custom"}`,
	`{"tools":[{"type":"custom\u0000","name":"exec"}],"x":"\"custom\""}`,
	`{"tools":[{"type":"custom","type":"function"}]}`,
	`{"tools":[{"type":"function","type":"custom"}]}`,
	`{"tools":[{"type":"custom"}],"tools":[]}`,
	`{"tools":[],"tools":[{"type":"custom"}]}`,
	`{"input":[{"tools":[{"type":"custom"}]}],"input":{"tools":[{"type":"custom"}]}}`,
	`{"input":{"tools":[{"type":"custom"}]}}`,
	`{"input":"\"custom\"","tools":null}`,
	`{"input":null,"tools":[null,1,"custom",{"type":"custom"}]}`,
	`{"tools":{"type":"custom"}}`,
	`{"tools":[{"type":["custom"]}]}`,
	`[{"tools":[{"type":"custom"}]}]`,
	`null`,
	`"custom"`,
	``,
	`{"tools":[{"type":"custom"}]`,
	`{"tools":[{"type":"custom"}]} trailing`,
	`{"tools":[{"type":"custom",}]}`,
	"{\"tools\":[{\"type\":\"custom\",\"name\":\"\xff\"}]}",
	" \n{\"tools\" : [ { \"type\" : \"custom\" } ] }\n",
}

// hasCustomTool reads a body as the decode it replaces did, a truncated
// one at every length too (#8033).
func TestHasCustomToolSameAsBefore(t *testing.T) {
	long := []byte(`{"model":"gpt-6","input":[` + strings.Repeat(`{"type":"message","role":"user","content":"`+strings.Repeat("x", 4096)+`"},`, 12) +
		`{"type":"additional_tools","tools":[{"type":"namespace","tools":[{"type":"custom","name":"exec"}]}]}],"tools":[{"type":"function"}]}`)
	bodies := append([]string{string(long), string(long[:len(long)-1])}, customToolBodies...)
	for _, b := range bodies {
		for n := 0; n <= len(b); n++ {
			if n < len(b) && len(b) > 1024 && n%97 != 0 {
				continue
			}
			body := []byte(b[:n])
			if got, want := hasCustomTool(body), beforeHasCustomTool(body); got != want {
				t.Fatalf("%.300q (%d bytes): %v, before %v", body, len(body), got, want)
			}
		}
	}
	for _, c := range []struct {
		body string
		want bool
	}{
		{customToolBodies[2], true},
		{customToolBodies[3], true},
		{customToolBodies[6], true},
		{customToolBodies[9], false},
		{customToolBodies[11], true},
		{customToolBodies[12], false},
		{customToolBodies[15], true},
		{customToolBodies[16], true},
		{customToolBodies[19], true},
		{customToolBodies[20], false},
		{string(long), true},
	} {
		if got := hasCustomTool([]byte(c.body)); got != c.want {
			t.Errorf("%q: %v, want %v", c.body, got, c.want)
		}
	}
}

// BenchmarkHasCustomToolLarge is a ~21MB Codex turn of 35 screenshots,
// with a custom tool and without one, "custom" in a value only. (From
// Alchemilla1's #8033 branch.)
func BenchmarkHasCustomToolLarge(b *testing.B) {
	makeBody := func(customInTools bool) []byte {
		var sb strings.Builder
		if customInTools {
			sb.WriteString(`{"model":"gpt-6","tools":[{"type":"custom","name":"apply_patch"}],"input":[`)
		} else {
			sb.WriteString(`{"model":"gpt-6","tools":[{"type":"function","name":"ls"}],"input":[`)
		}
		chunk := strings.Repeat("x", 600*1024)
		for i := range 35 {
			if i > 0 {
				sb.WriteByte(',')
			}
			sb.WriteString(`{"type":"message","role":"user","content":[{"type":"input_image","image_url":"data:image/png;base64,`)
			sb.WriteString(chunk)
			sb.WriteString(`"}]}`)
		}
		sb.WriteString(`,{"type":"message","role":"user","meta":{"kind":"custom"},"content":"ok"}]}`)
		return []byte(sb.String())
	}
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"tool-present", true},
		{"value-only", false},
	} {
		body := makeBody(tc.want)
		for _, f := range []struct {
			name string
			f    func([]byte) bool
		}{{"now", hasCustomTool}, {"before", beforeHasCustomTool}} {
			b.Run(tc.name+"/"+f.name, func(b *testing.B) {
				b.SetBytes(int64(len(body)))
				b.ReportAllocs()
				for range b.N {
					if got := f.f(body); got != tc.want {
						b.Fatalf("got %v, want %v", got, tc.want)
					}
				}
			})
		}
	}
}
