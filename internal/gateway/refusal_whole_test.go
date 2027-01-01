package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// cyberPolicyMsg is what the ChatGPT backend said refusing CartethyiaQwQ's
// Codex turn (#3274), as the reporter quoted it from magpie, without
// magpie's cut at 300 characters ("bef…").
const cyberPolicyMsg = `This content was flagged for possible cybersecurity risk. If this seems wrong, try rephrasing your request. If you're doing authorized security work that requires more cyber permissive safeguards, apply for Daybreak access via https://platform.openai.com/settings/organization/status-and-access`

// liveRests is every candidate resting now, by its rest key.
func liveRests() []string {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	var out []string
	for k, u := range restingUntil.m {
		if time.Now().Before(u) {
			out = append(out, k+" by "+restingUntil.note[k].By)
		}
	}
	return out
}

// A Codex account's refusal said inside its stream — response.failed or
// the error event, with a code (cyber_policy) and no type, or after some
// of the reply — is told to a client answered whole (stream:false
// Responses, Chat and Messages, each streamed upstream) as a refusal: the
// next account is asked and nobody rests (#3274). Before, the whole path
// answered it 502 api_error: the same account was asked again, and every
// account but the last rested, so two such turns benched a pool.
func TestStreamRefusalAnsweredWholeRestsNobody(t *testing.T) {
	refusals := []struct {
		name   string
		events []string
	}{
		{"response.failed", []string{
			`data: {"type":"response.created","response":{"id":"r0"}}`,
			`data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"cyber_policy","message":"` + cyberPolicyMsg + `"}}}`}},
		{"error event", []string{
			`data: {"type":"response.created","response":{"id":"r0"}}`,
			`data: {"type":"error","code":"cyber_policy","message":"` + cyberPolicyMsg + `","param":null}`}},
		{"after some text", []string{
			`data: {"type":"response.created","response":{"id":"r0"}}`,
			`data: {"type":"response.output_text.delta","delta":"Sure, "}`,
			`data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"cyber_policy","message":"` + cyberPolicyMsg + `"}}}`}},
	}
	routes := []struct{ name, path, body string }{
		{"responses", "/v1/responses", `{"model":"codex/gpt-5.5","stream":false,"input":"ping"}`},
		{"chat", "/v1/chat/completions", `{"model":"codex/gpt-5.5","messages":[{"role":"user","content":"ping"}]}`},
		{"messages", "/v1/messages", `{"model":"codex/gpt-5.5","max_tokens":64,"messages":[{"role":"user","content":"ping"}]}`},
	}
	for _, x := range refusals {
		refuse := func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(x.events...))
		}
		for _, rt := range routes {
			ask := func(s *Server) (int, string) {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", rt.path, strings.NewReader(rt.body)))
				return rec.Code, rec.Body.String()
			}
			t.Run(x.name+"/"+rt.name+"/spare could answer", func(t *testing.T) {
				codexSignedIn(t, "b@example.com")
				var tried []string
				chatgptRefusing(t, &tried, refuse)
				s := New()
				code, body := ask(s)
				if code != 400 || !strings.Contains(body, "cyber_policy") || strings.Contains(body, "pong") || strings.Join(tried, ",") != "acct-1" {
					t.Fatalf("status %d (tried %v): %s", code, tried, body)
				}
				if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil {
					t.Fatalf("tries: %+v", r.Tries)
				}
				if rs := liveRests(); len(rs) > 0 {
					t.Fatalf("set aside by a refusal: %v", rs)
				}
			})
			t.Run(x.name+"/"+rt.name+"/nobody left", func(t *testing.T) {
				codexSignedIn(t, "b@example.com", "c@example.com")
				var tried []string
				chatgptRefusing(t, &tried, refuse, "acct-2", "acct-3")
				s := New()
				code, body := ask(s)
				if code != 400 || !strings.Contains(body, "cyber_policy") || strings.Join(tried, ",") != "acct-1" {
					t.Fatalf("status %d (tried %v): %s", code, tried, body)
				}
				if len(lastRoute(s).Tries) != 1 {
					t.Fatalf("tries: %+v", lastRoute(s).Tries)
				}
				for _, try := range lastRoute(s).Tries {
					if try.Fail != failRefused || try.Rest != nil {
						t.Fatalf("tries: %+v", lastRoute(s).Tries)
					}
				}
				if rs := liveRests(); len(rs) > 0 {
					t.Fatalf("set aside by a refusal: %v", rs)
				}
			})
		}
	}
}

func TestPolicyRefusalAndOrdinary400AreReturned(t *testing.T) {
	for _, x := range []struct {
		name string
		body string
	}{
		{"cyber_policy", `{"error":{"type":"invalid_request_error","code":"cyber_policy","message":"` + cyberPolicyMsg + `","param":null}}`},
		{"plain", `{"error":{"message":"bad request","type":"invalid_request_error"}}`},
		// the user's own prompt quoted back in an unrelated 400
		{"words echoed", `{"error":{"type":"invalid_request_error","code":"string_above_max_length","message":"Invalid 'input[0].content': string too long. Got 'safety filter: cyber_policy — apply for Daybreak access …'","param":"input[0].content"}}`},
		{"words, no code", `{"error":{"type":"invalid_request_error","code":null,"message":"Unsupported value in 'instructions': safety filter: cyber_policy, Daybreak access"}}`},
	} {
		t.Run(x.name, func(t *testing.T) {
			assertGroupError(t, 400, x.body, false)
		})
	}
}
