package gateway

import (
	"io"
	"net/http"
	"sync/atomic"

	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexOwnModelEmptyError(t *testing.T) {
	setup(t, provider.Chat, &fake{t: t})
	var calls atomic.Int32
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(http.StatusBadGateway)
	})
	code, body := codexPost(t, `{"model":"gpt-5.6-terra","stream":true,"input":"今天几号"}`)
	if code != 502 || body != "" || calls.Load() != 1 {
		t.Fatalf("got %d %q after %d calls", code, body, calls.Load())
	}
}

// What the ChatGPT backend said of a failure still goes to Codex as it said
// it.
func TestCodexOwnModelErrorBodyKept(t *testing.T) {
	setup(t, provider.Chat, &fake{t: t})
	said := `{"error":{"message":"The model is overloaded","type":"server_error"}}`
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, said)
	})
	if code, body := codexPost(t, `{"model":"gpt-5.6-terra","stream":true,"input":"hi"}`); code != 502 || body != said {
		t.Fatalf("%d %s", code, body)
	}
}

func TestCodexMagpieModelEmptyError(t *testing.T) {
	f := &fake{t: t, refuse: func([]byte) (int, string) { return http.StatusBadGateway, " " }}
	setup(t, provider.Responses, f)
	code, body := codexPost(t, `{"model":"fake/m1","stream":true,"input":"hi"}`)
	if code != 502 || body != " " || f.calls != 1 {
		t.Fatalf("%d %q", code, body)
	}
}
