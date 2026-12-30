package gateway

import (
	"cmp"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestQoderSessionComesFromHeaders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("QODER_CONFIG_DIR", home)
	t.Setenv("QODERCN_CONFIG_DIR", home)
	writeAt(t, filepath.Join(home, "projects", "project", "local.jsonl"),
		`{"type":"user","sessionId":"local","humanInput":{"text":"same prompt"}}`+"\n")
	const body = `{"model":"fake/m1","messages":[{"role":"user","content":"same prompt"}],"max_tokens":32,"stream":true}`
	for _, tc := range []struct{ agent, path, native, override string }{
		{"qoder", "/v1/chat/completions", "", ""},
		{"qoder-cn", "/v1/messages", "", ""},
		{"pi", "/v1/chat/completions", "", ""},
		{"qoder", "/v1/chat/completions", "client", ""},
		{"qoder-cn", "/v1/messages", "", "explicit"},
		{"qoder", "/v1/chat/completions", "client", "explicit"},
	} {
		t.Run(tc.agent+"/"+cmp.Or(tc.override, tc.native, "unnamed"), func(t *testing.T) {
			setup(t, provider.Chat, &fake{t: t, reply: deepseekReply})
			s := New()
			r := httptest.NewRequest("POST", tc.path, strings.NewReader(body))
			r.RemoteAddr = "127.0.0.1:50123"
			r.Header.Set("Authorization", "Bearer "+TokenFor(tc.agent))
			r.Header.Set("Content-Type", "application/json")
			if tc.native != "" {
				r.Header.Set("session-id", tc.native)
			}
			want := cmp.Or(tc.override, tc.native)
			if tc.override != "" {
				r.Header.Set(SessionHeader, tc.override)
			}
			w := httptest.NewRecorder()
			s.Handler().ServeHTTP(w, r)
			if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"ok"`) {
				t.Fatalf("response %d: %s", w.Code, w.Body.String())
			}
			row := lastRecord(t)
			route := newestRoute(s)
			if got := w.Header().Get(SessionHeader); got != want || route.Session != want || row.Session != want || row.NativeSession != tc.native {
				t.Errorf("reply %q, route %q, usage %q, native %q; want %q, native %q", got, route.Session, row.Session, row.NativeSession, want, tc.native)
			}
		})
	}
}
