package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
)

func TestPluginGatheredFailureToldAsTranslated(t *testing.T) {
	created := `event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"r1","object":"response","status":"in_progress","output":[]}}`
	cases := []struct {
		name  string
		event string
		two   bool
		check func(t *testing.T, pid string, code int, body string, asked int32)
	}{
		{"request at fault",
			`event: response.failed` + "\n" + `data: {"type":"response.failed","response":{"id":"r1","status":"failed","error":{"type":"invalid_request_error","code":"invalid_value","param":"tools[0].type","message":"Invalid value: 'x_lookup'."}}}`, true,
			func(t *testing.T, pid string, code int, body string, asked int32) {
				if code != 400 || !strings.Contains(body, `"invalid_request_error"`) || !strings.Contains(body, `"invalid_value"`) ||
					!strings.Contains(body, `"tools[0].type"`) || !strings.Contains(body, "Invalid value") {
					t.Fatalf("%d %s (asked %d, rests %v)", code, body, asked, liveRests())
				}
				if asked != 1 {
					t.Fatalf("asked %d times, want once", asked)
				}
				if rs := liveRests(); len(rs) > 0 {
					t.Fatalf("set aside by a request at fault: %v", rs)
				}
			}},
		{"safety refusal",
			`event: error` + "\n" + `data: {"type":"error","code":"cyber_policy","message":"` + cyberPolicyMsg + `","param":null}`, true,
			func(t *testing.T, pid string, code int, body string, asked int32) {
				if code != 400 || !strings.Contains(body, cyberPolicyMsg) || !strings.Contains(body, "cyber_policy") {
					t.Fatalf("%d %s (asked %d, rests %v)", code, body, asked, liveRests())
				}
				if asked != 1 {
					t.Fatalf("asked %d times, want once", asked)
				}
				if rs := liveRests(); len(rs) > 0 {
					t.Fatalf("set aside by a refusal: %v", rs)
				}
			}},
		{"limit said in the stream",
			`event: response.failed` + "\n" + `data: {"type":"response.failed","response":{"id":"r1","status":"failed","error":{"code":"rate_limit_exceeded","message":"Rate limit reached for grok-4.7 on requests per day.","resets_in_seconds":1800}}}`, false,
			func(t *testing.T, pid string, code int, body string, asked int32) {
				if code != 429 || !strings.Contains(body, "rate_limit_exceeded") {
					t.Fatalf("%d %s", code, body)
				}
				if rs := liveRests(); len(rs) != 0 || asked != 1 {
					t.Fatalf("stream limit: rests %v asks %d", rs, asked)
				}
			}},
		{"string error in failed response does not echo instructions",
			`event: response.failed` + "\n" + `data: {"type":"response.failed","response":{"id":"r1","status":"failed","instructions":"Explain rate limits","error":"upstream worker exited"}}`, false,
			func(t *testing.T, pid string, code int, body string, asked int32) {
				if asked != 1 || code != 502 || !strings.Contains(body, "upstream worker exited") {
					t.Fatalf("%d %s", code, body)
				}
				if strings.Contains(body, "Explain rate limits") {
					t.Fatalf("caller instructions leaked into error: %s", body)
				}
			}},
		{"top-level string error does not echo instructions",
			`event: error` + "\n" + `data: {"type":"error","instructions":"Explain rate limits","error":"upstream worker exited"}`, false,
			func(t *testing.T, pid string, code int, body string, asked int32) {
				if asked != 1 || code != 502 || !strings.Contains(body, "upstream worker exited") {
					t.Fatalf("%d %s", code, body)
				}
				if strings.Contains(body, "Explain rate limits") {
					t.Fatalf("caller instructions leaked into error: %s", body)
				}
			}},
	}
	for _, x := range cases {
		t.Run(x.name, func(t *testing.T) {
			var asked atomic.Int32
			pid := besideFake(t, "grok", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.ReadAll(r.Body)
				asked.Add(1)
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, sse(created, x.event))
			}))
			if x.two {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				defer cancel()
				if _, err := plugin.APIKey(ctx, "grok", 0, nil, "k2", plugin.NewAccount); err != nil {
					t.Fatal(err)
				}
			}
			body := `{"model":"` + pid + `/fake-resp","stream":false,"input":"hi"}`
			rec := httptest.NewRecorder()
			New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body)))
			x.check(t, pid, rec.Code, rec.Body.String(), asked.Load())
		})
	}
}
