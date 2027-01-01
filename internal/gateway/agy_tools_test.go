package gateway

import (
	"context"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// GoldenLoaf12h on X: an agy-cli account often stood "unavailable" on
// "agy bridge: agy never loaded the request's 15 tools: the bridge's MCP
// server, which agy starts through this plugin's own `nc` shim (not a
// netcat installed on this computer), didn't answer within 20s. …". The
// server and its shim are agy-cli's own, on this computer: the account was
// never asked anything, and a plain plugin 502 rested it on the backoff
// ladder. None is set aside for these words now.
const agyToolsUnloadedSaid = "agy bridge: agy never loaded the request's 15 tools: the bridge's MCP server, which agy starts through this plugin's own `nc` shim (not a netcat installed on this computer), didn't answer within 20s. The model would have seen none of them (nc shim: ok; its runtime: ok; MCP server: ok; control port 51234: listening; agy stderr: (empty))"

func TestAgyToolsUnloadedRestsNobody(t *testing.T) {
	for _, c := range []struct {
		status int
		said   string
	}{
		{http.StatusBadGateway, agyToolsUnloadedSaid},
		{http.StatusBadGateway, "agy bridge: agy never loaded the request's 1 tool: agy gave up on the bridge's MCP server, which it starts through this plugin's own `nc` shim (not a netcat installed on this computer), before it answered (\"Failed to preload the ide-tools MCP server\" in agy's log). The model would have seen none of them"},
		{http.StatusNotImplemented, "agy bridge: agy can't load the request's 4 tools: no folder agy can run its `nc` shim from"},
	} {
		t.Run(c.said[:60], func(t *testing.T) {
			assertGroupError(t, c.status, c.said, false)
		})
	}
}

func TestAgyToolsUnloadedThroughThePluginKeepsTheAccount(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	failed := false
	t.Setenv("FAKE_NO_FREE", "1")
	pid := besideFake(t, "agy-cli", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		asked = append(asked, who)
		fail := who == "k1" && !failed
		if fail {
			failed = true
		}
		mu.Unlock()
		if fail {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadGateway)
			io.WriteString(w, `{"type":"error","error":{"type":"api_error","message":`+jsonStr(agyToolsUnloadedSaid)+`}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"choices":[{"delta":{"content":"from `+who+`"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`))
	}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.APIKey(ctx, "agy-cli", 0, nil, "k2", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	plugin.WaitListed(ctx)
	if ls := provider.Logins(pid); len(ls) != 2 || !ls[0].Active || !ls[1].On {
		t.Fatalf("accounts %+v, want the first in use and a second on beside it", ls)
	}
	s := New()
	reset := func() string {
		mu.Lock()
		defer mu.Unlock()
		was := strings.Join(asked, ",")
		asked = nil
		return was
	}
	code, body := postAs(t, s, "", `{"model":"`+pid+`/fake-1","messages":[{"role":"user","content":"hi"}]}`)
	if got := reset(); code != 502 || !strings.Contains(body, "never loaded") || got != "k1" {
		t.Fatalf("with the 首选账号's tools unloaded: %d %s, asked %s; want k1 once", code, body, got)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil {
		t.Fatalf("the first try: %+v, want no rest", r.Tries)
	}
	code, body = postAs(t, s, "", `{"model":"`+pid+`/fake-1","messages":[{"role":"user","content":"again"}]}`)
	if got := reset(); code != 200 || !strings.Contains(body, "from k1") || got != "k1" {
		t.Fatalf("the next request: %d %s, asked %s; want the 首选账号, not resting", code, body, got)
	}
}
