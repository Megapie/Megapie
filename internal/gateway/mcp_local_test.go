package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestSharedGatewayKeepsLibraryLocal(t *testing.T) {
	fresh(t)
	gw := withHub(&fakeHub{on: true, tools: map[string][]HubTool{"": {{Server: "local", Tool: "run", Spec: hubSpec("run")}}}})
	_, keys := newCaller(t, "Full")
	h := lanGuard(gw.Handler())
	call := func(method, path, addr string, proxy bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(toolsList))
		r.Header.Set("Authorization", "Bearer "+keys[0])
		r.RemoteAddr = addr
		if proxy {
			r.Header.Set("CF-Connecting-IP", "192.0.2.7")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	for _, proxy := range []bool{false, true} {
		addr := "192.0.2.7:4000"
		if proxy {
			addr = "127.0.0.1:4000"
		}
		for _, q := range []struct{ method, path string }{
			{"POST", HubMCPAll},
			{"POST", HubMCPPath + "codex"},
			{"POST", "/mcp/docs"},
			{"POST", "/mcp/run/docs"},
			{"POST", SettingsMCPPath},
			{"GET", OwnMCPPath},
			{"POST", MCPReconnectPath},
			{"GET", "/v1/magpie/library"},
			{"GET", "/v1/magpie/skills/pull.sh"},
			{"GET", "/v1/magpie/skills.tar.gz"},
		} {
			w := call(q.method, q.path, addr, proxy)
			if w.Code != http.StatusNotFound && w.Code != http.StatusForbidden {
				t.Errorf("proxy=%t %s returned %d", proxy, q.path, w.Code)
			}
		}
		for _, p := range []string{"/v1", "/v1/models"} {
			w := call("GET", p, addr, proxy)
			if w.Code != http.StatusOK || strings.Contains(w.Body.String(), "/mcp") || strings.Contains(w.Body.String(), "mcp_hub") {
				t.Errorf("proxy=%t %s status=%d or MCP advertised", proxy, p, w.Code)
			}
		}
	}
	w := call("POST", HubMCPAll, "127.0.0.1:4000", false)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "local__run") {
		t.Fatalf("local tools: %d %s", w.Code, w.Body)
	}
}
