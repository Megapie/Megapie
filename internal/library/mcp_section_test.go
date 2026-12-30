package library

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/pluginrt"
)

func TestDisabledMCPIgnoresCachedRoutes(t *testing.T) {
	hubSandbox(t)
	server := toolsServer(t)
	ok(t)(SaveServer("", *server))
	h := Hub{}
	if h.ToolDefaults(server.Name) == nil {
		t.Fatal("enabled server is missing its defaults")
	}
	srv, logf, _ := runFixture(t)
	_, sid := call(t, srv, "", fmt.Sprintf(runInit, "first"))
	before := startCount(logf)
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: mcp\n")
	if h.ToolDefaults(server.Name) != nil {
		t.Error("relay still applied the disabled server's defaults")
	}
	for _, req := range []struct{ session, body string }{
		{"", fmt.Sprintf(runInit, "other")},
		{sid, `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"echo"}}`},
	} {
		r, err := http.NewRequest("POST", srv.URL+RunPath+"fake", strings.NewReader(req.body))
		if err != nil {
			t.Fatal(err)
		}
		r.Header.Set("Mcp-Session-Id", req.session)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusNotFound {
			t.Errorf("disabled direct MCP route, existing session %t: got %d, want 404", req.session != "", resp.StatusCode)
		}
	}
	if startCount(logf) != before {
		t.Error("disabled request started a server")
	}
	write(t, pluginrt.Path(), "plugins: []\n")
	if h.ToolDefaults(server.Name) == nil {
		t.Error("re-enabling lost the server's defaults")
	}
}

func TestHubStopEndsDirectSessions(t *testing.T) {
	hubSandbox(t)
	srv, _, _ := runFixture(t)
	_, sid := call(t, srv, "", fmt.Sprintf(runInit, "first"))
	call(t, srv, sid, `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"echo"}}`)
	runs.Lock()
	s := runs.sessions[sid]
	runs.Unlock()
	c := s.running()
	if c == nil {
		t.Fatal("direct server did not start")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+RunPath+"fake", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Mcp-Session-Id", sid)
	req.Header.Set("Accept", "text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatal(resp.Status)
	}
	(Hub{}).Stop()
	if _, err := io.ReadAll(resp.Body); err != nil {
		t.Errorf("live MCP stream failed to close: %v", err)
	}
	select {
	case <-c.done:
	case <-time.After(3 * time.Second):
		t.Error("the direct server outlived the gateway")
	}
	if _, ok := runSpecOf("fake"); ok {
		t.Error("the gateway retained a server absent from the saved library")
	}
}

func TestSectionTimersFollowGatewayRefresh(t *testing.T) {
	hubSandbox(t)
	resetRuns(t)
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		go pluginrt.KeepFresh(ctx, func() time.Duration { return 24 * time.Hour })
		defer func() {
			cancel()
			synctest.Wait()
			filememo.Forget()
		}()
		change := func(off string) {
			t.Helper()
			write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config:\n      disabled: \""+off+"\"\n")
			filememo.Forget()
			synctest.Wait()
		}
		change("skills")
		var checks int
		go sectionTimer(ctx, "skills", autoUpdateFirst, autoUpdatePoll, func(time.Time) { checks++ }, nil)
		go (Hub{}).Maintain(ctx)
		synctest.Wait()
		s := session("first", "fake", runSpec{}, nil)
		time.Sleep(2 * autoUpdatePoll)
		synctest.Wait()
		if checks != 0 {
			t.Fatal("disabled skills scheduled a check")
		}
		change("mcp")
		select {
		case <-s.ended:
		default:
			t.Error("disabling MCP from another process left a session active")
		}
		time.Sleep(autoUpdateFirst / 2)
		change("mcp,plugins")
		time.Sleep(autoUpdateFirst/2 + time.Second)
		synctest.Wait()
		if checks != 1 {
			t.Fatalf("enabling skills and changing an unrelated switch gave %d checks, want one", checks)
		}
		change("skills")
		s = session("second", "fake", runSpec{}, nil)
		time.Sleep(2 * autoUpdatePoll)
		synctest.Wait()
		if checks != 1 {
			t.Error("skill checks continued after disable")
		}
		change("mcp,skills")
		select {
		case <-s.ended:
		default:
			t.Error("MCP did not resume maintenance after re-enable")
		}
	})
}

func TestMCPReenabledOutsideTheGateway(t *testing.T) {
	hubSandbox(t)
	resetRuns(t)
	const name = "test-direct"
	ok(t)(SaveServer("", Server{Name: name, Transport: "stdio", Command: "direct-command", Agents: []string{"codex"}}))
	write(t, pluginrt.Path(), "plugins:\n  - id: library\n    config: {disabled: mcp}\n")
	if err := ApplySections(sections.Current()); err != nil {
		t.Fatal(err)
	}
	if _, ok := runSpecOf(name); ok {
		t.Fatal("server still available after disabling MCP")
	}
	write(t, pluginrt.Path(), "plugins: []\n")
	if spec, ok := runSpecOf(name); !ok || spec.Command != "direct-command" {
		t.Fatal("empty assignment from the disabled section masked the re-enabled server")
	}
}
