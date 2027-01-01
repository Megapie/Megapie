package gui

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

// /api/state's settings, polled after nearly every click, carry none of
// the credentials /api/settings keeps on disk: a legacy proxy password,
// the LAN key and the GitHub token.
func TestStateSendsNoCredentials(t *testing.T) {
	sandboxHome(t)
	const pass, lan, gh = "hunter2-proxy-pass", "sk-magpie-statelanstatelanstatelan0123", "ghp_statetokenstatetoken0123"
	h := Handler(nil, nil)
	call := func(method, path, body string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != 200 {
			t.Fatalf("%s %d %s", path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	s := settings.Load()
	s.LANKey, s.GitHubToken = lan, gh
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(settings.Path())
	if err != nil {
		t.Fatal(err)
	}
	var data map[string]json.RawMessage
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	data["proxies"] = json.RawMessage(`[{"name":"Office","url":"http://10.0.0.1:8080","user":"me","pass":"` + pass + `"}]`)
	raw, err = json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.Path(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/api/state", "/api/state?panel=1", "/api/state?last=1"} {
		body := call("GET", path, "")
		if path == "/api/state?last=1" && body == "null\n" {
			t.Fatal("no state was kept for the next start")
		}
		for _, secret := range []string{pass, lan, gh} {
			if strings.Contains(body, secret) {
				t.Errorf("%s carries %q", path, secret)
			}
		}
	}
	if s := settings.Load(); s.LANKey != lan || s.GitHubToken != gh {
		t.Fatal("the credentials on disk were changed")
	}
}
