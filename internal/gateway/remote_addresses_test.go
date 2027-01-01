package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// evjohnicu on X: one computer's magpie reached at home by its LAN
// address, from outside through Tailscale or EasyTier. With its own
// address taking no connection (nothing listens on 127.0.0.1:1), a turn
// goes to its other address and is answered there, and nothing rests.
// In a group it isn't passed over as on another network either: its
// first address may be, while another takes the connection.
func TestRemoteMagpieAskedAtItsOtherAddress(t *testing.T) {
	fresh(t)
	var officeHits, homeHits atomic.Int32
	office := remoteMagpieAt(t, "office", &officeHits)
	home := remoteMagpieAt(t, "home", &homeHits)
	for _, p := range []provider.Provider{
		{ID: "office", Name: "Office", Preset: provider.RemoteMagpiePreset, Key: "sk-magpie-office", Chat: "http://127.0.0.1:1", Addresses: []string{office.URL}, Models: []string{"m"}},
		{ID: "home", Name: "Home", Preset: provider.RemoteMagpiePreset, Key: "sk-magpie-home", Chat: home.URL, Models: []string{"m"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m", "office/m", "home/m")
	h := New().Handler()
	// the group first, before a turn of its own has shown office answers
	group := httptest.NewRecorder()
	h.ServeHTTP(group, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)))
	if group.Code != 200 || !strings.Contains(group.Body.String(), "from office") {
		t.Fatalf("group: %d %s, want office at its other address", group.Code, group.Body)
	}
	for range 2 {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"office/m","messages":[{"role":"user","content":"hi"}]}`)))
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), "from office") {
			t.Fatalf("office/m: %d %s", rec.Code, rec.Body)
		}
	}
	if officeHits.Load() != 3 || homeHits.Load() != 0 {
		t.Errorf("office asked %d times, home %d", officeHits.Load(), homeHits.Load())
	}
	if r := restingNow(t); len(r) > 0 {
		t.Errorf("rests: %v", r)
	}
}

// remoteMagpieAt is a fake magpie answering chat completions with its
// name, counting what it was asked.
func remoteMagpieAt(t *testing.T, name string, hits *atomic.Int32) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"from `+name+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2}}`)
	}))
	t.Cleanup(srv.Close)
	return srv
}
