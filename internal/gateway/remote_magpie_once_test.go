package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// YeYaka88 on X: magpie on a laptop with another computer's magpie as a
// Remote magpie provider ran its gateway, routing and masking, and then
// the remote ran each again. A request is masked once, where it is sent
// from, and a failure the remote answered after its own retries and
// patience isn't sent there again by this magpie's.

const maskOnceBody = `{"model":"office/fake/m1","messages":[{"role":"user","content":"a note about acmecorp"}]}`

// One agent request with the remote's vendor busy: the remote's own
// retries and patience answer it, and its error, named as its provider's
// (providerHeader), isn't asked again here, where each ask ran all of
// them again (35 asks of the vendor over 174s for one request).
func TestRemoteMagpieRoutedFailureNotAskedAgain(t *testing.T) {
	fresh(t)
	var asked atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(providerHeader, "fake")
		w.WriteHeader(http.StatusServiceUnavailable)
		io.WriteString(w, `{"error":{"message":"Fake: overloaded","type":"server_error"}}`)
	}))
	t.Cleanup(remote.Close)
	if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "k",
		Chat: remote.URL + "/v1", Models: []string{"fake/m1"}}); err != nil {
		t.Fatal(err)
	}
	if code, body := postAs(t, New(), "", `{"model":"office/fake/m1","messages":[{"role":"user","content":"hi"}]}`); code != 503 {
		t.Fatalf("%d %s", code, body)
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("the remote MegaPie was asked %d times for one request, its own retries and patience spent each time; want once", n)
	}
}

// A remote key at its session cap refuses a new conversation before
// routing, but can still serve the active conversation (#10166).
func TestRemoteMagpieSessionCapNotRetried(t *testing.T) {
	fresh(t)
	serveOn(t, "ses", "k", []string{"m"}, &atOnceVendor{})
	keys, secrets := newCaller(t, "Team")
	if _, err := access.Update("sessions-key", access.Change{Key: keys[0].ID, MaxSessions: 1}); err != nil {
		t.Fatal(err)
	}
	inner := lanGuard(New().Handler())
	var asked atomic.Int32
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		r.RemoteAddr = fromThere
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(remote.Close)
	if err := provider.Save(provider.Provider{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset,
		Key: secrets[0], Chat: remote.URL + "/v1", Models: []string{"ses/m"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	const active = `{"model":"office/ses/m","messages":[{"role":"user","content":"hi"}]}`
	if code, body := postAs(t, s, "active", active); code != 200 {
		t.Fatalf("start: %d %s", code, body)
	}
	for _, stream := range []string{"false", "true"} {
		t.Run("stream="+stream, func(t *testing.T) {
			before := asked.Load()
			req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"office/ses/m","stream":`+stream+`,"messages":[{"role":"user","content":"new"}]}`))
			req.Header.Set("X-Session-Id", "new")
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, req)
			if rec.Code != 429 || asked.Load()-before != 1 || rec.Result().Header.Get("X-Should-Retry") != "false" || !strings.Contains(rec.Body.String(), "Sessions at once") {
				t.Fatalf("new session: %d after %d attempts, hint %q: %s", rec.Code, asked.Load()-before, rec.Result().Header.Get("X-Should-Retry"), rec.Body.String())
			}
			if code, body := postAs(t, s, "active", active); code != 200 || asked.Load()-before != 2 {
				t.Fatalf("active session: %d after %d attempts: %s", code, asked.Load()-before, body)
			}
		})
	}
}
