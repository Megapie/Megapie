package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// toldAsks are an error's ask in each protocol the gateway answers, whole
// and streamed.
var toldAsks = []struct{ name, path, body string }{
	{"messages", "/v1/messages", `{"model":"f/m","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
	{"messages stream", "/v1/messages", `{"model":"f/m","max_tokens":64,"stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	{"chat", "/v1/chat/completions", `{"model":"f/m","messages":[{"role":"user","content":"hi"}]}`},
	{"chat stream", "/v1/chat/completions", `{"model":"f/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
	{"responses", "/v1/responses", `{"model":"f/m","input":"hi"}`},
	{"responses stream", "/v1/responses", `{"model":"f/m","stream":true,"input":"hi"}`},
	{"gemini", "/v1beta/models/f/m:generateContent", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
	{"gemini stream", "/v1beta/models/f/m:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
}

// inJSON is s as it reads inside a JSON string.
func inJSON(s string) string {
	b, _ := json.Marshal(s)
	return strings.ReplaceAll(strings.Trim(string(b), `"`), `\u0026`, "&")
}

func TestPolicyRefusalKeepsVendorMessage(t *testing.T) {
	for _, up := range []provider.Protocol{provider.Anthropic, provider.Chat} {
		for _, ask := range toldAsks {
			t.Run(string(up)+"/"+ask.name, func(t *testing.T) {
				fresh(t)
				f := &scripted{replies: []reply{{403, "application/json", factoryPolicy403(up == provider.Anthropic)}}}
				scriptedOn(t, "f", up, f)
				status, out := sendTo(New(), ask.path, ask.body)
				if status != 403 || f.n != 1 || topGet([]byte(out), "error").Get("message").String() != factoryPolicyMsg {
					t.Fatalf("got %d %s after %d requests", status, out, f.n)
				}
				if up == provider.Anthropic && ask.path == "/v1/messages" || up == provider.Chat && ask.path == "/v1/chat/completions" {
					if out != factoryPolicy403(up == provider.Anthropic) {
						t.Fatalf("changed response: %s", out)
					}
				}
				if !strings.HasPrefix(ask.path, "/v1beta/") && !strings.Contains(out, "content_policy_rejected") {
					t.Fatalf("missing policy code: %s", out)
				}
			})
		}
	}
}

func TestVendorErrorKeepsStatusCodeAndRequestID(t *testing.T) {
	for _, up := range []provider.Protocol{provider.Anthropic, provider.Chat} {
		for _, ask := range toldAsks {
			t.Run(string(up)+"/"+ask.name, func(t *testing.T) {
				fresh(t)
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					io.ReadAll(r.Body)
					w.Header().Set("Content-Type", "application/json")
					w.Header().Set("Request-Id", "req_7Hq2")
					w.WriteHeader(http.StatusBadRequest)
					if up == provider.Anthropic {
						io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.0.content: Input should be a valid list"}}`)
						return
					}
					io.WriteString(w, `{"error":{"message":"messages.0.content: Input should be a valid list","type":"invalid_request_error","code":"invalid_value"}}`)
				}))
				t.Cleanup(srv.Close)
				p := provider.Provider{ID: "f", Name: "F", Key: "k", Models: []string{"m"}}
				if up == provider.Anthropic {
					p.Anthropic = srv.URL
				} else {
					p.Chat = srv.URL + "/v1"
				}
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
				rec := httptest.NewRecorder()
				New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", ask.path, strings.NewReader(ask.body)))
				out := rec.Body.String()
				e := topGet(rec.Body.Bytes(), "error")
				if rec.Code != 400 || rec.Header().Get("Request-Id") != "req_7Hq2" || e.Get("message").String() != "messages.0.content: Input should be a valid list" {
					t.Fatalf("%d %s headers %v", rec.Code, out, rec.Header())
				}
				if strings.HasPrefix(ask.path, "/v1beta/") {
					if e.Get("code").Int() != 400 || e.Get("status").String() != "INVALID_ARGUMENT" {
						t.Fatalf("Gemini: %s", out)
					}
				} else if e.Get("type").String() != "invalid_request_error" || up == provider.Chat && e.Get("code").String() != "invalid_value" {
					t.Fatalf("wrong error type or code: %s", out)
				}
			})
		}
	}
}
