package gateway

import (
	"github.com/yetone/magpie/internal/provider"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSlowCodexOverloadKeepsHTTPError(t *testing.T) {
	for name, failed := range map[string]reply{
		"503 message": {503, "application/json", `{"message":"Our servers are currently overloaded. Please try again later."}`},
		"529":         {529, "application/json", overloadedStatus},
	} {
		t.Run(name, func(t *testing.T) {
			fresh(t)
			quietFast(t)
			o := &overloadedBackend{replies: []reply{failed}}
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				time.Sleep(5 * watchEvery)
				o.ServeHTTP(w, r)
			}))
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: "a", Name: "A", Key: "k", Models: []string{"m"}, Responses: up.URL}); err != nil {
				t.Fatal(err)
			}
			code, headers, body := askCodexStream(t, New(), "a/m", codexUA)
			if code != failed.code || headers.Get("Content-Type") != failed.ctype || body != failed.body || o.asked() != 1 {
				t.Fatalf("overload %d %v %q, %d requests", code, headers, body, o.asked())
			}
		})
	}
}

// Only an overload is said as one: another failure told in a stream
// keeps server_error, which Codex retries.
func TestStreamErrorOverloadOnly(t *testing.T) {
	for _, c := range []struct {
		status int
		msg    string
		want   bool
	}{
		{529, "busy", true},
		{503, "Our servers are currently overloaded.", true},
		{503, "Service Unavailable", false},
		{502, "upstream connect error", false},
		{429, "overloaded with requests", false},
		{400, "overloaded", false},
	} {
		if got := saidOverloaded(c.status, c.msg); got != c.want {
			t.Errorf("%d %q: %v, want %v", c.status, c.msg, got, c.want)
		}
	}
}
