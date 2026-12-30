package library

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/magpie/internal/gateway"
)

func TestHubCommandDiscovery(t *testing.T) {
	hubSandbox(t)
	dir := t.TempDir()
	log, exited := filepath.Join(dir, "pids"), filepath.Join(dir, "exited")
	s := fakeStdio(t, "ok", map[string]string{
		"MAGPIE_FAKE_MCP_LOG":   log,
		"MAGPIE_FAKE_MCP_EXIT":  exited,
		"MAGPIE_FAKE_MCP_TOOLS": notesTools(t),
	})
	s.Agents, s.DisabledTools = []string{"claude", "codex"}, []string{"drop_all"}
	ok(t)(SaveServer("", *s))
	ok(t)(SetMCPHub(true))
	h, ctx := Hub{}, t.Context()
	var lists [3][]gateway.HubTool
	var wg sync.WaitGroup
	for i := range lists {
		wg.Go(func() { lists[i] = h.ForAgent("codex").Tools(ctx) })
	}
	wg.Wait()
	for _, ts := range lists {
		if got := hubNames(ts); !slices.Equal(got, []string{"fake/add_note", "fake/search_notes"}) {
			t.Fatalf("discovery returned %v", got)
		}
	}
	if n := startCount(log); n != 1 {
		t.Fatalf("concurrent discovery started %d processes", n)
	}
	if n := startCount(exited); n != 1 {
		t.Errorf("discovery left the command running without a tool call")
	}
	hubStopAll()
	cards.Lock()
	cards.m = nil
	cards.Unlock()
	again := h.ForAgent("claude").Tools(ctx)
	if !reflect.DeepEqual(again, lists[0]) {
		t.Fatalf("after restart, missing or incomplete tool definitions: %v", again)
	}
	if _, err := h.ForAgent("claude").Call(ctx, "fake", "drop_all", json.RawMessage(`{}`)); err == nil {
		t.Fatal("disabled tool ran")
	}
	if n := startCount(log); n != 1 {
		t.Errorf("a list or disabled tool after restart started another command (%d starts)", n)
	}
	for _, agent := range s.Agents {
		res, err := h.ForAgent(agent).Call(ctx, "fake", "add_note", json.RawMessage(`{}`))
		if err != nil || !strings.HasPrefix(hubText(t, res), "add_note {} pid=") {
			t.Fatalf("call from %s: %s, %v", agent, res, err)
		}
	}
	if n := startCount(log); n != 2 {
		t.Fatalf("expected one probe and one shared process after calls, got %d", n)
	}
}

type idleCommand struct {
	closed bool
}

func (c *idleCommand) ask(context.Context, string, any) (*rpcMsg, error) {
	return &rpcMsg{Result: json.RawMessage(`{"content":[]}`)}, nil
}
func (c *idleCommand) close()           { c.closed = true }
func (c *idleCommand) alive() bool      { return !c.closed }
func (c *idleCommand) said() serverSays { return serverSays{} }

func TestHubListsDoNotExtendIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := &idleCommand{}
		b := &backend{
			s:    &Server{Transport: "stdio", IdleTimeout: 10},
			conn: c, listed: true, catalog: "cached",
			list: []map[string]json.RawMessage{{"name": json.RawMessage(`"get"`)}},
		}
		call := func() {
			t.Helper()
			if _, err := b.call(t.Context(), "get", json.RawMessage(`{}`), nil); err != nil {
				t.Fatal(err)
			}
		}
		call()
		time.Sleep(6 * time.Second)
		call()
		for i := range 3 {
			time.Sleep(3 * time.Second)
			synctest.Wait()
			if c.closed {
				t.Fatalf("closed %d seconds after the last call", 3*(i+1))
			}
			if ts, err := b.tools(t.Context()); err != nil || len(ts) != 1 {
				t.Fatalf("listing tools: %v %v", ts, err)
			}
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if !c.closed {
			t.Fatal("lists kept a command alive past its 10 second idle limit")
		}
	})
}

func TestHubCommandKeepAlive(t *testing.T) {
	hubSandbox(t)
	log := filepath.Join(t.TempDir(), "pids")
	fake := fakeStdio(t, "ok", map[string]string{"MAGPIE_FAKE_MCP_LOG": log})
	fake.KeepAlive = true
	ok(t)(SaveServer("", *fake))
	ok(t)(SetMCPHub(true))
	h := Hub{}
	if len(h.ForAgent("").Tools(t.Context())) != 3 {
		t.Fatal("missing tools")
	}
	res, err := h.ForAgent("").Call(t.Context(), "fake", "a", json.RawMessage(`{}`))
	if err != nil || !strings.HasPrefix(hubText(t, res), "a {} pid=") || startCount(log) != 1 {
		t.Fatalf("Keep running did not reuse its process: %v %s", err, res)
	}
}

func TestHubCommandCatalogChanges(t *testing.T) {
	hubSandbox(t)
	f := filepath.Join(t.TempDir(), "tools.json")
	set := func(tool string) {
		write(t, f, `{"jsonrpc":"2.0","result":{"tools":[{"name":"`+tool+`"}]}}`)
	}
	s := fakeStdio(t, "ok", map[string]string{"MAGPIE_FAKE_MCP_TOOLS": f})
	h := Hub{}
	expect := func(tool string) {
		t.Helper()
		if got := hubNames(h.ForAgent("").Tools(t.Context())); !slices.Equal(got, []string{"fake/" + tool}) {
			t.Fatalf("got %v, want fake/%s", got, tool)
		}
		hubStopAll()
	}
	set("first")
	ok(t)(SaveServer("", *s))
	ok(t)(SetMCPHub(true))
	expect("first")
	set("edited")
	s.Env["MODE"] = "new"
	ok(t)(SaveServer("fake", *s))
	expect("edited")
	set("fresh")
	if err := ReconnectServer(t.Context(), "fake"); err != nil {
		t.Fatal(err)
	}
	expect("fresh")
	ok(t)(RemoveServer("fake"))
	set("reinstalled")
	ok(t)(SaveServer("", *s))
	expect("reinstalled")
}
