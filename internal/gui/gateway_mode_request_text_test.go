package gui

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

func TestRequestArchiveControlsContentInGatewayMode(t *testing.T) {
	const key = "sk-proj-abcdEFGH1234ijklMNOP5678qrst"
	sandboxHome(t)
	was, wasBox := agentsHere, containerKept
	agentsHere = func() bool { return true }
	containerKept = func() bool { return false }
	t.Cleanup(func() { agentsHere, containerKept = was, wasBox })
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"choices":[{"message":{"role":"assistant","content":"the secret reply"}}],"usage":{"prompt_tokens":12,"completion_tokens":3}}`)
	}))
	defer up.Close()
	if err := provider.Save(provider.Provider{ID: "routed", Name: "Routed", Chat: up.URL, Key: "fixture"}); err != nil {
		t.Fatal(err)
	}
	s := gateway.New()
	wasGW := served.Load()
	served.Store(s)
	t.Cleanup(func() { served.Store(wasGW) })
	srv := webPageHandler(t, webHost{func() {}}, nil)

	ask := func(said string) int64 {
		t.Helper()
		w := httptest.NewRecorder()
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"routed/m","messages":[{"role":"user","content":"`+said+` my key is `+key+`"}]}`))
		r.Header.Set("User-Agent", "codex")
		s.Handler().ServeHTTP(w, r)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "the secret reply") {
			t.Fatalf("gateway: %d %.300s", w.Code, w.Body)
		}
		rs := s.Trace(context.Background(), 0, 0).Routes
		return rs[len(rs)-1].ID
	}
	do := func(method, path, body string) (int, string) {
		t.Helper()
		w := httptest.NewRecorder()
		srv.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	hidden := func() bool {
		t.Helper()
		_, b := do("GET", "/api/settings", "")
		var st struct {
			Archive archiveJSON `json:"archive"`
		}
		if err := json.Unmarshal([]byte(b), &st); err != nil {
			t.Fatalf("settings: %v %.300s", err, b)
		}
		return !st.Archive.On
	}
	said := func(route int64) string {
		t.Helper()
		var all strings.Builder
		id := strconv.FormatInt(route, 10)
		for _, path := range []string{"/api/gateway/call?route=" + id, "/api/context/text?id=" + id + "&kind=chat&item=0", "/api/context/reply?id=" + id} {
			_, b := do("GET", path, "")
			all.WriteString(b)
		}
		return all.String()
	}
	shows := func(what string, route int64, want bool) {
		t.Helper()
		got := said(route)
		for _, s := range []string{"secret question", "the secret reply", key} {
			if strings.Contains(got, s) != want {
				t.Errorf("%s: says %q %v, want %v:\n%.2000s", what, s, !want, want, got)
			}
		}
	}

	if !hidden() {
		t.Fatal("request archive should default to off")
	}
	if code, b := do("POST", "/api/settings/archive", `{"on":true}`); code != 200 {
		t.Fatal(b)
	}
	before := ask("the first secret question")
	if hidden() {
		t.Fatal("out of gateway mode: request content hidden")
	}
	shows("out of gateway mode", before, true)

	// magpie web's page in gateway mode: none of it, from what was kept
	// before or from a request now, while the call is listed still
	webPage.Store(true)
	if code, b := do("POST", "/api/settings/gateway-mode", `{"mode":"on"}`); code != http.StatusOK {
		t.Fatalf("gateway mode: %d %s", code, b)
	}
	if hidden() {
		t.Fatal("gateway mode changed archive choice")
	}
	if code, b := do("POST", "/api/settings/archive", `{"on":false}`); code != 200 {
		t.Fatal(b)
	}
	if !hidden() {
		t.Fatal("gateway mode: archive still on")
	}
	shows("gateway mode, kept before", before, false)
	now := ask("the second secret question")
	shows("gateway mode", now, false)
	var calls []gateway.Call
	for _, c := range s.Recent() {
		if c.Route == now {
			calls = append(calls, c)
		}
	}
	if len(calls) != 1 || calls[0].Model == "" || calls[0].Status != 200 || calls[0].Usage.Input == 0 || calls[0].RequestBody != "" || calls[0].ResponseBody != "" {
		t.Fatalf("gateway mode: the call, without its bodies: %+v", calls)
	}

	// the admin turns it on in Settings › Privacy & Security: shown from then on,
	// and kept on through a save that doesn't send it
	if code, b := do("POST", "/api/settings/archive", `{"on":true}`); code != http.StatusOK {
		t.Fatalf("turn on: %d %s", code, b)
	}
	if code, b := do("POST", "/api/settings", `{"theme":"dark"}`); code != http.StatusOK {
		t.Fatalf("save: %d %s", code, b)
	}
	if hidden() {
		t.Fatal("turned on: request content hidden")
	}
	shows("turned on in gateway mode", ask("the third secret question"), true)

	// and off again
	if code, b := do("POST", "/api/settings/archive", `{"on":false}`); code != http.StatusOK {
		t.Fatalf("turn off: %d %s", code, b)
	}
	if !hidden() {
		t.Fatal("turned off: request content shown")
	}
	shows("turned off in gateway mode", ask("the fourth secret question"), false)
}
