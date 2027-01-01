package library

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/mcpauth"
	"github.com/yetone/magpie/internal/mcpauth/mcpauthtest"
)

// Two calls are under way when the server ends their token. The first is
// refused, renews it and is asked again; the second's refusal, of the old
// token, comes back after that. It is asked again with the new token as
// well, and the sign-in stands.
func TestLateRefusalKeepsTheRenewedSignIn(t *testing.T) {
	hubSandbox(t)
	f := mcpauthtest.New(t)
	f.Tools = []string{"first", "second"}
	serve := f.Config.Handler
	var old string
	asked, renewed, answered := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(b))
		stale := r.Header.Get("Authorization") == "Bearer "+old
		switch {
		case old != "" && stale && bytes.Contains(b, []byte(`"name":"second"`)):
			close(asked)
			<-renewed
		case old != "" && !stale && bytes.Contains(b, []byte(`"name":"first"`)):
			close(renewed)
			<-answered
		}
		serve.ServeHTTP(w, r)
	})
	ok(t)(SaveServer("", Server{Name: "demo", Transport: "http", URL: f.URL, Agents: []string{"codex"}}))
	f.SignIn(t, "demo")
	ok(t)(SetMCPHub(true))
	gw := httptest.NewServer(newTestGateway().Handler())
	t.Cleanup(gw.Close)
	call := func(tool string) string {
		b, _ := json.Marshal(routerCall(t, gw.URL, "codex", "tools/call", map[string]any{"name": "demo__" + tool, "arguments": map[string]any{}}))
		return string(b)
	}
	taken := func(got string) bool { return strings.Contains(got, `"ok"`) && !strings.Contains(got, "isError") }
	if got := call("first"); !taken(got) {
		t.Fatalf("a call before: %s", got)
	}

	r, _ := mcpauth.Get("demo")
	old = r.Access
	f.Revoke()
	first, second := make(chan string, 1), make(chan string, 1)
	go func() { second <- call("second") }()
	<-asked
	go func() { first <- call("first") }()
	got := <-second
	close(answered)
	if !taken(got) {
		t.Errorf("the call refused late: %s", got)
	}
	if got := <-first; !taken(got) {
		t.Errorf("the call that renewed: %s", got)
	}
	if st := mcpauth.StatusOf("demo", f.URL); !st.SignedIn || st.Dead {
		t.Errorf("the sign-in the server still takes: %+v", st)
	}
	if n := f.RefreshAsked(); n != 1 {
		t.Errorf("asked to renew %d times, want 1", n)
	}
	old = ""
	hubStopAll()
	if got := call("first"); !taken(got) {
		t.Errorf("a call after connecting again: %s", got)
	}
}
