package gateway

import (
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// What the ChatGPT backend says of a seat it is throttling: its
// server_is_overloaded carries the wait in the error's own headers, not
// the reply's (#9332, measured at 301 to 375s; DongMou85990 on X).
const (
	carriedOverloadError = `{"type":"service_unavailable_error","code":"server_is_overloaded","message":"Our servers are currently overloaded. Please try again later.","headers":{"retry-after":"371","retry-after-ms":"371000"}}`
	carriedOverloaded    = `{"error":` + carriedOverloadError + `}`
	carriedWait          = 371 * time.Second
)

// carriedOverloadedFailed is the same said in a stream, as Codex's
// response.failed.
var carriedOverloadedFailed = `event: response.failed` + "\n" + `data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":` + carriedOverloadError + `}}`

func TestOverloadReturnsItsCarriedWaitToClient(t *testing.T) {
	for name, refuse := range map[string]func(w http.ResponseWriter){
		"status": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(529)
			io.WriteString(w, carriedOverloaded)
		},
		"stream": func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(append(slices.Clone(overloadedLead), carriedOverloadedFailed)...))
		},
	} {
		t.Run(name, func(t *testing.T) {
			codexSignedIn(t, "b@example.com", "c@example.com")
			if err := provider.SetRouting("codex", provider.Ordered); err != nil {
				t.Fatal(err)
			}
			var tried []string
			chatgptRefusing(t, &tried, refuse, "acct-2")
			s := New()
			for turn := range 2 {
				tried = nil
				code, out := codexAskOn(s, `{"model":"gpt-6-sol","stream":true,"input":"ping"}`)
				want := 529
				if name == "stream" {
					want = 200
				}
				if code != want || !strings.Contains(out, "server_is_overloaded") || !strings.Contains(out, "371") || !slices.Equal(tried, []string{"acct-1"}) {
					t.Fatalf("turn %d: %d %s, asked %v", turn, code, out, tried)
				}
				if rt := lastRoute(s); len(rt.Tries) != 1 {
					t.Fatalf("tries %+v", rt.Tries)
				}
				noneResting(t)
			}
		})
	}
}

func TestCodexOneAccountReturnsItsCarriedWait(t *testing.T) {
	for name, failed := range map[string]reply{
		"status": {529, "application/json", carriedOverloaded},
		"stream": {200, "", sse(append(slices.Clone(overloadedLead), carriedOverloadedFailed)...)},
	} {
		t.Run(name, func(t *testing.T) {
			o := &overloadedBackend{replies: []reply{failed, {200, "", codexAnswer}}}
			oneCodexAccount(t, o)
			code, body := codexPost(t, oneAccountTurn)
			if o.asked() != 1 || strings.Contains(body, "hello") || !strings.Contains(body, "server_is_overloaded") {
				t.Fatalf("asked %d times: %d %q", o.asked(), code, body)
			}
			noneResting(t)
			if !strings.Contains(body, "371") {
				t.Fatalf("error %s", body)
			}
			code, body = codexPost(t, oneAccountTurn)
			if code != 200 || !strings.Contains(body, "hello") || o.asked() != 2 {
				t.Fatalf("new request: %d %s, asks %d", code, body, o.asked())
			}
		})
	}
}
