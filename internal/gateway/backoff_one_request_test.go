package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestOneRequestDoesNotClimbTheBackoff(t *testing.T) {
	for _, x := range []struct {
		name   string
		refuse func(w http.ResponseWriter)
	}{
		{"500", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			io.WriteString(w, `{"error":{"message":"An error occurred while processing your request.","type":"server_error"}}`)
		}},
		{"response.failed", func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(`data: {"type":"response.created","response":{"id":"r0"}}`,
				`data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"server_error","message":"An error occurred while processing your request."}}}`))
		}},
	} {
		t.Run(x.name, func(t *testing.T) {
			codexSignedIn(t, "b@example.com", "c@example.com")
			if err := provider.SetRouting("codex", provider.Ordered); err != nil {
				t.Fatal(err)
			}
			var tried []string
			chatgptRefusing(t, &tried, x.refuse, "acct-2", "acct-3")
			s := New()
			code, body := codexAskOn(s, `{"model":"gpt-6-astra","stream":true,"input":"ping"}`)
			want := 500
			if x.name == "response.failed" {
				want = 200
			}
			if code != want || !strings.Contains(body, "server_error") || len(tried) != 1 || tried[0] != "acct-1" {
				t.Fatalf("got %d on %v: %s", code, tried, body)
			}
			for _, who := range []string{"codex@me@example.com", "codex@b@example.com", "codex@c@example.com"} {
				if r, ok := restOf(who); ok {
					t.Fatalf("one error rested %s: %+v", who, r)
				}
			}
		})
	}
}
