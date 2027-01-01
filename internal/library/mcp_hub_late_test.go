package library

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A server that hangs is waited for while it is first tried, and holds
// nobody after that: tools/list, find_tools and run_code give the other
// servers' tools at once, while it is asked again behind them. Once it
// answers, its tools are listed and the agents are told, whether it was
// ever listed before or not.
func TestServerThatHangsIsWaitedForOnce(t *testing.T) {
	// url is a server that leaves the method hangs ("" every one)
	// unanswered while there is no file gate
	url := func(hangs string) func(t *testing.T, gate string) Server {
		return func(t *testing.T, gate string) Server {
			var seen http.Header
			h := mcpHandler(t, false, &seen)
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(b))
				if strings.Contains(string(b), `"`+hangs) && !gateOpen(r.Context(), gate) {
					return
				}
				h(w, r)
			}))
			t.Cleanup(up.Close)
			return Server{Transport: "http", URL: up.URL}
		}
	}
	for _, c := range []struct {
		name   string
		server func(t *testing.T, gate string) Server
	}{
		{"a URL", url("")},
		{"a URL that doesn't list", url("tools/list")},
		{"a command", func(t *testing.T, gate string) Server {
			return *fakeStdio(t, "ok", map[string]string{"MAGPIE_FAKE_MCP_GATE": gate})
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			hubSandbox(t)
			gate := filepath.Join(t.TempDir(), "answers")
			stuck := c.server(t, gate)
			stuck.Name, stuck.Agents = "stuck", []string{"codex"}
			var seen http.Header
			up := httptest.NewServer(mcpHandler(t, false, &seen))
			t.Cleanup(up.Close)
			ok(t)(SaveServer("", Server{Name: "up", Transport: "http", URL: up.URL, Agents: []string{"codex"}}))
			ok(t)(SaveServer("", stuck))
			ok(t)(SetMCPHub(true))
			gw := httptest.NewServer(newTestGateway().Handler())
			t.Cleanup(gw.Close)
			// the servers close once nothing is left waiting at the gate
			t.Cleanup(func() { write(t, gate, "") })
			ask := func(method, params string) string {
				t.Helper()
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
				defer cancel()
				r := postMCP(ctx, t, gw.URL+"/mcp/magpie/hub/codex", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": json.RawMessage(params)})
				if len(r) == 0 {
					t.Fatalf("%s %s was held by the server that hangs", method, params)
				}
				return string(r[0]["result"])
			}
			list := func() string { t.Helper(); return ask("tools/list", `{}`) }
			answers := func(does bool) {
				t.Helper()
				told := Hub{}.Changes()
				if !does {
					if err := os.Remove(gate); err != nil {
						t.Fatal(err)
					}
					return
				}
				write(t, gate, "")
				select {
				case <-told:
				case <-time.After(20 * time.Second):
					t.Fatal("the server answers now, and the agents weren't told")
				}
				if got := list(); !strings.Contains(got, `"up__a"`) || !strings.Contains(got, `"stuck__a"`) {
					t.Fatalf("once it answers, the tools are %s", got)
				}
			}
			held := func() {
				t.Helper()
				// the try behind these is given long enough to hold every one
				stdioStep, remoteStep = time.Hour, time.Hour
				for range 2 {
					if got := list(); !strings.Contains(got, `"up__a"`) || strings.Contains(got, `"stuck__a"`) {
						t.Fatalf("while it hangs, the tools are %s", got)
					}
				}
				if got := ask("tools/call", `{"name":"find_tools","arguments":{"query":"a"}}`); !strings.Contains(got, "up__a") {
					t.Fatalf("find_tools: %s", got)
				}
				if got := ask("tools/call", `{"name":"run_code","arguments":{"code":"return await tools.up__a({})"}}`); !strings.Contains(got, "remote s-1") {
					t.Fatalf("run_code: %s", got)
				}
			}

			short(t, 500*time.Millisecond)
			if got := list(); !strings.Contains(got, `"up__a"`) || strings.Contains(got, `"stuck__a"`) {
				t.Fatalf("the first list: %s", got)
			}
			held()
			answers(true)

			// listed once, and hanging since: reconnecting says so
			answers(false)
			stdioStep, remoteStep = 500*time.Millisecond, 500*time.Millisecond
			if err := ReconnectServer(t.Context(), "stuck"); err == nil || !strings.Contains(err.Error(), "didn't answer in time") {
				t.Fatalf("Reconnect to a server that hangs: %v", err)
			}
			held()
			answers(true)
		})
	}
}

// gateOpen waits for the file gate to be there, and is whether it is before
// ctx ends.
func gateOpen(ctx context.Context, gate string) bool {
	for {
		if _, err := os.Stat(gate); err == nil {
			return true
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(10 * time.Millisecond):
		}
	}
}
