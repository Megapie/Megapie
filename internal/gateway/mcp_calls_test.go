package gateway

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/usage"
)

// loggedRows is every row of usage.jsonl, the MCP ones included, which
// usage.Load leaves out (they ride the probe lane), and the file's text.
func loggedRows(t *testing.T) ([]usage.Record, string) {
	t.Helper()
	b, err := os.ReadFile(usage.Path())
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var out []usage.Record
	sc := bufio.NewScanner(strings.NewReader(string(b)))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	for sc.Scan() {
		var r usage.Record
		if json.Unmarshal(sc.Bytes(), &r) == nil {
			out = append(out, r)
		}
	}
	return out, string(b)
}

func mcpRows(t *testing.T) []usage.Record {
	t.Helper()
	all, _ := loggedRows(t)
	var out []usage.Record
	for _, r := range all {
		if r.Source == usage.SourceMCP {
			out = append(out, r)
		}
	}
	return out
}

// A hub call's row names the Library server the tool is of and the agent
// the hub is mounted for; its arguments are not kept.
func TestMCPHubCallIsARequestRow(t *testing.T) {
	fresh(t)
	f := &fakeHub{on: true, tools: map[string][]HubTool{
		"claude": {{Server: "github", Tool: "create_issue", Spec: hubSpec("create_issue")}, {Server: "fs", Tool: "read", Spec: hubSpec("read")}},
	}}
	f.call = func(_ context.Context, server, tool string) (json.RawMessage, error) {
		if server == "fs" {
			return nil, errors.New("fs is down")
		}
		return json.RawMessage(`{"content":[{"type":"text","text":"done"}]}`), nil
	}
	gw := withHub(f)
	h := lanGuard(gw.Handler())
	readMCP(t, hubPost(h, "claude", here, toolsCall("github__create_issue", `{"q":"secret-plum-title"}`)))
	readMCP(t, hubPost(h, "claude", here, toolsCall("fs__read", `{"q":"x"}`)))
	readMCP(t, hubPost(h, "claude", here, toolsList)) // not a call: no row
	rows := mcpRows(t)
	if len(rows) != 2 {
		t.Fatalf("rows %+v", rows)
	}
	if r := rows[0]; r.Requested != "github__create_issue" || r.Host != "github" || r.Agent != "claude" || r.Error != "" || r.Provider != "" {
		t.Fatalf("hub row %+v", r)
	}
	if r := rows[1]; r.Host != "fs" || !strings.Contains(r.Error, "fs is down") {
		t.Fatalf("failed hub row %+v", r)
	}
	if _, text := loggedRows(t); strings.Contains(text, "secret-plum-title") {
		t.Fatalf("arguments kept: %s", text)
	}
}

// A key's MCP tool call adds nothing to what its limit counts, as read
// back from usage.jsonl: the model requests it made are its calls.
func TestMCPCallCountsInNoKeyLimit(t *testing.T) {
	fresh(t)
	f := &fakeHub{on: true, tools: map[string][]HubTool{"claude": {{Server: "fs", Tool: "read", Spec: hubSpec("read")}}}}
	gw := withHub(f)
	keys, secrets := newCaller(t, "Capped")
	lim := &access.Limit{Period: "day", Tokens: 700}
	setLimit(t, keys[0].ID, lim)
	h := lanGuard(gw.Handler())
	st := budget.Of(access.Key{ID: keys[0].ID, Limit: lim}, time.Now())
	if st == nil || st.Calls != 0 {
		t.Fatalf("before: %+v", st)
	}
	m := readMCP(t, hubPost(h, "claude", here, toolsCall("fs__read", `{"q":"x"}`), "Authorization", "Bearer "+secrets[0]))
	if m.Result.IsError || len(f.ran()) != 1 {
		t.Fatalf("call: %+v %v", m, f.ran())
	}
	if rows := mcpRows(t); len(rows) != 1 || rows[0].CallerKeyID != keys[0].ID {
		t.Fatalf("rows %+v", rows)
	}
	if st := budget.Of(access.Key{ID: keys[0].ID, Limit: lim}, time.Now()); st == nil || st.Calls != 0 {
		t.Fatalf("an MCP call counted: %+v", st)
	}
}
