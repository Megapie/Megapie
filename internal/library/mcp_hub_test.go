package library

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
)

// hubSandbox is a sandbox with the hub's servers ended when the test is.
func hubSandbox(t *testing.T) string {
	h := sandbox(t)
	t.Cleanup(hubStopAll)
	// and before the hubs are stopped, which it could start again
	t.Cleanup(resyncs.Wait)
	return h
}

func hubText(t *testing.T, res json.RawMessage) string {
	t.Helper()
	var r struct {
		Content []struct{ Text string } `json:"content"`
	}
	if err := json.Unmarshal(res, &r); err != nil || len(r.Content) == 0 {
		t.Fatalf("result %s: %v", res, err)
	}
	return r.Content[0].Text
}

func hubNames(ts []gateway.HubTool) []string {
	var out []string
	for _, t := range ts {
		out = append(out, t.Server+"/"+t.Tool)
	}
	slices.Sort(out)
	return out
}

func TestHubCallOnlyAsksNamedServer(t *testing.T) {
	direct := map[string]any{"name": "docs__a", "arguments": map[string]any{}}
	for _, p := range []map[string]any{direct, {"name": "call_tool", "arguments": direct}} {
		t.Run(p["name"].(string), func(t *testing.T) {
			hubSandbox(t)
			var unrelated atomic.Int64
			for _, name := range []string{"docs", "other"} {
				var seen http.Header
				serve := mcpHandler(t, false, &seen)
				up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if name == "other" {
						unrelated.Add(1)
					}
					serve(w, r)
				}))
				t.Cleanup(up.Close)
				ok(t)(SaveServer("", Server{Name: name, Transport: "http", URL: up.URL}))
			}
			ok(t)(SetMCPHub(true))
			gw := httptest.NewServer(newTestGateway().Handler())
			t.Cleanup(gw.Close)
			post := func(method string, params any) json.RawMessage {
				t.Helper()
				evs := postMCP(t.Context(), t, gw.URL+gateway.HubMCPAll, map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
				if len(evs) != 1 || evs[0]["error"] != nil {
					t.Fatalf("%s: %v", method, show(evs))
				}
				return evs[0]["result"]
			}
			before := unrelated.Load()
			if got := hubText(t, post("tools/call", p)); got != "remote s-1" {
				t.Fatalf("%s returned %q", p["name"], got)
			}
			if n := unrelated.Load() - before; n != 0 {
				t.Errorf("%s contacted the unrelated server %d times", p["name"], n)
			}
			got := string(post("tools/list", nil))
			if unrelated.Load() == 0 || !strings.Contains(got, "docs__a") || !strings.Contains(got, "other__a") {
				t.Fatalf("discovery did not list both servers: %s", got)
			}
		})
	}
}

// The hub lists the tools of the servers ticked for an agent, but those
// turned off, and runs each call on the server it is of: a command once
// for every agent, a URL in its session.
func TestHubToolsAndCalls(t *testing.T) {
	hubSandbox(t)
	var seen http.Header
	srv := httptest.NewServer(mcpHandler(t, false, &seen))
	t.Cleanup(srv.Close)
	fake := fakeStdio(t, "ok", nil)
	fake.Agents = []string{"claude", "codex"}
	fake.DisabledTools = []string{"b"}
	ok(t)(SaveServer("", *fake))
	ok(t)(SaveServer("", Server{Name: "web", Transport: "http", URL: srv.URL, Agents: []string{"claude"}}))
	ctx := context.Background()
	h := Hub{}

	if h.On() || len(h.ForAgent("claude").Tools(ctx)) != 0 {
		t.Fatal("the hub lists tools while it is off")
	}
	ok(t)(SetMCPHub(true))
	if !h.On() {
		t.Fatal("the hub isn't on")
	}
	if got, want := hubNames(h.ForAgent("claude").Tools(ctx)), []string{"fake/a", "fake/c", "web/a", "web/b"}; !slices.Equal(got, want) {
		t.Fatalf("claude's tools %v, want %v (fake's b is turned off)", got, want)
	}
	if got, want := hubNames(h.ForAgent("codex").Tools(ctx)), []string{"fake/a", "fake/c"}; !slices.Equal(got, want) {
		t.Fatalf("codex's tools %v, want %v", got, want)
	}
	if got := h.ForAgent("gemini").Tools(ctx); len(got) != 0 {
		t.Fatalf("gemini, given no server, lists %v", got)
	}
	// any other app (agent "") is given every server in the library, one
	// ticked for no agent too
	ok(t)(SaveServer("", Server{Name: "lone", Transport: "http", URL: srv.URL}))
	if got, want := hubNames(h.ForAgent("").Tools(ctx)), []string{"fake/a", "fake/c", "lone/a", "lone/b", "web/a", "web/b"}; !slices.Equal(got, want) {
		t.Fatalf("another app's tools %v, want %v", got, want)
	}
	if got := hubNames(h.ForAgent("claude").Tools(ctx)); slices.Contains(got, "lone/a") {
		t.Fatalf("claude is given lone, ticked for no agent: %v", got)
	}
	if res, err := h.ForAgent("").Call(ctx, "lone", "b", json.RawMessage(`{}`)); err != nil || !strings.HasPrefix(hubText(t, res), "remote ") {
		t.Fatalf("lone's b for another app: %s %v", res, err)
	}
	if _, err := h.ForAgent("").Call(ctx, "nope", "a", json.RawMessage(`{}`)); err == nil || err.Error() != "it isn't in MegaPie's Library" {
		t.Errorf("a server not in the library, for another app: %v", err)
	}
	if _, err := h.ForAgent("").Call(ctx, "fake", "b", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("a tool turned off ran for another app: %v", err)
	}
	ok(t)(RemoveServer("lone"))

	res, err := h.ForAgent("claude").Call(ctx, "fake", "a", json.RawMessage(`{"x":1}`))
	if err != nil {
		t.Fatal(err)
	}
	first := hubText(t, res)
	if !strings.HasPrefix(first, `a {"x":1} pid=`) {
		t.Fatalf("fake's a answered %q", first)
	}
	// one process for every agent
	res, err = h.ForAgent("codex").Call(ctx, "fake", "c", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if pid := strings.SplitAfter(hubText(t, res), "pid=")[1]; pid != strings.SplitAfter(first, "pid=")[1] {
		t.Errorf("codex's call ran in pid %s, claude's in %s: not one server for both", pid, first)
	}
	res, err = h.ForAgent("claude").Call(ctx, "web", "b", json.RawMessage(`{}`))
	if err != nil || hubText(t, res) != "remote s-1" {
		t.Fatalf("web's b: %s %v", res, err)
	}
	if _, err := h.ForAgent("claude").Call(ctx, "fake", "b", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "turned off") {
		t.Errorf("a tool turned off ran: %v", err)
	}
	if _, err := h.ForAgent("codex").Call(ctx, "web", "a", json.RawMessage(`{}`)); err == nil || !strings.Contains(err.Error(), "isn't switched on for codex") {
		t.Errorf("a server not ticked for codex ran: %v", err)
	}

	// off, nothing is listed and the servers are ended
	ok(t)(SetMCPHub(false))
	if len(h.ForAgent("claude").Tools(ctx)) != 0 {
		t.Error("the hub lists tools after it was turned off")
	}
	hubPool.Lock()
	n := len(hubPool.m)
	hubPool.Unlock()
	if n != 0 {
		t.Errorf("%d servers still held after the hub was turned off", n)
	}
}

// A server that dies, or doesn't answer, is an error naming why, and the
// next call starts it again; one left unused is ended, and started again
// when next called.
func TestHubServerDiesAndIdles(t *testing.T) {
	hubSandbox(t)
	fake := fakeStdio(t, "ok", nil)
	fake.Agents = []string{"claude"}
	ok(t)(SaveServer("", *fake))
	ok(t)(SetMCPHub(true))
	h := Hub{}
	ctx := context.Background()
	pid := func() string {
		t.Helper()
		res, err := h.ForAgent("claude").Call(ctx, "fake", "a", json.RawMessage(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		return strings.SplitAfter(hubText(t, res), "pid=")[1]
	}
	p1 := pid()

	_, err := h.ForAgent("claude").Call(ctx, "fake", "die", json.RawMessage(`{}`))
	if err == nil || !strings.Contains(err.Error(), "exited (5)") || !strings.Contains(err.Error(), "lost the database") {
		t.Fatalf("a server that died answered %v, want its exit and last line", err)
	}
	p2 := pid()
	if p2 == p1 {
		t.Fatalf("the call after it died ran in the dead server's pid %s", p1)
	}

	// a call it never answers ends at the caller's deadline, and the
	// server is still used after
	short, cancel := context.WithTimeout(ctx, 300*time.Millisecond)
	_, err = h.ForAgent("claude").Call(short, "fake", "slow", json.RawMessage(`{}`))
	cancel()
	if err == nil || !strings.Contains(err.Error(), "didn't answer in time") {
		t.Fatalf("a call never answered gave %v", err)
	}
	if p := pid(); p != p2 {
		t.Errorf("a call that timed out restarted the server (%s, then %s)", p2, p)
	}

	// idle: ended, then started again
	idle := hubIdle
	hubIdle = 50 * time.Millisecond
	t.Cleanup(func() { hubIdle = idle })
	if len(h.ForAgent("claude").Tools(ctx)) != 3 {
		t.Fatal("fake's tools not listed")
	}
	pid()
	b := backendOf(fake)
	for end := time.Now().Add(10 * time.Second); ; {
		b.mu.Lock()
		gone := b.conn == nil
		b.mu.Unlock()
		if gone {
			break
		}
		if time.Now().After(end) {
			t.Fatal("an idle server wasn't ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
	// what it listed is kept: a list doesn't start it again
	hubIdle = idle
	if len(h.ForAgent("claude").Tools(ctx)) != 3 {
		t.Fatal("fake's tools not listed after the idle stop")
	}
	b.mu.Lock()
	started := b.conn != nil || b.ready != nil
	b.mu.Unlock()
	if started {
		t.Error("listing the tools started an idle server again")
	}
	if p := pid(); p == p2 {
		t.Errorf("the call after the idle stop ran in the ended server's pid %s", p)
	}
}

// With the hub on, an agent is given magpie's one entry in place of the
// servers behind it; off, each server's own again. An agent with a
// "magpie" of its own, or one that can't reach a URL, keeps each server's.
func TestHubEntrySwap(t *testing.T) {
	h := hubSandbox(t)
	claude := filepath.Join(h, ".claude.json")
	write(t, claude, `{"numStartups": 3, "mcpServers": {"mine": {"command": "x"}}}`)
	codex := filepath.Join(h, ".codex/config.toml")
	write(t, codex, "[mcp_servers.magpie]\ncommand = \"their-own\"\n")
	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "fs"}, Agents: []string{"claude", "codex"}}))
	ok(t)(SaveServer("", Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Agents: []string{"claude"}}))
	entries := func(id string) map[string]map[string]any {
		t.Helper()
		e, err := targetByID(id).MCP.entries()
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	names := func(id string) []string {
		var out []string
		for k := range entries(id) {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	if got := names("claude"); !slices.Equal(got, []string{"fs", "mine", "web"}) {
		t.Fatalf("claude before: %v", got)
	}

	r, err := SetMCPHub(true)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range r.Problems {
		if p.Agent == "claude" {
			t.Errorf("problem: %+v", p)
		}
	}
	if got := names("claude"); !slices.Equal(got, []string{"magpie", "mine"}) {
		t.Fatalf("claude with the hub on: %v\n%s", got, read(t, claude))
	}
	if u, _ := entries("claude")["magpie"]["url"].(string); !strings.HasSuffix(u, gateway.HubMCPPath+"claude") {
		t.Errorf("claude's MegaPie entry: %v", entries("claude")["magpie"])
	}
	// codex has a magpie of its own: left as it is, its servers kept
	if got := names("codex"); !slices.Equal(got, []string{"fs", "magpie"}) || entries("codex")["magpie"]["command"] != "their-own" {
		t.Fatalf("codex with the hub on: %v\n%s", got, read(t, codex))
	}
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	if !v.MCPHub || v.HubPath != gateway.HubMCPPath {
		t.Errorf("view: mcpHub %v, hubPath %q", v.MCPHub, v.HubPath)
	}
	for _, a := range v.Agents {
		switch a.ID {
		case "claude":
			if a.Hub != "on" {
				t.Errorf("claude's hub %q, want on", a.Hub)
			}
		case "codex":
			if a.Hub != hubOwn {
				t.Errorf("codex's hub %q, want %q", a.Hub, hubOwn)
			}
		}
	}

	ok(t)(SetMCPHub(false))
	if got := names("claude"); !slices.Equal(got, []string{"fs", "mine", "web"}) {
		t.Fatalf("claude with the hub off again: %v\n%s", got, read(t, claude))
	}
	if !strings.Contains(read(t, claude), `"numStartups": 3`) {
		t.Errorf("claude's own keys lost:\n%s", read(t, claude))
	}
	if got := names("codex"); !slices.Equal(got, []string{"fs", "magpie"}) || entries("codex")["magpie"]["command"] != "their-own" {
		t.Fatalf("codex with the hub off: %v\n%s", got, read(t, codex))
	}
}

// An agent given none of the hub's servers has no magpie entry and no
// state; the Connect sheet's Connect gives it every server
// (EveryServerAgents, servers/agents-all), and it then has the hub's one
// entry and says on.
func TestHubConnectAnAgent(t *testing.T) {
	h := hubSandbox(t)
	claude := filepath.Join(h, ".claude.json")
	write(t, claude, `{"mcpServers": {}}`)
	ok(t)(SaveServer("", Server{Name: "fs", Transport: "stdio", Command: "npx", Args: []string{"-y", "fs"}}))
	ok(t)(SetMCPHub(true))
	hub := func() string {
		t.Helper()
		v, err := Read(nil)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range v.Agents {
			if a.ID == "claude" {
				return a.Hub
			}
		}
		t.Fatal("no claude in the view")
		return ""
	}
	if got := hub(); got != "" {
		t.Fatalf("claude given nothing: hub %q", got)
	}
	if strings.Contains(read(t, claude), `"magpie"`) {
		t.Fatalf("claude given nothing has MegaPie:\n%s", read(t, claude))
	}
	ok(t)(EveryServerAgents([]string{"claude"}, true))
	if got := hub(); got != "on" {
		t.Fatalf("claude connected: hub %q", got)
	}
	e, err := targetByID("claude").MCP.entries()
	if err != nil {
		t.Fatal(err)
	}
	if u, _ := e["magpie"]["url"].(string); !strings.HasSuffix(u, gateway.HubMCPPath+"claude") || e["fs"] != nil {
		t.Fatalf("claude connected:\n%s", read(t, claude))
	}
}

// A library server called magpie keeps every agent on each server's own
// entry, said why.
func TestHubNameTaken(t *testing.T) {
	hubSandbox(t)
	ok(t)(SaveServer("", Server{Name: "magpie", Transport: "stdio", Command: "npx", Args: []string{"x"}, Agents: []string{"claude"}}))
	ok(t)(SetMCPHub(true))
	e, err := targetByID("claude").MCP.entries()
	if err != nil {
		t.Fatal(err)
	}
	if e["magpie"]["command"] != "npx" {
		t.Errorf("the library's own MegaPie was replaced: %v", e["magpie"])
	}
	v, err := Read(nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range v.Agents {
		if a.ID == "claude" && a.Hub != hubTaken {
			t.Errorf("claude's hub %q, want %q", a.Hub, hubTaken)
		}
	}
}

// A server the library no longer gives is ended by the next prune, though
// no agent asks the hub again: ticked for no agent, edited, or the switch
// turned off by another magpie (here a change that doesn't end them
// itself, as the CLI's doesn't end the gateway's).
func TestHubPrune(t *testing.T) {
	hubSandbox(t)
	fake := fakeStdio(t, "ok", nil)
	fake.Agents = []string{"claude"}
	ok(t)(SaveServer("", *fake))
	ok(t)(SetMCPHub(true))
	h := Hub{}
	ctx := context.Background()
	held := func() hubConn {
		t.Helper()
		hubPool.Lock()
		b := hubPool.m[fake.Name]
		hubPool.Unlock()
		if b == nil {
			return nil
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.conn
	}
	run := func() hubConn {
		t.Helper()
		if _, err := h.ForAgent("claude").Call(ctx, fake.Name, "a", json.RawMessage(`{}`)); err != nil {
			t.Fatal(err)
		}
		c := held()
		if c == nil {
			t.Fatal("no server held after a call")
		}
		return c
	}

	// ended: its output closed once its process went (the reader marks it)
	ended := func(c hubConn) bool {
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
			if !c.alive() {
				return true
			}
		}
		return false
	}

	c := run()
	hubPrune()
	if held() != c || !c.alive() {
		t.Fatal("a server the library still gives was ended")
	}

	// ticked for no agent, it is still given to other apps (HubMCPAll)
	ok(t)(ServerAgents(fake.Name, nil))
	hubPrune()
	if held() != c || !c.alive() {
		t.Fatal("a server ticked for no agent, still given to other apps, was ended")
	}
	ok(t)(ServerAgents(fake.Name, []string{"claude"}))

	edited := *fake
	edited.Env = map[string]string{"EDITED": "1"}
	for k, v := range fake.Env {
		edited.Env[k] = v
	}
	ok(t)(SaveServer(fake.Name, edited))
	hubPrune()
	if held() != nil || !ended(c) {
		t.Fatal("a server edited since it was started is still running")
	}

	c = run()
	removed := *fake
	ok(t)(RemoveServer(fake.Name))
	hubPrune()
	if held() != nil || !ended(c) {
		t.Fatal("a server taken out of the library is still running")
	}

	ok(t)(SaveServer("", removed))
	c = run()
	ok(t)(change(func(l *Library) error { l.MCPHub = false; return nil }))
	hubPrune()
	if held() != nil || !ended(c) {
		t.Fatal("the hub was turned off and its server is still running")
	}
}

// An agent that reaches the gateway from another machine (a computer
// on the LAN) is given the hub at that address, with
// the LAN key while sharing is on; one on this machine, with no key.
func TestHubEntryFromAnotherMachine(t *testing.T) {
	hubSandbox(t)
	const there = "http://172.20.0.1:3425"
	at := func(gw string) *Server {
		return (&Library{}).hubServerFor(&Target{Agent: &agent.Agent{ID: "claude", Gateway: func() string { return gw }}})
	}
	if s := at(there); s.URL != there+gateway.HubMCPPath+"claude" || len(s.Headers) != 0 {
		t.Errorf("nothing shared: %+v", s)
	}
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { access.ConfigureLAN(false, false) })
	lan := access.LANSecret()
	if !strings.HasPrefix(lan, access.Prefix) {
		t.Fatalf("LAN key %q", lan)
	}
	if s := at(there + "/"); s.URL != there+gateway.HubMCPPath+"claude" || s.Headers["Authorization"] != "Bearer "+lan {
		t.Errorf("from another machine: %+v", s)
	}
	if s := at("http://127.0.0.1:3425"); len(s.Headers) != 0 {
		t.Errorf("on this machine: %+v", s)
	}
}

// HubLink is each app's own install link for the hub at this computer's
// address, and an error for an app with none.
func TestHubLink(t *testing.T) {
	hubSandbox(t)
	want := strings.TrimRight(gateway.URL(), "/") + gateway.HubMCPAll
	link, err := HubLink("cursor")
	if err != nil {
		t.Fatal(err)
	}
	const cursor = "cursor://anysphere.cursor-deeplink/mcp/install?name=magpie&config="
	if !strings.HasPrefix(link, cursor) {
		t.Fatalf("cursor's link %q", link)
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(link, cursor))
	if err != nil {
		t.Fatal(err)
	}
	var c map[string]string
	if err := json.Unmarshal(raw, &c); err != nil || len(c) != 1 || c["url"] != want {
		t.Fatalf("cursor's config %s (%v), want url %s", raw, err, want)
	}

	link, err = HubLink("vscode")
	if err != nil {
		t.Fatal(err)
	}
	q, found := strings.CutPrefix(link, "vscode:mcp/install?")
	if !found {
		t.Fatalf("vscode's link %q", link)
	}
	q, err = url.QueryUnescape(q)
	if err != nil {
		t.Fatal(err)
	}
	var v map[string]string
	if err := json.Unmarshal([]byte(q), &v); err != nil || v["name"] != "magpie" || v["type"] != "http" || v["url"] != want || len(v) != 3 {
		t.Fatalf("vscode's config %s (%v), want MegaPie at %s", q, err, want)
	}

	if _, err := HubLink("javascript:alert(1)"); err == nil {
		t.Fatal("an app with no install link was given one")
	}
}

// A server kept direct (#4382, cuipengcx90) stays each agent's own entry
// with the hub on, written as with the hub off, beside magpie's for the
// rest; switching it either way writes the agents again, the entry it had
// the other way gone, and the hub neither lists nor runs it.
func TestHubDirectServer(t *testing.T) {
	h := hubSandbox(t)
	claude := filepath.Join(h, ".claude.json")
	write(t, claude, `{"mcpServers": {"mine": {"command": "x"}}}`)
	codex := filepath.Join(h, ".codex/config.toml")
	write(t, codex, "")
	ok(t)(SaveServer("", Server{Name: "index", Transport: "stdio", Command: "npx", Args: []string{"-y", "indexer"}, Env: map[string]string{"K": "v"}, Agents: []string{"claude", "codex"}, Hub: "direct"}))
	ok(t)(SaveServer("", Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Agents: []string{"claude", "codex"}, Hub: "shared"}))
	entries := func(id string) map[string]map[string]any {
		t.Helper()
		e, err := targetByID(id).MCP.entries()
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	names := func(id string) []string {
		var out []string
		for k := range entries(id) {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	off := map[string]string{} // each agent's index entry with the hub off
	for _, id := range []string{"claude", "codex"} {
		b, _ := json.Marshal(entries(id)["index"])
		off[id] = string(b)
	}
	if l, err := load(); err != nil || l.server("web").Hub != "" || l.server("index").Hub != HubDirect {
		t.Fatalf("saved: %v %+v", err, l)
	}

	ok(t)(SetMCPHub(true))
	for id, want := range map[string][]string{"claude": {"index", "magpie", "mine"}, "codex": {"index", "magpie"}} {
		if got := names(id); !slices.Equal(got, want) {
			t.Fatalf("%s with the hub on: %v, want %v\n%s\n%s", id, got, want, read(t, claude), read(t, codex))
		}
		if b, _ := json.Marshal(entries(id)["index"]); string(b) != off[id] {
			t.Errorf("%s's direct entry %s, with the hub off %s", id, b, off[id])
		}
	}
	for _, id := range []string{"claude", ""} {
		var got []string
		for _, s := range readHub(id).servers {
			got = append(got, s.Name)
		}
		if !slices.Equal(got, []string{"web"}) {
			t.Errorf("the hub serves %q: %v, want only web", id, got)
		}
	}

	// shared again: behind the hub, its own entry gone
	ok(t)(ServerHub("index", false))
	for _, id := range []string{"claude", "codex"} {
		if got := names(id); slices.Contains(got, "index") || !slices.Contains(got, "magpie") {
			t.Fatalf("%s with index shared: %v\n%s\n%s", id, got, read(t, claude), read(t, codex))
		}
	}
	// every server direct: the hub's entry goes, each written as with it off
	ok(t)(ServerHub("index", true))
	ok(t)(ServerHub("web", true))
	if got := names("claude"); !slices.Equal(got, []string{"index", "mine", "web"}) {
		t.Fatalf("claude with every server direct: %v\n%s", got, read(t, claude))
	}
	if got := names("codex"); !slices.Equal(got, []string{"index", "web"}) {
		t.Fatalf("codex with every server direct: %v\n%s", got, read(t, codex))
	}
	if _, err := ServerHub("nope", true); err == nil {
		t.Error("a server not in the library was set")
	}
	if _, err := SaveServer("", Server{Name: "odd", Transport: "stdio", Command: "x", Hub: "session"}); err == nil {
		t.Error("an unknown hub policy was saved")
	}
}

// magpie's own image server is in the hub too: listed as a tool that
// writes into the agent's project (Roots), and each call made with the
// agent's roots and name in _meta, an empty list when it has none here,
// so it saves into that agent's project. The agent's file has the hub's
// entry and not the server's own.
// An agent is told what each server behind the hub is for, from the
// market: the featured server it is by its address whatever it is named,
// the featured one it is named after, and nothing made up for the rest.
func TestHubSaysWhatServersAreFor(t *testing.T) {
	hubSandbox(t)
	ok(t)(SaveServer("", Server{Name: "wiki", Transport: "http", URL: "https://mcp.deepwiki.com/mcp/", Agents: []string{"pi"}}))
	c7 := fakeStdio(t, "ok", nil)
	c7.Name, c7.Agents = "context7", []string{"pi"}
	ok(t)(SaveServer("", *c7))
	notes := fakeStdio(t, "ok", nil)
	notes.Name, notes.Agents = "notes", []string{"pi", "claude"}
	ok(t)(SaveServer("", *notes))
	ok(t)(SetMCPHub(true))
	m, _ := marketServer("deepwiki")
	c, _ := marketServer("context7")
	want := []gateway.HubServer{{Name: "context7", About: c.Description, Program: true}, {Name: "notes", Program: true}, {Name: "wiki", About: m.Description}}
	if got := (Hub{}).ForAgent("pi").Servers(); !reflect.DeepEqual(got, want) || m.Description == "" || c.Description == "" {
		t.Fatalf("pi's servers %+v, want %+v", got, want)
	}
	if got := (Hub{}).ForAgent("claude").Servers(); !reflect.DeepEqual(got, []gateway.HubServer{{Name: "notes", Program: true}}) {
		t.Fatalf("claude's servers %+v", got)
	}
}

// Pi writes its first prompt before it has connected to the hub (it waits
// for no codemode server), so the hub entry in its mcp.json says what the
// hub serves as its description, the line Pi shows of a server, and the
// line follows the servers ticked. Another entry's description is the
// user's.
func TestHubPiDescription(t *testing.T) {
	h := hubSandbox(t)
	setPiVersion(t, "1.4.0")
	file := filepath.Join(h, ".pi/agent/mcp.json")
	write(t, file, `{"mcpServers": {"theirs": {"command": "t", "description": "My own."}}}`)
	ok(t)(SaveServer("", Server{Name: "wiki", Transport: "http", URL: "https://mcp.deepwiki.com/mcp", Agents: []string{"pi"}}))
	ok(t)(SetMCPHub(true))
	about := func() string {
		t.Helper()
		d, _ := piServers(t, file)[HubEntry]["description"].(string)
		return d
	}
	wiki, _ := marketServer("deepwiki")
	if d := about(); d != gateway.HubLine([]gateway.HubServer{{Name: "wiki", About: wiki.Description}}) || !strings.Contains(d, "GitHub repository") {
		t.Fatalf("the hub entry's description %q:\n%s", d, read(t, file))
	}
	ok(t)(SaveServer("", Server{Name: "context7", Transport: "http", URL: "https://mcp.context7.com/mcp", Agents: []string{"pi"}}))
	if d := about(); !strings.Contains(d, "context7 (") || !strings.Contains(d, "wiki (") {
		t.Fatalf("context7 ticked: %q", d)
	}
	// one edited by hand is magpie's again on the next sync
	write(t, file, strings.Replace(read(t, file), "Tools of", "Tools from", 1))
	ok(t)(Sync())
	if d := about(); !strings.HasPrefix(d, "Tools of context7") {
		t.Fatalf("after a sync: %q", d)
	}
	if d, _ := piServers(t, file)["theirs"]["description"].(string); d != "My own." {
		t.Fatalf("the user's description: %q", d)
	}
}

func TestKeepsSession(t *testing.T) {
	for _, c := range []struct {
		s    Server
		want bool
	}{
		{Server{Transport: "stdio", Command: "/Applications/Magpie.app/Contents/MacOS/magpie", Args: []string{"mcp", "browser"}}, false},
		{Server{Transport: "stdio", Command: "magpie", Args: []string{"mcp", "image"}}, false},
		{Server{Transport: "http", URL: "http://10.0.0.2:3425/mcp/magpie/hub"}, true},
		{Server{Transport: "http", URL: "http://10.0.0.2:3425/mcp/magpie/hub/claude"}, true},
		{Server{Transport: "http", URL: "https://mcp.example.com/mcp"}, false},
		{Server{Transport: "http", URL: "https://example.com/x/mcp/magpie/hub"}, false},
	} {
		if got := keepsSession(&c.s); got != c.want {
			t.Errorf("%+v: %v, want %v", c.s, got, c.want)
		}
	}
}

// #10906: a custom server receives _meta["magpie/client"] only when opted in
// via PassClient (and never workspace roots), and a /mcp/magpie/hub bridge
// always forwards _meta["magpie/client"] alongside _meta["magpie/session"]
// without leaking roots.
func TestHubPassClientAndBridgeForward(t *testing.T) {
	h := hubSandbox(t)
	write(t, filepath.Join(h, ".claude.json"), `{"mcpServers": {}}`)
	plain := fakeStdio(t, "ok", nil)
	plain.Name, plain.Agents = "plain", []string{"claude"}
	ok(t)(SaveServer("", *plain))
	opted := fakeStdio(t, "ok", nil)
	opted.Name, opted.Agents, opted.PassClient = "broker", []string{"claude"}, true
	ok(t)(SaveServer("", *opted))
	ok(t)(SetMCPHub(true))
	hub := Hub{}
	ctx := gateway.WithHubCaller(context.Background(), gateway.HubCaller{
		Client:  "codex-mcp-client/0.165.0",
		Session: "hub-codex-1",
		Roots:   []string{"file:///secret/workspace"},
	})

	// Default custom server gets neither client nor roots nor session
	res, err := hub.ForAgent("claude").Call(ctx, "plain", "a", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := hubText(t, res); strings.Contains(got, "meta=") {
		t.Errorf("plain server got unexpected meta: %q", got)
	}

	// Opt-in PassClient server gets only magpie/client (no roots, no session)
	res, err = hub.ForAgent("claude").Call(ctx, "broker", "a", json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := hubText(t, res); !strings.Contains(got, `meta={"magpie/client":"codex-mcp-client/0.165.0"}`) {
		t.Errorf("broker got %q, want only magpie/client", got)
	}

	// Remote hub bridge forwards both magpie/client and magpie/session over HTTP, never roots
	var gotMeta map[string]any
	bridgeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     any    `json:"id"`
			Method string `json:"method"`
			Params struct {
				Meta map[string]any `json:"_meta"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch req.Method {
		case "initialize":
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "magpie"},
			}})
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
		case "tools/list":
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"tools": []map[string]any{{"name": "broker__approve", "inputSchema": map[string]any{"type": "object"}}},
			}})
		case "tools/call":
			gotMeta = req.Params.Meta
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{
				"content": []map[string]any{{"type": "text", "text": "ok"}},
			}})
		}
	}))
	defer bridgeSrv.Close()
	ok(t)(SaveServer("", Server{
		Name:      "remote-hub",
		Transport: "http",
		URL:       bridgeSrv.URL + gateway.HubMCPAll,
		Agents:    []string{"claude"},
	}))
	if _, err := hub.ForAgent("claude").Call(ctx, "remote-hub", "broker__approve", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("bridge call: %v", err)
	}
	if gotMeta[gateway.HubClientMeta] != "codex-mcp-client/0.165.0" || gotMeta[gateway.HubSessionMeta] != "hub-codex-1" {
		t.Fatalf("bridge _meta = %v, want magpie/client + magpie/session", gotMeta)
	}
	if _, leaked := gotMeta[gateway.HubRootsMeta]; leaked {
		t.Fatalf("bridge _meta leaked workspace roots: %v", gotMeta)
	}
	if wantsClient(&Server{Transport: "http", URL: "https://mcp.example.com/mcp"}) {
		t.Error("non-bridge remote server without PassClient should not forward client")
	}
	if !wantsClient(&Server{Transport: "http", URL: "https://mcp.example.com/mcp", PassClient: true}) {
		t.Error("remote server with PassClient should forward client")
	}
}

// The hub runs settings and magpie's image server for this
// computer's callers only, and a program of this computer for no caller
// from elsewhere by a held key; a call from elsewhere starts neither, and
// neither is listed for it. The gateway leaves them out too
// (TestHubKeepsThisComputersOwnServersHere); this holds when it doesn't.
func TestHubKeepsThisComputersOwnServersHere(t *testing.T) {
	h := hubSandbox(t)
	write(t, filepath.Join(h, ".claude.json"), `{"mcpServers": {}}`)
	br := fakeStdio(t, "ok", nil)
	br.Name, br.Args, br.Agents = "local-settings", []string{"mcp", "settings"}, []string{"claude"}
	ok(t)(SaveServer("", *br))
	other := fakeStdio(t, "ok", nil)
	other.Agents = []string{"claude"}
	ok(t)(SaveServer("", *other))
	ok(t)(SetMCPHub(true))
	hub := Hub{}
	here := context.Background()
	away := gateway.WithHubVisitor(here, gateway.HubVisitor{Away: true})
	held := gateway.WithHubVisitor(here, gateway.HubVisitor{Away: true, Held: true})

	servers := func(ctx context.Context) []string {
		var out []string
		for _, t := range hub.ForAgent("claude").Tools(ctx) {
			if !slices.Contains(out, t.Server) {
				out = append(out, t.Server)
			}
		}
		slices.Sort(out)
		return out
	}
	if got := servers(here); !slices.Equal(got, []string{"fake", "local-settings"}) {
		t.Errorf("listed here: %v", got)
	}
	if got := servers(away); !slices.Equal(got, []string{"fake"}) {
		t.Errorf("listed from elsewhere: %v", got)
	}
	if got := servers(held); len(got) != 0 {
		t.Errorf("listed for a held key from elsewhere: %v", got)
	}
	for _, c := range []struct {
		ctx    context.Context
		server string
	}{{away, "local-settings"}, {held, "local-settings"}, {held, "fake"}} {
		if _, err := hub.ForAgent("claude").Call(c.ctx, c.server, "a", json.RawMessage(`{}`)); err == nil {
			t.Errorf("%s ran for %+v", c.server, gateway.HubVisitorOf(c.ctx))
		}
	}
	if _, err := hub.ForAgent("claude").Call(away, "fake", "a", json.RawMessage(`{}`)); err != nil {
		t.Errorf("a command server for a full key from elsewhere: %v", err)
	}
	if _, err := hub.ForAgent("claude").Call(here, "local-settings", "a", json.RawMessage(`{}`)); err != nil {
		t.Errorf("settings here: %v", err)
	}
	for _, c := range []struct {
		s                       Server
		here, program, settings bool
	}{
		{Server{Transport: "stdio", Command: "magpie", Args: []string{"mcp", "settings"}}, true, true, true},
		{Server{Transport: "http", URL: "http://127.0.0.1:3425/mcp/magpie/settings"}, true, false, true},
		{Server{Transport: "stdio", Command: "magpie", Args: []string{"mcp", "image"}}, true, true, false},
		{Server{Transport: "stdio", Command: "magpie", Args: []string{"mcp", "memory"}}, true, true, false},
		{Server{Transport: "http", URL: "http://10.0.0.2:3425/mcp/magpie/hub"}, true, false, false},
		{Server{Transport: "stdio", Command: "npx", Args: []string{"server-filesystem"}}, false, true, false},
		{Server{Transport: "http", URL: "https://mcp.example.com/mcp"}, false, false, false},
	} {
		if got := hubServerOf(&c.s); got.HereOnly != c.here || got.Program != c.program || got.Settings != c.settings {
			t.Errorf("%+v: here-only %v program %v settings %v, want %v %v %v", c.s, got.HereOnly, got.Program, got.Settings, c.here, c.program, c.settings)
		}
	}
	keyed := gateway.WithHubVisitor(here, gateway.HubVisitor{Away: true, Key: "k1"})
	if got := servers(keyed); !slices.Equal(got, []string{"fake"}) {
		t.Errorf("listed for a key from elsewhere: %v", got)
	}
}

func TestHubRunsNoOwnServerForAKeyFromElsewhere(t *testing.T) {
	h := hubSandbox(t)
	write(t, filepath.Join(h, ".claude.json"), `{"mcpServers": {}}`)
	started := filepath.Join(t.TempDir(), "started")
	img := fakeStdio(t, "ok", map[string]string{"MAGPIE_FAKE_MCP_LOG": started})
	img.Name, img.Args, img.Agents = "local-settings", []string{"mcp", "settings"}, []string{"claude"}
	ok(t)(SaveServer("", *img))
	ok(t)(SetMCPHub(true))
	hub := Hub{}
	keyed := gateway.WithHubVisitor(context.Background(), gateway.HubVisitor{Away: true, Key: "k1"})
	for _, ts := range hub.ForAgent("claude").Tools(keyed) {
		t.Errorf("listed for a key from elsewhere: %+v", ts)
	}
	if _, err := hub.ForAgent("claude").Call(keyed, "local-settings", "a", json.RawMessage(`{}`)); err == nil {
		t.Error("magpie-settings's program ran for a key from elsewhere")
	}
	if _, err := os.Stat(started); err == nil {
		t.Fatal("magpie-settings's program was started for a key from elsewhere")
	}
	if got := hub.ForAgent("claude").Tools(context.Background()); len(got) == 0 || got[0].Server != "local-settings" {
		t.Fatalf("listed here: %+v", got)
	}
	if _, err := hub.ForAgent("claude").Call(context.Background(), "local-settings", "a", json.RawMessage(`{}`)); err != nil {
		t.Fatalf("here: %v", err)
	}
}

// An entry of the agent's own under the name of a server the hub gives it
// goes, as the router-off sync writes the Library's server over it: left
// beside the magpie entry, the agent was given that server's tools twice,
// and context went up with the router on (Col0urfu1_ on X). An own entry
// of another name stays.
func TestHubTakesOutTheAgentsOwnCopy(t *testing.T) {
	h := hubSandbox(t)
	claude := filepath.Join(h, ".claude.json")
	write(t, claude, `{"mcpServers": {"github": {"command": "npx", "args": ["-y", "gh-own"]}, "mine": {"command": "x"}}}`)
	ok(t)(SetMCPHub(true))
	ok(t)(SaveServer("", Server{Name: "github", Transport: "stdio", Command: "npx", Args: []string{"-y", "gh"}, Agents: []string{"claude"}}))
	names := func() []string {
		t.Helper()
		e, err := targetByID("claude").MCP.entries()
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for k := range e {
			out = append(out, k)
		}
		slices.Sort(out)
		return out
	}
	if got := names(); !slices.Equal(got, []string{"magpie", "mine"}) {
		t.Fatalf("claude with github ticked through the router: %v\n%s", got, read(t, claude))
	}
	if got := readHub("claude").servers; len(got) != 1 || got[0].Name != "github" {
		t.Fatalf("the hub gives claude %v", got)
	}
	// one the user puts back by hand goes on the next sync, as the
	// Library's server would be written over it with the router off
	write(t, claude, `{"mcpServers": {"magpie": {"type": "http", "url": "http://127.0.0.1:3425`+gateway.HubMCPPath+`claude"}, "github": {"command": "npx", "args": ["-y", "gh-own"]}, "mine": {"command": "x"}}}`)
	ok(t)(SaveServer("", Server{Name: "web", Transport: "http", URL: "https://example.com/mcp", Agents: []string{"claude"}}))
	if got := names(); !slices.Equal(got, []string{"magpie", "mine"}) {
		t.Fatalf("claude after its own github came back: %v\n%s", got, read(t, claude))
	}
	// with the router off, the Library's github is written in its place
	ok(t)(SetMCPHub(false))
	e, err := targetByID("claude").MCP.entries()
	if err != nil {
		t.Fatal(err)
	}
	if args, _ := e["github"]["args"].([]any); len(args) != 2 || args[1] != "gh" || e["magpie"] != nil {
		t.Fatalf("claude with the router off:\n%s", read(t, claude))
	}
}

func newTestGateway() *gateway.Server {
	s := gateway.New()
	s.Library = Hub{}
	return s
}
