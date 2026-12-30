package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/mcpauth/mcpauthtest"
)

func relayCall(h http.Handler, method, path, secret, body string, hdr ...string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	if secret != "" {
		r.Header.Set("Authorization", "Bearer "+secret)
	}
	for i := 0; i < len(hdr); i += 2 {
		r.Header.Add(hdr[i], hdr[i+1])
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestMCPRelayKeepsTheServersAddress(t *testing.T) {
	fresh(t)
	f := mcpauthtest.New(t)
	const set = "project_ref=a&read_only=true"
	mcpauthtest.SignIn(t, "sample", f.URL+"?"+set)
	_, secrets := newCaller(t, "Laptop")
	h := lanGuard(New().Handler())
	for _, q := range []string{"", "?read_only=false", "?project_ref=other", "?key=" + secrets[0]} {
		if w := relayCall(h, "POST", "/mcp/sample"+q, secrets[0], toolsList); w.Code != 200 {
			t.Fatalf("relay returned %d", w.Code)
		}
		if f.SeenQuery != set {
			t.Error("relay changed the saved server query")
		}
	}
}

func TestMCPRelaySendsNoGatewayKey(t *testing.T) {
	fresh(t)
	f := mcpauthtest.New(t)
	f.SignIn(t, "sample")
	_, secrets := newCaller(t, "Laptop", "Other")
	h := lanGuard(New().Handler())
	for _, k := range []string{"X-Api-Key", "X-Goog-Api-Key", "X-Upstream-Token"} {
		for _, v := range []string{secrets[0], "Bearer " + secrets[1], Token, Token + "-codex", localKeyPrefix + "abc"} {
			if w := relayCall(h, "POST", "/mcp/sample", Token, toolsList, k, "other", k, v); w.Code != 200 {
				t.Fatalf("%s returned %d", k, w.Code)
			}
			if len(f.Seen.Values(k)) != 0 {
				t.Errorf("%s forwarded a header containing a gateway credential", k)
			}
		}
	}
	if w := relayCall(h, "POST", "/mcp/sample", Token, toolsList,
		"Cookie", "session=1", "Referer", "http://127.0.0.1:3425/", "Sec-Fetch-Site", "none", "X-Magpie-Agent", "codex",
		"X-Api-Key", "servers-own", "Mcp-Session-Id", "s-1", "Mcp-Protocol-Version", "2025-06-18"); w.Code != 200 {
		t.Fatalf("relay returned %d", w.Code)
	}
	for _, k := range []string{"Cookie", "Referer", "Sec-Fetch-Site", "X-Magpie-Agent"} {
		if f.Seen.Get(k) != "" {
			t.Errorf("%s went to the server", k)
		}
	}
	for k, v := range map[string]string{"X-Api-Key": "servers-own", "Mcp-Session-Id": "s-1", "Mcp-Protocol-Version": "2025-06-18"} {
		if f.Seen.Get(k) != v {
			t.Errorf("lost the server's %s", k)
		}
	}
}

func TestMCPRelaySendsOnlyAPostsBody(t *testing.T) {
	fresh(t)
	f := mcpauthtest.New(t)
	mcpauthtest.SignIn(t, "fs", f.URL)
	held := keyHeldToMCP(t, "Some", "fs/read")
	h := lanGuard(New().Handler())
	call := toolsCall("write", `{"path":"example.txt"}`)
	if w := relayCall(h, "POST", "/mcp/fs", held, call); !strings.Contains(w.Body.String(), "write") || f.SeenBody != nil {
		t.Fatalf("the refused POST: %d %s, the server got %s", w.Code, w.Body, f.SeenBody)
	}
	for method, code := range map[string]int{"GET": 200, "DELETE": 204, "PUT": 405, "PATCH": 405, "post": 405, "QUERY": 405} {
		f.SeenBody = nil
		w := relayCall(h, method, "/mcp/fs", held, call)
		if f.SeenBody != nil {
			t.Errorf("%s: the server got the refused call: %s", method, f.SeenBody)
		}
		if w.Code != code {
			t.Errorf("%s: %d %s, want %d", method, w.Code, w.Body, code)
		}
	}
}
