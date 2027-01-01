package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// agyTUIRefusal is agy-tui's 400 over a part agy can't be given, which
// another member's API takes as it is.
const agyTUIRefusal = `{"error":{"message":"agy-tui takes images and videos sent inline (a data: URL), not a link to one","type":"agy_tui_error"}}`

func TestPluginShapeRefusalStaysWithClient(t *testing.T) {
	bun := testenv.Bun(t)
	fresh(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)

	var mark atomic.Bool
	var pluginCalls, relayCalls atomic.Int32
	up := testenv.FakeVendor(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pluginCalls.Add(1)
		io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		if mark.Load() {
			w.Header().Set(provider.ShapeRefusedHeader, "1")
		}
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, agyTUIRefusal)
	}))
	defer up.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := provider.StartPluginSignIn("fakeco", 1, map[string]string{"where": "work", "team": "full"})
	if err != nil {
		t.Fatal(err)
	}
	if err := provider.SubmitSignInCallback(st.ID, "good"); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}

	next := &scripted{replies: []reply{{200, "", chatOK}}}
	nextServer := httptest.NewServer(next)
	t.Cleanup(nextServer.Close)
	if err := provider.Save(provider.Provider{ID: "next", Name: "Next", Key: "k", Models: []string{"fake-1", "m"}, Chat: nextServer.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	// a vendor that isn't a plugin, saying the same with the header
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		relayCalls.Add(1)
		io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set(provider.ShapeRefusedHeader, "1")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, agyTUIRefusal)
	}))
	t.Cleanup(relay.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"m"}, Chat: relay.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "fake-1", "fakeco/fake-1", "next/fake-1")
	orderedTestGroup(t, "m", "relay/m", "next/m")

	s := New()
	ask := func(group string) (*httptest.ResponseRecorder, Route) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"auto/`+group+`","messages":[{"role":"user","content":"hi"}]}`))
		s.Handler().ServeHTTP(rec, req)
		return rec, lastRoute(s)
	}

	for _, tc := range []struct {
		group  string
		marked bool
		count  *atomic.Int32
	}{
		{"fake-1", true, &pluginCalls},
		{"fake-1", true, &pluginCalls},
		{"fake-1", false, &pluginCalls},
		{"m", true, &relayCalls},
	} {
		mark.Store(tc.marked)
		before := tc.count.Load()
		rec, route := ask(tc.group)
		if rec.Code != 400 || !strings.Contains(rec.Body.String(), "not a link to one") || tc.count.Load() != before+1 || next.n != 0 {
			t.Fatalf("group=%s marked=%t calls=%d next=%d: %d %s", tc.group, tc.marked, tc.count.Load()-before, next.n, rec.Code, rec.Body)
		}
		if len(route.Tries) != 1 || route.Tries[0].Status != 400 || route.Tries[0].Rest != nil {
			t.Fatalf("refusal for %s: %+v", tc.group, route.Tries)
		}
		for _, h := range []string{provider.ShapeRefusedHeader, shapeToldHeader} {
			if got := rec.Header().Get(h); got != "" {
				t.Errorf("client received %s: %q", h, got)
			}
		}
	}
}
