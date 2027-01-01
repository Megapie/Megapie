package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Claude Code's tools that take no arguments say required: null, and a
// relay that validates tool schemas on its own refuses the whole request
// (agentrouter's Chat and Messages, 2026-12-06, the reporter's bytes).
const requiredNullRefusalBody = `{"error":{"message":"Invalid schema for function 'CronList': at '/required': null is not of type \"array\"","type":"invalid_request_error","code":"invalid_function_parameters"}}`

// requiredNullUpstream answers as a relay that validates every tool
// schema does, refusing a null required as agentrouter words it, and
// records what it got.
func requiredNullUpstream(mu *sync.Mutex, got *[]map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var q map[string]any
		json.Unmarshal(b, &q)
		mu.Lock()
		*got = append(*got, q)
		mu.Unlock()
		if bytes.Contains(b, []byte(`"required":null`)) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, requiredNullRefusalBody)
			return
		}
		answer(w, r)
	}
}

// The tools a relay took, by name, from its parameters (a Messages
// input_schema beside them).
func requiredNullSchemas(q map[string]any) map[string]map[string]any {
	out := map[string]map[string]any{}
	tools, _ := q["tools"].([]any)
	for _, t := range tools {
		tm, _ := t.(map[string]any)
		if tm == nil {
			continue
		}
		if fn, ok := tm["function"].(map[string]any); ok {
			tm = fn
		}
		name, _ := tm["name"].(string)
		ps, _ := tm["parameters"].(map[string]any)
		if ps == nil {
			ps, _ = tm["input_schema"].(map[string]any)
		}
		out[name] = ps
	}
	return out
}

func TestRequiredNullRefusalPreservesSchema(t *testing.T) {
	messages := `{"model":"%s","stream":false,"max_tokens":64,"tools":[
		{"name":"CronList","description":"List cron jobs","input_schema":{"type":"object","properties":{},"required":null}},
		{"name":"Bash","description":"Run a command","input_schema":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}},
		{"name":"Nested","description":"Nested","input_schema":{"type":"object","properties":{"opts":{"type":"object","properties":{"a":{"type":"string"}},"required":null}}}}],
		"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`
	chat := `{"model":"%s","stream":false,"max_tokens":64,"tools":[
		{"type":"function","function":{"name":"CronList","parameters":{"type":"object","properties":{},"required":null}}},
		{"type":"function","function":{"name":"Bash","parameters":{"type":"object","properties":{"command":{"type":"string"}},"required":["command"]}}},
		{"type":"function","function":{"name":"Nested","parameters":{"type":"object","properties":{"opts":{"type":"object","properties":{"a":{"type":"string"}},"required":null}}}}}],
		"messages":[{"role":"user","content":"hi"}]}`
	for name, ask := range map[string]struct{ path, body string }{
		"translated":     {"/v1/messages", messages},
		"passed through": {"/v1/chat/completions", chat},
	} {
		t.Run(name, func(t *testing.T) {
			fresh(t)
			var mu sync.Mutex
			var refusing, taking []map[string]any
			strict := httptest.NewServer(requiredNullUpstream(&mu, &refusing))
			t.Cleanup(strict.Close)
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
				{ID: "relay", Name: "Relay", Key: "k", Chat: strict.URL + "/v1", Models: []string{"m1"}},
				{ID: "lax", Name: "Lax", Key: "k", Chat: lax.URL + "/v1", Models: []string{"m1"}},
			} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			s := New()
			askWith := func(model string) *httptest.ResponseRecorder {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", ask.path, strings.NewReader(strings.Replace(ask.body, "%s", model, 1))))
				return rec
			}
			var rec *httptest.ResponseRecorder
			for turn := range 2 {
				rec = askWith("relay/m1")
				if rec.Code != 400 || !strings.Contains(rec.Body.String(), "null is not of type") || len(refusing) != turn+1 {
					t.Fatalf("turn %d: %d %s calls %d", turn, rec.Code, rec.Body, len(refusing))
				}
				ps := requiredNullSchemas(refusing[turn])
				if _, ok := ps["CronList"]["required"]; !ok || ps["CronList"]["required"] != nil {
					t.Fatalf("changed required field in %v", ps["CronList"])
				}
				if got, _ := json.Marshal(ps["Bash"]["required"]); string(got) != `["command"]` {
					t.Fatalf("a real required changed: %v", ps["Bash"])
				}
				nested, _ := ps["Nested"]["properties"].(map[string]any)
				opts, _ := nested["opts"].(map[string]any)
				if _, ok := opts["required"]; !ok || opts["required"] != nil {
					t.Fatalf("a nested required changed: %v", ps["Nested"])
				}
			}
			if rec = askWith("lax/m1"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "ok") {
				t.Fatalf("lax: %d %s", rec.Code, rec.Body)
			}
			if len(taking) != 1 || !bytes.Contains([]byte(mustJSON(taking[0])), []byte(`"required":null`)) {
				t.Fatalf("lax was asked %d times, with %v", len(taking), taking)
			}
		})
	}
}
