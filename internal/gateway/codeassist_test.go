package gateway

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func buildCodeAssist(r *Request, model, agent string) []byte {
	p := provider.Provider{Account: &provider.Account{Agent: agent}}
	return buildCodeAssistSent(r, p.OwnModelID(model), agent, "")
}

func codeAssistRequest(t *testing.T) *Request {
	t.Helper()
	r, err := parseAnthropic([]byte(`{"model":"x","max_tokens":2000,"system":"be brief","stream":true,
		"thinking":{"type":"enabled","budget_tokens":4000},
		"tools":[{"name":"read","description":"read a file","input_schema":{"$schema":"http://json-schema.org/draft-07/schema#","type":"object",
			"properties":{"path":{"type":["string","null"],"format":"uri"},"mode":{"const":"r"},"opts":{"$ref":"#/$defs/Opts"},
			"n":{"anyOf":[{"type":"integer"},{"type":"null"}]}},"required":["path","gone"],"additionalProperties":false,
			"$defs":{"Opts":{"type":"object","properties":{"deep":{"type":"boolean","default":false}}}}}}],
		"messages":[
			{"role":"user","content":"read a"},
			{"role":"assistant","content":[{"type":"thinking","thinking":"hm","signature":"sig-from-claude"},
				{"type":"text","text":"ok"},{"type":"tool_use","id":"toolu_01:x","name":"read","input":{"path":"a"}}]},
			{"role":"user","content":[{"type":"tool_result","tool_use_id":"toolu_01:x","content":"A!"}]},
			{"role":"user","content":"and?"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestBuildCodeAssistForGemini(t *testing.T) {
	var env struct {
		Model   string         `json:"model"`
		Request map[string]any `json:"request"`
	}
	json.Unmarshal(buildCodeAssist(codeAssistRequest(t), "gemini-2.5-pro", "gemini"), &env)
	req := env.Request
	if env.Model != "gemini-2.5-pro" {
		t.Errorf("model %q", env.Model)
	}
	b, _ := json.Marshal(req)
	s := string(b)
	for _, want := range []string{
		`"systemInstruction":{"parts":[{"text":"be brief"}],"role":"user"}`,
		`"functionCall":{"args":{"path":"a"},"id":"toolu_01:x","name":"read"},"thoughtSignature":"skip_thought_signature_validator"`,
		`"functionResponse":{"id":"toolu_01:x","name":"read","response":{"output":"A!"}}`,
		`"parametersJsonSchema":{`,
		`"thinkingConfig":{"includeThoughts":true,"thinkingBudget":4096}`,
		`"maxOutputTokens":2000`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %s in\n%s", want, s)
		}
	}
	if strings.Contains(s, "sig-from-claude") || strings.Contains(s, `"hm"`) {
		t.Error("thinking was sent back")
	}
	// the tool result is a user turn, and the next question one of its own
	// after it: Gemini turns away the two in one (#1533)
	contents := req["contents"].([]any)
	if len(contents) != 4 {
		t.Fatalf("contents = %v", contents)
	}
	tools, asked := contents[2].(map[string]any), contents[3].(map[string]any)
	if tp := tools["parts"].([]any); tools["role"] != "user" || len(tp) != 1 || tp[0].(map[string]any)["functionResponse"] == nil {
		t.Errorf("the tool's turn = %v", tools)
	}
	if ap := asked["parts"].([]any); asked["role"] != "user" || len(ap) != 1 || ap[0].(map[string]any)["text"] != "and?" {
		t.Errorf("the question's turn = %v", asked)
	}
}

func TestCodeAssistDecoder(t *testing.T) {
	var got []Event
	d := &codeAssistDecoder{}
	for _, line := range []string{
		`{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"let me see","thought":true}]}}],"modelVersion":"gemini-2.5-pro","responseId":"r1"},"traceId":"t"}`,
		`{"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"Reading."}]}}],"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":3}}}`,
		`{"response":{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"read","args":{"path":"a"}},"thoughtSignature":"abc"}]},"finishReason":"STOP"}],
			"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":10,"thoughtsTokenCount":20,"cachedContentTokenCount":40}}}`,
	} {
		d.decode(line, func(ev Event) { got = append(got, ev) })
	}
	kinds := []EventKind{KStart, KThink, KText, KToolStart, KToolArgs, KStop, KUsage}
	if len(got) != len(kinds) {
		t.Fatalf("events = %+v", got)
	}
	for i, k := range kinds {
		if got[i].Kind != k {
			t.Fatalf("event %d = %+v, want kind %d", i, got[i], k)
		}
	}
	if got[0].Model != "gemini-2.5-pro" || got[3].Name != "read" || got[3].ID == "" || got[4].Text != `{"path":"a"}` {
		t.Errorf("events = %+v", got)
	}
	if got[5].Stop != "tool" {
		t.Errorf("stop = %q", got[5].Stop)
	}
	if u := got[6].Usage; u != (Usage{Input: 60, CacheRead: 40, Output: 30, Reasoning: 20}) {
		t.Errorf("usage = %+v", u)
	}

	var errs []Event
	(&codeAssistDecoder{}).decode(`{"error":{"code":429,"message":"quota"}}`, func(ev Event) { errs = append(errs, ev) })
	if len(errs) != 1 || errs[0].Kind != KError || errs[0].Text != "quota" {
		t.Errorf("error events = %+v", errs)
	}
}

// Code Assist is told the level a Gemini 3 model is asked at.
func TestCodeAssistLevel(t *testing.T) {
	r := codeAssistRequest(t)
	r.Thinking, r.Effort = false, "low"
	b := gjson.ParseBytes(buildCodeAssist(r, "gemini-3.7-flash", "gemini"))
	if b.Get("model").String() != "gemini-3.7-flash" || b.Get("request.generationConfig.thinkingConfig.thinkingLevel").String() != "low" {
		t.Errorf("sent %s", b.Raw)
	}
}

// Claude Code's auto mode classifier turns thinking off and is asked at the
// least level the model has (fitAutoModeClassifier, #250): minimal, on a
// Gemini 3 Flash models.dev gives minimal. Code Assist sends minimal only
// to a variant at minimal, as the id doesn't say which Flash serves it and
// 3.8 Flash has none, and sent the rest at high, the most: they go at low.
// An image model asked low, which fits to minimal (3.1 Flash Image has
// minimal and high), still goes at high.
func TestCodeAssistReasoningOffAtLow(t *testing.T) {
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	os.MkdirAll(filepath.Dir(catalog.CachePath()), 0o755)
	if err := os.WriteFile(catalog.CachePath(), []byte(`{"google":{"models":{
	  "gemini-3.5-flash":{"id":"gemini-3.5-flash","reasoning":true,"reasoning_options":[{"type":"effort","values":["minimal","low","medium","high"]}]},
	  "gemini-3.1-flash-lite":{"id":"gemini-3.1-flash-lite","reasoning":true,"reasoning_options":[{"type":"effort","values":["minimal","low","medium","high"]}]},
	  "gemini-3.1-flash-image":{"id":"gemini-3.1-flash-image","reasoning":true,"reasoning_options":[{"type":"effort","values":["minimal","high"]}]}}}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	// the level the request goes at, its effort fitted as forwardTranslated
	// fits it
	level := func(p provider.Provider, model string, r *Request) string {
		if r.Effort != "" {
			r.Effort = fitFor(p, model, r.Effort)
		}
		var env struct {
			Request struct {
				GenerationConfig struct {
					ThinkingConfig struct {
						ThinkingLevel string `json:"thinkingLevel"`
					} `json:"thinkingConfig"`
				} `json:"generationConfig"`
			} `json:"request"`
		}
		body, _ := codeAssistBody(p, r, model)
		json.Unmarshal(body, &env)
		return env.Request.GenerationConfig.ThinkingConfig.ThinkingLevel
	}
	for _, c := range []struct{ agent, model string }{{"gemini", "gemini-3.5-flash"}, {"gemini", "gemini-3.1-flash-lite"}} {
		p := provider.Provider{ID: c.agent, Account: &provider.Account{Agent: c.agent, User: "u"}}
		r, err := parseAnthropic([]byte(autoModeAsk(c.model)))
		if err != nil {
			t.Fatal(err)
		}
		fitAutoModeClassifier(p, c.model, r)
		if got := level(p, c.model, r); r.Effort != "minimal" || got != "low" {
			t.Errorf("the classifier on %s's %s: %q at %q, want minimal at low", c.agent, c.model, r.Effort, got)
		}
	}
	p := provider.Provider{ID: "gemini", Account: &provider.Account{Agent: "gemini", User: "u"}}
	r, err := parseChat([]byte(`{"model":"gemini-3.1-flash-image","stream":true,"reasoning_effort":"low","messages":[{"role":"user","content":"draw a cat"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := level(p, "gemini-3.1-flash-image", r); got != "high" {
		t.Errorf("gemini-3.1-flash-image asked low: at %q, want high", got)
	}
}

func TestCodeAssistTextCalls(t *testing.T) {
	chunk := func(parts string, finish string) string {
		f := ""
		if finish != "" {
			f = `,"finishReason":"` + finish + `"`
		}
		return `{"response":{"candidates":[{"content":{"role":"model","parts":[` + parts + `]}` + f + `}]}}`
	}
	text := func(s string) string { b, _ := json.Marshal(map[string]string{"text": s}); return string(b) }
	type call struct{ name, args string }
	for _, c := range []struct {
		name   string
		chunks []string
		text   string
		calls  []call
		stop   string
	}{
		{"whole", []string{chunk(text("Let's see what `shims/three.ts` imports!call:default_api:bash{command:cat /tmp/w/shims/three.ts}"), "STOP")},
			"Let's see what `shims/three.ts` imports!call:default_api:bash{command:cat /tmp/w/shims/three.ts}", nil, "stop"},
		{"cut up", []string{chunk(text("And lines 240-270:cal"), ""), chunk(text("l:default_api:ba"), ""),
			chunk(text(`sh{command:sed -n '241,275p' a.ts}`), ""), chunk(text(""), "STOP")},
			"And lines 240-270:call:default_api:bash{command:sed -n '241,275p' a.ts}", nil, "stop"},
		{"quoted", []string{chunk(text(`call:default_api:edit{path:<ctrl46>a.go<ctrl46>,new:<ctrl46>func f() {<ctrl46>,n:2}`), "STOP")},
			"call:default_api:edit{path:<ctrl46>a.go<ctrl46>,new:<ctrl46>func f() {<ctrl46>,n:2}", nil, "stop"},
		{"json", []string{chunk(text(`ok.call:default_api:read{"path":"a","limit":3}`), "STOP")},
			"ok.call:default_api:read{\"path\":\"a\",\"limit\":3}", nil, "stop"},
		{"named", []string{chunk(`{"functionCall":{"name":"default_api:bash","args":{"command":"ls"}}}`, "STOP")},
			"", []call{{"bash", `{"command":"ls"}`}}, "tool"},
		{"unfinished", []string{chunk(text("look call:default_api:bash{command:ls"), "MAX_TOKENS")},
			"look call:default_api:bash{command:ls", nil, "length"},
		{"not a call", []string{chunk(text("say call:default_api: or recall"), ""), chunk(text(" ca"), "STOP")},
			"say call:default_api: or recall ca", nil, "stop"},
	} {
		var col collector
		dec := (&codeAssistDecoder{}).decode
		for _, ch := range c.chunks {
			dec(ch, col.add)
		}
		res := col.finish()
		var got string
		var calls []call
		for _, p := range res.Parts {
			switch p.Kind {
			case Text:
				got += p.Text
			case ToolCall:
				calls = append(calls, call{p.Name, string(p.Args)})
			}
		}
		if got != c.text || res.Stop != c.stop || len(calls) != len(c.calls) {
			t.Errorf("%s: text %q, calls %v, stop %q; want %q, %v, %q", c.name, got, calls, res.Stop, c.text, c.calls, c.stop)
			continue
		}
		for i, cl := range calls {
			var a, b any
			json.Unmarshal([]byte(cl.args), &a)
			json.Unmarshal([]byte(c.calls[i].args), &b)
			if cl.name != c.calls[i].name || !reflect.DeepEqual(a, b) {
				t.Errorf("%s: call %v, want %v", c.name, cl, c.calls[i])
			}
		}
	}
}

// Two reads that each return a screenshot, as in @sinswing's report: on
// Antigravity's Claude the responses come first and the images after them,
// each told whose it is, or Google's Anthropic turn has an image between two
// tool_results ("tool_use ids were found without tool_result blocks
// immediately after"). Gemini keeps each image beside its response.
func TestCodeAssistToolImagesAfterEveryResponse(t *testing.T) {
	r, err := parseAnthropic([]byte(`{"model":"x","max_tokens":2000,
		"tools":[{"name":"Read","input_schema":{"type":"object","properties":{"file_path":{"type":"string"}}}}],
		"messages":[
			{"role":"user","content":"look at both"},
			{"role":"assistant","content":[
				{"type":"tool_use","id":"toolu_bdrk_01AvFfWkjBwUMB97S9vUMAR7","name":"Read","input":{"file_path":"a.png"}},
				{"type":"tool_use","id":"toolu_bdrk_01TJixAcopSp2JamBfnbfF4V","name":"Read","input":{"file_path":"b.png"}}]},
			{"role":"user","content":[
				{"type":"tool_result","tool_use_id":"toolu_bdrk_01AvFfWkjBwUMB97S9vUMAR7","content":[
					{"type":"text","text":"a.png"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QUFB"}}]},
				{"type":"tool_result","tool_use_id":"toolu_bdrk_01TJixAcopSp2JamBfnbfF4V","content":[
					{"type":"image","source":{"type":"base64","media_type":"image/png","data":"QkJC"}}]},
				{"type":"text","text":"which is bigger?"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	shape := func(model, agent string) []string {
		var env struct {
			Request struct {
				Contents []struct {
					Parts []map[string]json.RawMessage `json:"parts"`
				} `json:"contents"`
			} `json:"request"`
		}
		if err := json.Unmarshal(buildCodeAssist(r, model, agent), &env); err != nil {
			t.Fatal(err)
		}
		// every part after the model's last turn, "|" between two turns
		cs := env.Request.Contents
		var out []string
		var parts []map[string]json.RawMessage
		for _, c := range cs[2:] {
			if len(parts) > 0 {
				parts = append(parts, map[string]json.RawMessage{"turn": nil})
			}
			parts = append(parts, c.Parts...)
		}
		for _, p := range parts {
			if _, ok := p["turn"]; ok {
				out = append(out, "|")
				continue
			}
			switch {
			case p["functionResponse"] != nil:
				var fr struct{ ID string }
				json.Unmarshal(p["functionResponse"], &fr)
				out = append(out, "response "+fr.ID)
			case p["inlineData"] != nil:
				var d struct{ Data string }
				json.Unmarshal(p["inlineData"], &d)
				out = append(out, "image "+d.Data)
			case p["text"] != nil:
				var s string
				json.Unmarshal(p["text"], &s)
				out = append(out, s)
			}
		}
		return out
	}
	gem := []string{
		"response toolu_bdrk_01AvFfWkjBwUMB97S9vUMAR7", "image QUFB",
		"response toolu_bdrk_01TJixAcopSp2JamBfnbfF4V", "image QkJC",
		"|", "which is bigger?", // in a turn of its own (#1533)
	}
	if got := shape("gemini-3-flash", "gemini"); !reflect.DeepEqual(got, gem) {
		t.Errorf("Gemini:\n got %q\nwant %q", got, gem)
	}
}

func TestMalformedFunctionCallIsAnError(t *testing.T) {
	for _, reason := range []string{"MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL"} {
		const msg = "Malformed function call: call:default_api:bash{command:ls}"
		var col collector
		d := &codeAssistDecoder{}
		err := d.decode(`{"response":{"candidates":[{"content":{"role":"model"},"finishReason":"`+reason+`","finishMessage":"`+msg+`"}]}}`, col.add)
		if err != nil || !strings.Contains(col.err, msg) || len(col.finish().Parts) != 0 {
			t.Fatalf("%s: error %v %q, parts %v", reason, err, col.err, col.finish().Parts)
		}
	}
}
