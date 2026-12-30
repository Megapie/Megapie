package library

import (
	"encoding/json"
	"testing"
)

func TestRetireRemoteLibrary(t *testing.T) {
	sandbox(t)
	write(t, path(), `{
 "bridgesOn":["spark"],"bridgesOffered":["spark"],"remoteAgents":["codex"],"remoteSeen":{},
 "borrowOn":["spark"],"borrowed":{"spark":{"skills":{"old":"abc"}}},
 "mcpHub":true,"skills":[{"name":"mine"}],
 "mcp":[
  {"name":"old","transport":"http","bridge":"spark","url":"https://host.invalid/mcp/magpie/hub"},
  {"name":"docs","transport":"http","url":"https://docs.invalid/mcp"}
 ]}`)
	localOnly := func() {
		t.Helper()
		l, err := readSaved()
		if err != nil {
			t.Fatal(err)
		}
		if !l.MCPHub || len(l.MCP) != 1 || l.MCP[0].URL != "https://docs.invalid/mcp" || len(l.Skills) != 1 || l.Skills[0].Name != "mine" {
			t.Fatal("expected only the manually configured MCP server and local skill")
		}
	}
	localOnly()
	if err := CleanRemovedServers(); err != nil {
		t.Fatal(err)
	}
	localOnly()
	saved := read(t, path())
	var doc map[string]json.RawMessage
	if err := json.Unmarshal([]byte(saved), &doc); err != nil {
		t.Fatal(err)
	}
	var servers []Server
	if err := json.Unmarshal(doc["mcp"], &servers); err != nil {
		t.Fatal(err)
	}
	if len(doc) != 3 || len(servers) != 1 || servers[0].Name != "docs" {
		t.Fatal("retired settings or managed bridge still stored")
	}
	if err := CleanRemovedServers(); err != nil {
		t.Fatal(err)
	}
	if read(t, path()) != saved {
		t.Fatal("second clean changed the Library")
	}
}

func TestRetireServerSyncKeepsActiveCommandAndRouter(t *testing.T) {
	hubSandbox(t)
	write(t, path(), `{
 "mcpHub":true, "away":[{"name":"web","url":"https://old.invalid/mcp"}],
 "mcp":[
  {"name":"mine","transport":"stdio","agents":["claude"],"command":"node","args":["mine.js"],"env":{"DIR":"here"},"extra":42,
   "shared":{"command":"other","args":["their.js"],"env":{"DIR":"there"}}},
  {"name":"web","transport":"http","agents":["claude"],"url":"https://docs.invalid/mcp","hub":"direct","local":true}
 ]}`)
	check := func() {
		t.Helper()
		l, err := load()
		if err != nil {
			t.Fatal(err)
		}
		hub, direct := l.givenTo("claude")
		if !l.MCPHub || len(hub) != 1 || hub[0].Name != "mine" || len(direct) != 1 || direct[0].Name != "web" || direct[0].URL != "https://docs.invalid/mcp" {
			t.Fatal("expected mine through the router and web direct")
		}
		if s := hub[0]; s.Command != "node" || len(s.Args) != 1 || s.Args[0] != "mine.js" || s.Env["DIR"] != "here" {
			t.Fatal("the active command, arguments or environment changed")
		}
	}
	check()
	if err := CleanRemovedServers(); err != nil {
		t.Fatal(err)
	}
	check()
	var saved struct {
		Away json.RawMessage
		MCP  []map[string]json.RawMessage
	}
	if err := json.Unmarshal([]byte(read(t, path())), &saved); err != nil {
		t.Fatal(err)
	}
	if saved.Away != nil || len(saved.MCP) != 2 || saved.MCP[0]["shared"] != nil || saved.MCP[1]["local"] != nil || string(saved.MCP[0]["extra"]) != "42" {
		t.Fatal("expected only obsolete sync fields to be dropped")
	}
}
