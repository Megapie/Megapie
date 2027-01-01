package library

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// A command server that does one thing at a time: at work on "busy" it reads
// nothing until the file "done" is in MAGPIE_FAKE_BUSY, and "ran" there names
// each tool it ran and each call it was told is over.
func TestFakeBusyServer(t *testing.T) {
	dir := os.Getenv("MAGPIE_FAKE_BUSY")
	if dir == "" {
		t.Skip("run by the busy server's tests")
	}
	note := func(what string) {
		f, _ := os.OpenFile(filepath.Join(dir, "ran"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		fmt.Fprintln(f, what)
		f.Close()
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(nil, 16<<20)
	for sc.Scan() {
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct{ Name string }
		}
		json.Unmarshal(sc.Bytes(), &m)
		result := `{}`
		switch m.Method {
		case "notifications/cancelled":
			note("cancelled")
			continue
		case "notifications/initialized":
			continue
		case "initialize":
			result = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"busy","version":"1"}}`
		case "tools/list":
			result = `{"tools":[{"name":"busy"},{"name":"write"},{"name":"last"}]}`
		case "tools/call":
			note(m.Params.Name)
			if m.Params.Name == "busy" {
				ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
				gateOpen(ctx, filepath.Join(dir, "done"))
				cancel()
			}
			result = `{"content":[{"type":"text","text":"ran ` + m.Params.Name + `"}]}`
		}
		fmt.Printf(`{"jsonrpc":"2.0","id":%s,"result":%s}`+"\n", m.ID, result)
	}
	os.Exit(0)
}

// While a command server is at work on a call and reads nothing, a call of
// another ends when its own time does, one bigger than the pipe to the server
// holds included. What the server wasn't sent by then it never runs, and what
// was on its way it is told is over. That goes for the router and for the
// address Codex has each server at.
func TestCallsOfABusyServerEndInTime(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	big := `{"content":"` + strings.Repeat("x", 300<<10) + `"}`
	for _, c := range []struct {
		name string
		// open serves s, and is a call of a tool of it: what it answered, or
		// "" when it ended unanswered
		open func(t *testing.T, s Server) func(tool, args string) string
	}{
		{"the router", func(t *testing.T, s Server) func(tool, args string) string {
			s.CallTimeout, s.Agents = 1, []string{"codex"}
			ok(t)(SaveServer("", s))
			ok(t)(SetMCPHub(true))
			gw := httptest.NewServer(newTestGateway().Handler())
			t.Cleanup(gw.Close)
			return func(tool, args string) string {
				ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
				defer cancel()
				r := postMCP(ctx, t, gw.URL+"/mcp/magpie/hub/codex", map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call",
					"params": map[string]any{"name": "busy__" + tool, "arguments": json.RawMessage(args)}})
				if len(r) == 0 {
					t.Fatalf("%s was held past its second", tool)
				}
				if said := string(r[0]["result"]); !strings.Contains(said, "it didn't answer in 1s") {
					return said
				}
				return ""
			}
		}},
		{"Codex's address", func(t *testing.T, s Server) func(tool, args string) string {
			resetRuns(t)
			runGiven(map[string]runSpec{"busy": {Command: s.Command, Args: s.Args, Env: s.Env}})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				(Hub{}).ServeRun(w, r, "busy")
			}))
			t.Cleanup(srv.Close)
			id := 0
			return func(tool, args string) string {
				id++
				// Codex ends a call itself, by closing its request
				ctx, cancel := context.WithTimeout(t.Context(), time.Second)
				defer cancel()
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL, strings.NewReader(
					fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":%s}}`, id, tool, args)))
				req.Header.Set("Mcp-Session-Id", "one")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return ""
				}
				defer resp.Body.Close()
				b, _ := io.ReadAll(resp.Body)
				return string(b)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			hubSandbox(t)
			dir := t.TempDir()
			free := func() { write(t, filepath.Join(dir, "done"), "") }
			call := c.open(t, Server{Name: "busy", Transport: "stdio", Command: self, Args: []string{"-test.run=^TestFakeBusyServer$"}, Env: map[string]string{"MAGPIE_FAKE_BUSY": dir}})
			t.Cleanup(free) // before what c opened closes
			ran := func() []string {
				b, _ := os.ReadFile(filepath.Join(dir, "ran"))
				return strings.Fields(string(b))
			}
			if got := call("write", `{}`); !strings.Contains(got, "ran write") {
				t.Fatalf("while it is free: %s", got)
			}
			for _, args := range []string{`{}`, big, `{}`} {
				tool := "write"
				if len(ran()) == 1 {
					tool = "busy"
				}
				if got := call(tool, args); got != "" {
					t.Fatalf("%s while it is busy: %s", tool, got)
				}
			}
			free()
			if got := call("last", `{}`); !strings.Contains(got, "ran last") {
				t.Fatalf("once it is free again: %q", got)
			}
			got := slices.DeleteFunc(ran(), func(s string) bool { return s == "cancelled" })
			if want := []string{"write", "busy", "write", "last"}; !slices.Equal(got, want) {
				t.Errorf("it ran %q, want %q: the call it was never sent isn't run once nobody waits for it", got, want)
			}
			if n := len(ran()) - len(got); n != 2 {
				t.Errorf("it was told %d calls are over, want 2: the one it was busy with and the one on its way", n)
			}
		})
	}
}
