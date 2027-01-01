package gateway

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

func TestHubKeepsThisComputersOwnServersHere(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{
		{Name: "magpie-browser", HereOnly: true, Program: true},
		{Name: "magpie-image", HereOnly: true, Program: true},
		{Name: "home-magpie", HereOnly: true},
		{Name: "shell", Program: true},
		{Name: "docs"},
	}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"": tools}, servers: map[string][]HubServer{"": servers}}
	gw := withHub(f)
	h := lanGuard(gw.Handler())
	keys, secrets := newCaller(t, "Full", "Narrow")
	if _, err := access.Update("models-key", access.Change{Key: keys[1].ID, Models: []string{"some/model"}}); err != nil {
		t.Fatal(err)
	}
	const there = "192.0.2.7:4000"
	listed := func(addr string, hdr ...string) []string {
		t.Helper()
		m := readMCP(t, hubPostAt(h, HubMCPAll, addr, toolsList, hdr...))
		var out []string
		for _, t := range m.Result.Tools {
			if t.Name != hubCodeTool { // the servers given; run_code is the router's own
				out = append(out, strings.TrimSuffix(t.Name, hubSep+"do"))
			}
		}
		slices.Sort(out)
		return out
	}
	full := []string{"Authorization", "Bearer " + secrets[0]}
	narrow := []string{"Authorization", "Bearer " + secrets[1]}
	if got, want := listed(here), []string{"docs", "home-magpie", "magpie-browser", "magpie-image", "shell"}; !slices.Equal(got, want) {
		t.Errorf("this computer is given %v, want %v", got, want)
	}
	for _, auth := range [][]string{full, narrow} {
		for _, body := range []string{toolsList, toolsCall("docs"+hubSep+"do", "{}"), toolsCall("shell"+hubSep+"do", "{}")} {
			if w := hubPostAt(h, HubMCPAll, there, body, auth...); w.Code != http.StatusNotFound {
				t.Errorf("remote: %d", w.Code)
			}
			if w := hubPostAt(h, HubMCPAll, here, body, append([]string{"X-Forwarded-For", "203.0.113.9"}, auth...)...); w.Code != http.StatusNotFound {
				t.Errorf("proxied: %d", w.Code)
			}
		}
	}
	if got := f.ran(); len(got) != 0 {
		t.Fatalf("ran for a remote caller: %q", got)
	}
}

// Alma's MCP client is Node's fetch: Sec-Fetch-Mode: cors, no Origin, no
// Sec-Fetch-Site, no browser agent. It is this computer's own agent and is
// given magpie's image server (the Alma report, chang_lochuan on X). A web
// page, whatever Origin a browser can send it with, still isn't, with no
// key.
func TestHubGivesAlmaItsHereOnlyServersNotAPage(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{{Name: "magpie-image", HereOnly: true, Program: true}, {Name: "magpie-vision"}}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"alma": tools}, servers: map[string][]HubServer{"alma": servers}}
	gw := withHub(f)
	h := lanGuard(gw.Handler())
	listed := func(host string, hdr ...string) (int, []string) {
		t.Helper()
		w := hubPostAt(h, HubMCPPath+"alma", here, toolsList, hdr...)
		if host != "" {
			r := httptest.NewRequest(http.MethodPost, HubMCPPath+"alma", strings.NewReader(toolsList))
			r.RemoteAddr, r.Host = here, host
			for i := 0; i+1 < len(hdr); i += 2 {
				r.Header.Set(hdr[i], hdr[i+1])
			}
			w = httptest.NewRecorder()
			h.ServeHTTP(w, r)
		}
		if w.Code != http.StatusOK {
			return w.Code, nil
		}
		var out []string
		for _, x := range readMCP(t, w).Result.Tools {
			if x.Name != hubCodeTool { // the servers given; run_code is the router's own
				out = append(out, strings.TrimSuffix(x.Name, hubSep+"do"))
			}
		}
		slices.Sort(out)
		return w.Code, out
	}
	if code, got := listed("", "Sec-Fetch-Mode", "cors", "User-Agent", "node"); code != 200 || !slices.Equal(got, []string{"magpie-image", "magpie-vision"}) {
		t.Errorf("Alma's fetch is given %d %v", code, got)
	}
	pages := [][]string{
		{"Origin", "null"},
		{"Origin", "null", "Sec-Fetch-Mode", "cors"},
		{"Origin", "https://evil.example", "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "cors"},
		{"Origin", "http://localhost:5173", "Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "cors"},
		{"Origin", "http://evil.localhost:3425", "Sec-Fetch-Site", "same-site", "Sec-Fetch-Mode", "cors"},
		{"Origin", "http://tauri.localhost", "Sec-Fetch-Mode", "cors"},
		{"Origin", "app://obsidian.md", "Sec-Fetch-Mode", "cors"},
		{"Origin", "chrome-extension://abcdefghijklmnopabcdefghijklmnop", "Sec-Fetch-Mode", "cors"},
		{"Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "no-cors"},
		{"Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "navigate"},
		{"User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15"},
		{"User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15", "Sec-Fetch-Mode", "cors"},
	}
	for _, hdr := range pages {
		if _, got := listed("", hdr...); slices.Contains(got, "magpie-image") {
			t.Errorf("a page %v is given %v", hdr, got)
		}
		w := hubPostAt(h, HubMCPPath+"alma", here, toolsCall("magpie-image"+hubSep+"do", `{}`), hdr...)
		if w.Code == http.StatusOK {
			if m := readMCP(t, w); m.Error == nil && !m.Result.IsError {
				t.Errorf("a page %v ran magpie-image", hdr)
			}
		}
	}
	// a page rebound to 127.0.0.1 under its own name, with and without an Origin
	for _, hdr := range [][]string{{"Origin", "http://rebind.example:3425", "Sec-Fetch-Site", "same-origin"}, {"Sec-Fetch-Mode", "cors", "User-Agent", "Mozilla/5.0"}, {"Origin", "http://rebind.example:3425"}} {
		if _, got := listed("rebind.example:3425", hdr...); slices.Contains(got, "magpie-image") {
			t.Errorf("a rebound page %v is given %v", hdr, got)
		}
	}
	if got := f.ran(); len(got) != 0 {
		t.Fatalf("ran for a page: %q", got)
	}
}

func TestHubSaysWhatItHoldsBack(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{
		{Name: "magpie-image", HereOnly: true, Program: true},
		{Name: "shell", Program: true},
		{Name: "fs", Program: true},
		{Name: "docs"},
	}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"": tools}, servers: map[string][]HubServer{"": servers}}
	gw := withHub(f)
	h := lanGuard(gw.Handler())
	keys, secrets := newCaller(t, "Full", "Narrow", "Docs")
	if _, err := access.Update("models-key", access.Change{Key: keys[1].ID, Models: []string{"some/model"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Update("mcp-key", access.Change{Key: keys[2].ID, MCP: []string{"docs"}}); err != nil {
		t.Fatal(err)
	}
	const init = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	say := func(addr string, hdr ...string) string {
		t.Helper()
		var m struct{ Result struct{ Instructions string } }
		if err := json.Unmarshal(hubPostAt(h, HubMCPAll, addr, init, hdr...).Body.Bytes(), &m); err != nil {
			t.Fatal(err)
		}
		return m.Result.Instructions
	}
	auth := func(i int) []string { return []string{"Authorization", "Bearer " + secrets[i]} }
	if s := say(here); strings.Contains(s, "Not given") || strings.Contains(s, "left out") {
		t.Errorf("this computer is told of servers held back: %q", s)
	}
	for _, i := range []int{0, 1} {
		if s := say(here, auth(i)...); strings.Contains(s, "Not given") || strings.Contains(s, "left out") {
			t.Errorf("local key: %s", s)
		}
	}
	docs := say(here, auth(2)...)
	if !strings.Contains(docs, "may use only some MCP servers here; 3 more are left out.") {
		t.Errorf("the docs key isn't told how many are left out:\n%s", docs)
	}
	for _, s := range servers[:len(servers)-1] {
		if strings.Contains(docs, s.Name) {
			t.Errorf("the docs key is told the name of %s, which it may not use:\n%s", s.Name, docs)
		}
	}
	m := readMCP(t, hubPostAt(h, HubMCPAll, here, toolsCall("shell"+hubSep+"do", "{}"), auth(2)...))
	if m.Error == nil && !m.Result.IsError {
		t.Error("docs-only key ran shell")
	}
	if got := f.ran(); len(got) != 0 {
		t.Fatalf("ran for a caller not given them: %q", got)
	}
}

// PI-Desktop's MCP client is Electron's net.fetch (PI-Desktop 0.24,
// network-proxy.ts installMainFetch): with no origin given, Chromium sends
// Sec-Fetch-Site: none, Sec-Fetch-Mode: no-cors, Sec-Fetch-Dest: empty and
// the app's Mozilla/ agent, and the app can't take any of them off
// (Nameinvalid on Discord, #5522). With the hub key magpie wrote into its
// entry (HubKey) it is this computer's own agent and is given local-notes
// and magpie-sessions. Without the key, with a wrong one, from elsewhere,
// or with any Origin a browser can send, it is a page's and isn't.
func TestHubGivesPIDesktopItsHereOnlyServersByTheHubKey(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{
		{Name: "local-notes", HereOnly: true, Program: true},
		{Name: "magpie-sessions", HereOnly: true, Program: true},
		{Name: "docs"},
	}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"pi-desktop": tools}, servers: map[string][]HubServer{"pi-desktop": servers}}
	gw := withHub(f)
	h := lanGuard(gw.Handler())
	path := HubMCPPath + "pi-desktop"
	listed := func(addr string, hdr ...string) (int, []string) {
		t.Helper()
		w := hubPostAt(h, path, addr, toolsList, hdr...)
		if w.Code != http.StatusOK {
			return w.Code, nil
		}
		var out []string
		for _, x := range readMCP(t, w).Result.Tools {
			if x.Name != hubCodeTool { // the servers given; run_code is the router's own
				out = append(out, strings.TrimSuffix(x.Name, hubSep+"do"))
			}
		}
		slices.Sort(out)
		return w.Code, out
	}
	key := HubKey()
	if len(key) != 64 {
		t.Fatalf("hub key %q", key)
	}
	if key == SelfProof("magpie mcp hub key\x00") || key == SelfProof("megapie mcp hub key") {
		t.Fatal("the hub key is an answer GET /?self= gives anyone")
	}
	electron := []string{
		"User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) PI-Desktop/0.24.0 Chrome/140.0.7339.133 Electron/38.2.0 Safari/537.36",
		"Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "no-cors", "Sec-Fetch-Dest", "empty",
	}
	keyed := append(slices.Clone(electron), HubKeyHeader, key)
	all := []string{"docs", "local-notes", "magpie-sessions"}
	if code, got := listed(here, keyed...); code != 200 || !slices.Equal(got, all) {
		t.Errorf("PI-Desktop with the hub key is given %d %v, want %v", code, got, all)
	}
	for _, name := range []string{"local-notes", "magpie-sessions"} {
		m := readMCP(t, hubPostAt(h, path, here, toolsCall(name+hubSep+"do", `{}`), keyed...))
		if m.Error != nil || m.Result.IsError {
			t.Errorf("%s for PI-Desktop with the hub key: %+v", name, m)
		}
	}
	if got := f.ran(); len(got) != 2 {
		t.Fatalf("ran %q, want local-notes and magpie-sessions", got)
	}
	pages := [][]string{
		electron, // no key
		append(slices.Clone(electron), HubKeyHeader, strings.Repeat("0", 64)),
		append(slices.Clone(electron), HubKeyHeader, SelfProof("magpie mcp hub key\x00")),
		{"Sec-Fetch-Site", "none", "Sec-Fetch-Mode", "navigate"},
		{"User-Agent", "Mozilla/5.0 (Macintosh) AppleWebKit/605.1.15 Safari/605.1.15"},
	}
	// every Origin a browser can send, each with the key too: a page's
	// POST always carries one, and with it the key lets nothing in
	for _, o := range []string{"null", "https://evil.example", "http://localhost:5173", "http://evil.localhost:3425", "http://tauri.localhost", "app://pi-desktop", "file://", "chrome-extension://abcdefghijklmnopabcdefghijklmnop"} {
		pages = append(pages,
			[]string{"Origin", o, "Sec-Fetch-Site", "cross-site", "Sec-Fetch-Mode", "cors"},
			append([]string{"Origin", o}, keyed...))
	}
	for _, hdr := range pages {
		// the hub's own rule, not only the guards in front of it
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.RemoteAddr, r.Host = here, "127.0.0.1:3425"
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		if !hubFromPage(r) {
			t.Errorf("hubFromPage(%v) = false", hdr)
		}
		if _, got := listed(here, hdr...); slices.Contains(got, "local-notes") || slices.Contains(got, "magpie-sessions") {
			t.Errorf("a page %v is given %v", hdr, got)
		}
		for _, name := range []string{"local-notes", "magpie-sessions"} {
			w := hubPostAt(h, path, here, toolsCall(name+hubSep+"do", `{}`), hdr...)
			if w.Code == http.StatusOK {
				if m := readMCP(t, w); m.Error == nil && !m.Result.IsError {
					t.Errorf("a page %v ran %s", hdr, name)
				}
			}
		}
	}
	// the key is this computer's: from another one, or through a proxy
	// here, it vouches for nothing
	const there = "192.0.2.7:4000"
	if _, got := listed(there, keyed...); slices.Contains(got, "local-notes") || slices.Contains(got, "magpie-sessions") {
		t.Errorf("the hub key from elsewhere is given %v", got)
	}
	if _, got := listed(here, append([]string{"X-Forwarded-For", "203.0.113.9"}, keyed...)...); slices.Contains(got, "local-notes") || slices.Contains(got, "magpie-sessions") {
		t.Errorf("the hub key through a proxy is given %v", got)
	}
	// a page rebound to 127.0.0.1 under its own name, key or none
	for _, hdr := range [][]string{electron, keyed} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader(toolsList))
		r.RemoteAddr, r.Host = here, "rebind.example:3425"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code == http.StatusOK && strings.Contains(w.Body.String(), "local-notes") {
			t.Errorf("a rebound page %v is given local notes: %s", hdr[len(hdr)-2:], w.Body.String())
		}
	}
	if got := f.ran(); len(got) != 2 {
		t.Fatalf("ran for a page: %q", got)
	}
}

func TestHubRemoteExplicitTools(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	f := &fakeHub{on: true, servers: map[string][]HubServer{"": {
		{Name: "docs"}, {Name: "files"}, {Name: "private", HereOnly: true},
	}}, tools: map[string][]HubTool{"": {
		{Server: "docs", Tool: "read", Spec: hubSpec("read")},
		{Server: "docs", Tool: "write", Spec: hubSpec("write")},
		{Server: "files", Tool: "read", Spec: hubSpec("read")},
		{Server: "private", Tool: "run", Spec: hubSpec("run")},
	}}}
	gw := withHub(f)
	h := lanGuard(gw.Handler())
	keys, secrets := newCaller(t, "Reader")
	auth := []string{"Authorization", "Bearer " + secrets[0]}
	set := func(names ...string) {
		t.Helper()
		if _, err := access.Update("mcp-key", access.Change{Key: keys[0].ID, MCP: names}); err != nil {
			t.Fatal(err)
		}
	}
	const there = "192.0.2.7:4000"
	read := toolsCall("docs__read", "{}")
	set("docs/read", "private")
	for _, path := range []string{"/mcp/docs", "/mcp/run/docs", SettingsMCPPath, HubMCPPath + "claude", OwnMCPPath, MCPReconnectPath} {
		if w := hubPostAt(h, path, there, read, auth...); w.Code != http.StatusNotFound {
			t.Errorf("remote access to %s: %d", path, w.Code)
		}
	}
	for _, name := range []string{"docs__write", "files__read", "private__run", hubCodeTool} {
		w := hubPostAt(h, HubMCPAll, there, toolsCall(name, "{}"), auth...)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "unknown tool "+name) {
			t.Errorf("remote %s: %d %.200s", name, w.Code, w.Body)
		}
	}
	if got := f.ran(); len(got) != 0 {
		t.Fatalf("ran a forbidden tool: %q", got)
	}
	if got := listedNames(t, readMCP(t, hubPostAt(h, HubMCPAll, there, toolsList, auth...))); !slices.Equal(got, []string{"docs__read"}) {
		t.Errorf("remote list: %v", got)
	}
	if w := hubPostAt(h, HubMCPAll, there, read, auth...); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ran docs read") {
		t.Errorf("remote read: %d %.200s", w.Code, w.Body)
	}
	if _, err := access.Update("access-key", access.Change{Key: keys[0].ID, ReadOnly: true}); err != nil {
		t.Fatal(err)
	}
	if w := hubPostAt(h, HubMCPAll, there, read, auth...); w.Code != http.StatusNotFound {
		t.Errorf("read-only key: %d", w.Code)
	}
	if _, err := access.Update("access-key", access.Change{Key: keys[0].ID}); err != nil {
		t.Fatal(err)
	}
	set()
	if w := hubPostAt(h, HubMCPAll, there, read, auth...); w.Code != http.StatusNotFound {
		t.Errorf("cleared selection: %d", w.Code)
	}
	if got := f.ran(); !slices.Equal(got, []string{" docs read {}"}) {
		t.Errorf("ran %q", got)
	}
	if w := hubPostAt(h, HubMCPAll, here, toolsCall("private__run", "{}"), auth...); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "ran private run") {
		t.Errorf("local call after clearing: %d %.200s", w.Code, w.Body)
	}
}

// A gateway key held to a budget, models or accounts is refused MegaPie's
// settings server at its own address (TestSettingsMCPRefusesAHeldKey), and
// the router, which reaches that server with MegaPie's own key, holds it to
// the same: the server isn't listed for it nor run by a call, through
// call_tool or by a script, and the key is told why. The other servers here
// are its as before.
func TestHubKeepsSettingsFromAHeldKey(t *testing.T) {
	fresh(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	t.Setenv("MAGPIE_TRUST_PROXY", "")
	servers := []HubServer{{Name: "conf", HereOnly: true, Program: true, Settings: true}, {Name: "shell", Program: true}}
	var tools []HubTool
	for _, s := range servers {
		tools = append(tools, HubTool{Server: s.Name, Tool: "do", Spec: hubSpec("do")})
	}
	f := &fakeHub{on: true, tools: map[string][]HubTool{"": tools}, servers: map[string][]HubServer{"": servers}}
	h := lanGuard(withHub(f).Handler())
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "sk-A", Chat: "http://127.0.0.1:9", Models: []string{"m"}}); err != nil {
		t.Fatal(err)
	}
	keys, secrets := newCaller(t, "Full", "Models", "Budget", "Accounts")
	for i, c := range []struct {
		what string
		to   access.Change
	}{
		1: {"models-key", access.Change{Models: []string{"some/model"}}},
		2: {"limit-key", access.Change{Limit: &access.Limit{Period: "day", Tokens: 1000}}},
		3: {"accounts-key", access.Change{Accounts: []string{"relay/" + provider.KeyID("sk-A")}}},
	} {
		if c.what == "" {
			continue
		}
		c.to.Key = keys[i].ID
		if _, err := access.Update(c.what, c.to); err != nil {
			t.Fatal(err)
		}
	}
	calls := []string{
		toolsCall("conf"+hubSep+"do", "{}"),
		toolsCall(hubCallTool, `{"name":"conf__do","arguments":{}}`),
		toolsCall(hubCodeTool, `{"code":"return await tools.conf__do({})"}`),
	}
	const init = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18"}}`
	for i, k := range keys {
		auth := []string{"Authorization", "Bearer " + secrets[i]}
		var got []string
		for _, x := range readMCP(t, hubPostAt(h, HubMCPAll, here, toolsList, auth...)).Result.Tools {
			if x.Name != hubCodeTool {
				got = append(got, x.Name)
			}
		}
		want := []string{"shell__do"}
		if k.Name == "Full" {
			want = []string{"conf__do", "shell__do"}
		}
		if slices.Sort(got); !slices.Equal(got, want) {
			t.Errorf("%s is given %v, want %v", k.Name, got, want)
		}
		before := len(f.ran())
		for _, body := range calls {
			m := readMCP(t, hubPostAt(h, HubMCPAll, here, body, auth...))
			if refused := m.Error != nil || m.Result.IsError; refused == (k.Name == "Full") {
				t.Errorf("%s: %s: %+v", k.Name, body, m)
			}
		}
		if n := len(f.ran()) - before; n != 0 && k.Name != "Full" {
			t.Errorf("%s ran the settings server %d times", k.Name, n)
		}
		say := hubPostAt(h, HubMCPAll, here, init, auth...).Body.String()
		if told := strings.Contains(say, "Not given to this caller: conf. This gateway key is held to a budget, models or accounts"); told == (k.Name == "Full") {
			t.Errorf("%s is told: %s", k.Name, say)
		}
	}
	if m := readMCP(t, hubPostAt(h, HubMCPAll, here, calls[0])); m.Error != nil || m.Result.IsError {
		t.Errorf("an agent here with no key of its own: %+v", m)
	}
}
