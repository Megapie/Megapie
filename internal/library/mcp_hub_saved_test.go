package library

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
)

// wlz6, #7485: a sync may be waiting on a WSL skill directory while it
// holds mu, but the gateway and router can use the last saved Library
func TestHubReadsSavedLibraryWhileSyncLocked(t *testing.T) {
	hubSandbox(t)
	library := Library{
		MCPHub: true,
		MCP: []*Server{
			{Name: "web", Transport: "http", URL: "https://example.invalid/mcp", Agents: []string{"codex"}},
		},
	}
	if err := library.save(); err != nil {
		t.Fatal(err)
	}
	for _, check := range []struct {
		name string
		read func() error
	}{
		{"gateway status", func() error {
			request := httptest.NewRequest(http.MethodGet, "/", nil)
			request.RemoteAddr, request.Host = "127.0.0.1:50000", "127.0.0.1:3425"
			response := httptest.NewRecorder()
			s := newTestGateway()
			if !s.Library.On() {
				return fmt.Errorf("gateway did not see the saved Library switch")
			}
			s.Front().ServeHTTP(response, request)
			var info struct {
				MCPHub json.RawMessage `json:"mcp_hub"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &info); err != nil {
				return err
			}
			if response.Code != http.StatusOK || info.MCPHub != nil {
				return fmt.Errorf("gateway status = %d: %s", response.Code, response.Body)
			}
			return nil
		}},
		{"router calls", func() error {
			servers := readHub("codex").servers
			if len(servers) != 1 || servers[0].Name != "web" {
				return fmt.Errorf("router servers = %+v", servers)
			}
			return nil
		}},
		{"router descriptions", func() error {
			servers := (Hub{}).ForAgent("codex").Servers()
			if len(servers) != 1 || servers[0].Name != "web" {
				return fmt.Errorf("router descriptions = %+v", servers)
			}
			return nil
		}},
	} {
		t.Run(check.name, func(t *testing.T) {
			mu.Lock()
			done := make(chan error, 1)
			go func() { done <- check.read() }()
			select {
			case err := <-done:
				mu.Unlock()
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				mu.Unlock()
				<-done
				t.Fatal("waited for the Library sync to release its lock")
			}
		})
	}
}

// Each routing read takes one saved revision, even while it is replaced
// The writer never shares the Library object that the readers decode
func TestHubSavedReadsKeepOneRevision(t *testing.T) {
	hubSandbox(t)
	saved := func(revision string) *Library {
		return &Library{MCPHub: true, MCP: []*Server{
			{Name: "routed-" + revision, Transport: "http", URL: "https://example.invalid/mcp", Agents: []string{"codex"}},
			{Name: "direct-" + revision, Transport: "http", URL: "https://example.invalid/direct", Agents: []string{"codex"}, Hub: HubDirect},
		}}
	}
	if err := saved("alpha").save(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		for range 30 {
			for _, revision := range []string{"beta", "alpha"} {
				if err := saved(revision).save(); err != nil {
					done <- err
					return
				}
			}
		}
		done <- nil
	}()
	var problem string
	for range 60 {
		hub, direct := loadT(t).givenTo("codex")
		if len(hub) != 1 || len(direct) != 1 {
			problem = fmt.Sprintf("incomplete routing read: hub %+v, direct %+v", hub, direct)
			break
		}
		if strings.TrimPrefix(hub[0].Name, "routed-") != strings.TrimPrefix(direct[0].Name, "direct-") {
			problem = fmt.Sprintf("mixed saved revisions: %s and %s", hub[0].Name, direct[0].Name)
			break
		}
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if problem != "" {
		t.Fatal(problem)
	}
}

func TestHubSavedReadsRefuseInvalidLibrary(t *testing.T) {
	hubSandbox(t)
	write(t, path(), `{"mcpHub":true`)
	if (Hub{}).On() {
		t.Fatal("router is on with an unreadable Library")
	}
	if servers := readHub("codex").servers; len(servers) != 0 {
		t.Fatalf("router serves an unreadable Library: %+v", servers)
	}
	if servers := (Hub{}).ForAgent("codex").Servers(); len(servers) != 0 {
		t.Fatalf("router lists an unreadable Library: %+v", servers)
	}
}

// Routing still repairs another computer's magpie path on its own copy,
// leaves a user's command alone, and writes neither repair back on a read
func TestHubSavedReadsKeepLocalRepairs(t *testing.T) {
	home := hubSandbox(t)
	here := filepath.Join(home, "Programs", "magpie.exe")
	write(t, here, "")
	thisMagpie(t, here)
	library := Library{MCPHub: true, MCP: []*Server{
		{Name: "magpie-settings", Transport: "stdio", Command: "/gone/Magpie.app/Contents/MacOS/magpie", Args: []string{"mcp", "settings"}, Agents: []string{"codex"}},
		{Name: "own", Transport: "stdio", Command: "my-image-tool", Args: []string{"mcp", "settings"}, Agents: []string{"codex"}, Hub: HubDirect},
	}}
	if err := library.save(); err != nil {
		t.Fatal(err)
	}
	before := read(t, path())
	servers := readHub("codex").servers
	if len(servers) != 1 || servers[0].Command != here {
		t.Fatalf("router command was not repaired for this computer: %+v", servers)
	}
	hub, direct := loadT(t).givenTo("codex")
	if len(hub) != 1 || hub[0].Command != here || len(direct) != 1 || direct[0].Command != "my-image-tool" {
		t.Fatalf("routing commands: hub %+v, direct %+v", hub, direct)
	}
	if after := read(t, path()); after != before {
		t.Fatalf("a routing read rewrote the saved Library: %s", after)
	}
	library.MCPHub = false
	if err := library.save(); err != nil {
		t.Fatal(err)
	}
	if (Hub{}).On() || len(readHub("codex").servers) != 0 || len((Hub{}).ForAgent("codex").Servers()) != 0 {
		t.Fatal("routing still serves a Library whose switch was turned off")
	}
}

func TestHubCallCannotSwitchTargetsDuringDiscovery(t *testing.T) {
	hubSandbox(t)
	var oldCalls, newCalls atomic.Int32
	save := func(url string, others ...*Server) error {
		docs := &Server{Name: "docs", Transport: "http", URL: url}
		return (&Library{MCPHub: true, MCP: append([]*Server{docs}, others...)}).save()
	}
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		var m struct {
			ID     int
			Method string
		}
		if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result string
		switch m.Method {
		case "initialize":
			result = `{"protocolVersion":"2025-03-26","capabilities":{}}`
		case "tools/list":
			if r.URL.Path == "/old" {
				if err := save("http://" + r.Host + "/new"); err != nil {
					t.Error(err)
				}
			} else if err := save("http://"+r.Host+"/new", &Server{Name: "another", Transport: "http", URL: "http://" + r.Host + "/other"}); err != nil {
				t.Error(err)
			}
			result = `{"tools":[{"name":"read","inputSchema":{"type":"object"}}]}`
		case "tools/call":
			if r.URL.Path == "/old" {
				oldCalls.Add(1)
			} else {
				newCalls.Add(1)
			}
			result = `{"content":[{"type":"text","text":"ran"}]}`
		default:
			w.WriteHeader(http.StatusAccepted)
			return
		}
		fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%d,"result":%s}`, m.ID, result)
	}))
	t.Cleanup(up.Close)
	if err := save(up.URL + "/old"); err != nil {
		t.Fatal(err)
	}
	gw := httptest.NewServer(newTestGateway().Handler())
	t.Cleanup(gw.Close)
	call := func() json.RawMessage {
		t.Helper()
		evs := postMCP(t.Context(), t, gw.URL+gateway.HubMCPAll, map[string]any{
			"jsonrpc": "2.0", "id": 1, "method": "tools/call",
			"params": map[string]any{"name": "docs__read", "arguments": map[string]string{"file": "notes"}},
		})
		if len(evs) != 1 || evs[0]["error"] != nil {
			t.Fatalf("tools/call: %v", show(evs))
		}
		return evs[0]["result"]
	}
	var first struct{ IsError bool }
	if err := json.Unmarshal(call(), &first); err != nil || !first.IsError || oldCalls.Load() != 0 || newCalls.Load() != 0 {
		t.Fatalf("in-flight call after replacement: error=%v, old=%d new=%d, decode=%v", first.IsError, oldCalls.Load(), newCalls.Load(), err)
	}
	if got := hubText(t, call()); got != "ran" || oldCalls.Load() != 0 || newCalls.Load() != 1 {
		t.Fatalf("next call: %q, old=%d new=%d", got, oldCalls.Load(), newCalls.Load())
	}
}
