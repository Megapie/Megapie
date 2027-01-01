package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// mimoSchemaRefusal is Xiaomi MiMo's Token Plan turning away a schema
// (klarkxy, #2126: Codex's memory_consolidation and thread_title). The
// message is the reporter's, word for word; the envelope around it is
// OpenAI's, which MiMo's API follows.
const mimoSchemaRefusal = `{"error":{"message":"text.format type 'json_schema' is not supported, only 'text' and 'json_object' are allowed.","type":"invalid_request_error","param":null,"code":"400"}}`

// mimoProbe is the request #2126 gives to reproduce it, with an
// instructions field as Codex sends one.
const mimoProbe = `{"model":"xiaomi/mimo-v2.6-flash","stream":true,"reasoning":{"effort":"low"},"instructions":"You are Codex.","input":"Return a JSON object whose ok field is true.","text":{"format":{"type":"json_schema","name":"compat_probe","strict":true,"schema":{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}}}}`

// formatRefuser answers as an upstream that takes no json_schema, and with
// object no json_object either: Responses, Chat and Anthropic Messages.
type formatRefuser struct {
	mu     sync.Mutex
	bodies []map[string]any
	object bool
}

func (v *formatRefuser) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var m map[string]any
	json.Unmarshal(b, &m)
	v.mu.Lock()
	v.bodies = append(v.bodies, m)
	v.mu.Unlock()
	var f map[string]any
	switch {
	case strings.HasSuffix(r.URL.Path, "/responses"):
		t, _ := m["text"].(map[string]any)
		f, _ = t["format"].(map[string]any)
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		f, _ = m["response_format"].(map[string]any)
	default:
		oc, _ := m["output_config"].(map[string]any)
		f, _ = oc["format"].(map[string]any)
	}
	if f != nil && (f["type"] == "json_schema" || v.object && f["type"] == "json_object") {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		if strings.HasSuffix(r.URL.Path, "/messages") {
			io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"output_config.format: Extra inputs are not permitted"}}`)
			return
		}
		if v.object {
			io.WriteString(w, `{"error":{"message":"This response_format type is unavailable now","type":"invalid_request_error","param":null,"code":"invalid_request_error"}}`)
			return
		}
		io.WriteString(w, mimoSchemaRefusal)
		return
	}
	text, _ := json.Marshal(`{"ok":true}`)
	w.Header().Set("Content-Type", "text/event-stream")
	switch {
	case strings.HasSuffix(r.URL.Path, "/responses"):
		io.WriteString(w, sse(`data: {"type":"response.output_text.delta","delta":`+string(text)+`}`,
			`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":`+string(text)+`}]}]}}`))
	case strings.HasSuffix(r.URL.Path, "/chat/completions"):
		io.WriteString(w, sse(`data: {"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{"role":"assistant","content":`+string(text)+`}}]}`,
			`data: {"id":"c1","object":"chat.completion.chunk","model":"m","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
			`data: [DONE]`))
	default:
		io.WriteString(w, sse(`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`,
			`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":`+string(text)+`}}`,
			`event: content_block_stop`+"\n"+`data: {"type":"content_block_stop","index":0}`,
			`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":5}}`,
			`event: message_stop`+"\n"+`data: {"type":"message_stop"}`))
	}
}

func (v *formatRefuser) all() []map[string]any {
	v.mu.Lock()
	defer v.mu.Unlock()
	return append([]map[string]any(nil), v.bodies...)
}

func TestPassthroughSchemaRefusalPreservesInstructions(t *testing.T) {
	for _, c := range []struct {
		name   string
		object bool // json_object turned away too
		want   string
	}{
		{"object taken", false, "text.format type 'json_schema' is not supported"},
		{"object refused too", true, "This response_format type is unavailable now"},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			up := &formatRefuser{object: c.object}
			srv := httptest.NewServer(up)
			t.Cleanup(srv.Close)
			if err := provider.Save(provider.Provider{ID: "xiaomi", Name: "Xiaomi MiMo", Preset: "xiaomi", Key: "tp-k", Models: []string{"mimo-v2.6-flash"}, Responses: srv.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			h := New().Handler()
			// the first turn as the reporter's probe, the second where Codex
			// sends its memory_consolidation
			for turn, path := range []string{"/v1/responses", CodexPath + "/responses"} {
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(mimoProbe)))
				if rec.Code != 400 || !strings.Contains(rec.Body.String(), c.want) {
					t.Fatalf("turn %d: status %d: %s", turn, rec.Code, rec.Body.String())
				}
				bodies := up.all()
				if len(bodies) != turn+1 {
					t.Fatalf("turn %d: %d requests", turn, len(bodies))
				}
				last := bodies[len(bodies)-1]
				text, _ := last["text"].(map[string]any)
				if !sameFormat(t, jsonOf(text["format"]), `{"type":"json_schema","name":"compat_probe","strict":true,"schema":{"type":"object","properties":{"ok":{"type":"boolean"}},"required":["ok"],"additionalProperties":false}}`) {
					t.Fatalf("turn %d: schema changed: %s", turn, jsonOf(text["format"]))
				}
				ins, _ := last["instructions"].(string)
				if ins != "You are Codex." {
					t.Fatalf("turn %d: instructions changed: %q", turn, ins)
				}
				if last["input"] != "Return a JSON object whose ok field is true." {
					t.Fatalf("turn %d: input changed: %s", turn, jsonOf(last["input"]))
				}
			}
		})
	}
}

func TestPassthroughFormatRefusedChatAndAnthropic(t *testing.T) {
	t.Run("chat", func(t *testing.T) {
		fresh(t)
		up := &formatRefuser{}
		srv := httptest.NewServer(up)
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{ID: "xiaomi", Name: "Xiaomi MiMo", Key: "tp-k", Models: []string{"mimo-v2.6-flash"}, Chat: srv.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(strings.Replace(sdkChatParse, "%s", "xiaomi/mimo-v2.6-flash", 1))))
		if rec.Code != 400 || rec.Body.String() != mimoSchemaRefusal {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		bodies := up.all()
		last := bodies[len(bodies)-1]
		if len(bodies) != 1 || !sameFormat(t, jsonOf(last["response_format"]), `{"type":"json_schema","json_schema":{"name":"CalendarEvent","schema":`+calendarSchema+`,"strict":true}}`) {
			t.Fatalf("%d requests, last response_format %s", len(bodies), jsonOf(last["response_format"]))
		}
		msgs, _ := last["messages"].([]any)
		first, _ := msgs[0].(map[string]any)
		if len(msgs) != 2 || first["role"] != "system" || first["content"] != "Extract the event information." {
			t.Fatalf("messages = %s", jsonOf(msgs))
		}
	})
	t.Run("anthropic", func(t *testing.T) {
		fresh(t)
		up := &formatRefuser{}
		srv := httptest.NewServer(up)
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{ID: "xiaomi", Name: "Xiaomi MiMo", Key: "tp-k", Models: []string{"mimo-v2.6-flash"}, Anthropic: srv.URL}); err != nil {
			t.Fatal(err)
		}
		body := `{"model":"xiaomi/mimo-v2.6-flash","max_tokens":100,"stream":true,"system":[{"type":"text","text":"Extract the event information."}],"messages":[{"role":"user","content":"Alice and Bob are going to a science fair on Friday."}],"output_config":{"effort":"low","format":{"type":"json_schema","schema":` + calendarSchema + `}}}`
		h := New().Handler()
		for turn := range 2 {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)))
			if rec.Code != 400 || !strings.Contains(rec.Body.String(), "output_config.format: Extra inputs are not permitted") {
				t.Fatalf("turn %d: status %d: %s", turn, rec.Code, rec.Body.String())
			}
		}
		bodies := up.all()
		if len(bodies) != 2 {
			t.Fatalf("%d requests, want one per turn", len(bodies))
		}
		for _, last := range bodies {
			if !sameFormat(t, jsonOf(last["output_config"]), `{"effort":"low","format":{"type":"json_schema","schema":`+calendarSchema+`}}`) {
				t.Fatalf("output_config = %s", jsonOf(last["output_config"]))
			}
			sys := jsonOf(last["system"])
			if !strings.Contains(sys, "Extract the event information.") || strings.Contains(sys, "matching this JSON schema") {
				t.Fatalf("system = %s", sys)
			}
		}
	})
}

// #10991: A single invalid/complex strict json_schema request that triggers a
// per-request 400 from an upstream supporting json_schema must return that 400
// directly without downgrading to json_object or poisoning schemaRefused(model)
// for subsequent valid strict json_schema requests (both passthrough and
// translated routes).
func TestPerRequestInvalidSchemaDoesNotPoisonSchemaRefused(t *testing.T) {
	for _, route := range []struct {
		name     string
		path     string
		bodyTmpl func(model, name string) string
	}{
		{
			name: "passthrough responses",
			path: "/v1/responses",
			bodyTmpl: func(model, name string) string {
				return `{"model":"` + model + `","stream":true,"input":"hi","text":{"format":{"type":"json_schema","name":"` + name + `","strict":true,"schema":{"type":"object","properties":{"a":{"type":"string"}},"required":["a"],"additionalProperties":false}}}}`
			},
		},
		{
			name: "translated chat to responses",
			path: "/v1/chat/completions",
			bodyTmpl: func(model, name string) string {
				return `{"model":"` + model + `","stream":false,"messages":[{"role":"user","content":"hi"}],"response_format":{"type":"json_schema","json_schema":{"name":"` + name + `","strict":true,"schema":{"type":"object","properties":{"a":{"type":"string"}},"required":["a"],"additionalProperties":false}}}}`
			},
		},
	} {
		t.Run(route.name, func(t *testing.T) {
			fresh(t)
			var mu sync.Mutex
			var seen []map[string]any
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				var m map[string]any
				json.Unmarshal(b, &m)
				mu.Lock()
				seen = append(seen, m)
				mu.Unlock()
				text, _ := m["text"].(map[string]any)
				fmtObj, _ := text["format"].(map[string]any)
				if fmtObj != nil && fmtObj["type"] == "json_schema" && fmtObj["name"] == "too_complex" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(400)
					io.WriteString(w, `{"error":{"message":"Invalid schema for response_format 'too_complex': In context=('properties','x'), 'oneOf' is not permitted; schema exceeds maximum grammar states.","type":"invalid_request_error","param":"text.format.schema"}}`)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				ans, _ := json.Marshal(`{"a":"ok"}`)
				io.WriteString(w, sse(`data: {"type":"response.output_text.delta","delta":`+string(ans)+`}`,
					`data: {"type":"response.completed","response":{"id":"r1","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":`+string(ans)+`}]}]}}`))
			}))
			t.Cleanup(srv.Close)
			if err := provider.Save(provider.Provider{
				ID: "oai", Name: "OAI", Key: "k", Responses: srv.URL + "/v1", Models: []string{"gpt-6.1-sol"},
			}); err != nil {
				t.Fatal(err)
			}
			h := New().Handler()

			// Request 1: small valid strict json_schema succeeds with json_schema.
			r1 := httptest.NewRecorder()
			h.ServeHTTP(r1, httptest.NewRequest("POST", route.path, strings.NewReader(route.bodyTmpl("oai/gpt-6.1-sol", "small_ok"))))
			if r1.Code != 200 {
				t.Fatalf("req 1: status %d: %s", r1.Code, r1.Body.String())
			}

			// Request 2: complex/invalid schema returns upstream 400 directly, no silent downgrade.
			r2 := httptest.NewRecorder()
			h.ServeHTTP(r2, httptest.NewRequest("POST", route.path, strings.NewReader(route.bodyTmpl("oai/gpt-6.1-sol", "too_complex"))))
			if r2.Code != 400 {
				t.Fatalf("req 2: status %d, want 400 passthrough: %s", r2.Code, r2.Body.String())
			}

			// Request 3: same small valid strict json_schema must still send text.format.type == "json_schema" (not downgraded to json_object).
			r3 := httptest.NewRecorder()
			h.ServeHTTP(r3, httptest.NewRequest("POST", route.path, strings.NewReader(route.bodyTmpl("oai/gpt-6.1-sol", "small_ok"))))
			if r3.Code != 200 {
				t.Fatalf("req 3: status %d: %s", r3.Code, r3.Body.String())
			}

			mu.Lock()
			defer mu.Unlock()
			if len(seen) != 3 {
				t.Fatalf("upstream saw %d requests, want 3 (no silent json_object retry on req 2)", len(seen))
			}
			for _, i := range []int{0, 2} {
				text, _ := seen[i]["text"].(map[string]any)
				fmtObj, _ := text["format"].(map[string]any)
				if fmtObj["type"] != "json_schema" || fmtObj["strict"] != true {
					t.Errorf("req %d sent text.format = %v, want strict json_schema", i+1, fmtObj)
				}
			}
		})
	}
}
