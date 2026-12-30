package gateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
	"github.com/yetone/magpie/internal/usage"
)

// MiPoNianYou on X: a request in Codex's Persistent read "disabled" in
// magpie's requests, the word the Responses API has for the level. Its row
// and its route read "persistent", asked and sent, on a ChatGPT account, a
// key and a relay, by its name and by that word; a member without the level
// reads as what it was sent. The log and the trace keep the words they had,
// and a Chat client's own "disabled" is not named.
func TestPersistentIsNamedInRowsAndRoutes(t *testing.T) {
	fresh(t)
	for id, api := range map[string]string{"oai": "responses", "relaychat": "chat"} {
		p := provider.Provider{ID: id, Name: id, Key: "k", Chat: "https://" + id + ".test/v1",
			Responses: "https://" + id + ".test/v1", Models: []string{"gpt-6.3-astra"}}
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := providertest.SetModelAPI(id+"/gpt-6.3-astra", api); err != nil {
			t.Fatal(err)
		}
		levels := []string{"low", "medium", "high", "xhigh", "max"}
		if api == "responses" {
			levels = append(levels, "persistent")
		}
		if err := catalog.SaveLive(id, p.Base(provider.Responses), []catalog.Model{{ID: "gpt-6.3-astra", Efforts: levels}}); err != nil {
			t.Fatal(err)
		}
	}
	s := New()
	s.client = &http.Client{Transport: &programsUpstream{}}
	codex := http.Header{"User-Agent": {"codex_cli_rs/0.177.3 (Mac OS 26.2.0; arm64)"}, "Originator": {"codex_cli_rs"}}
	chatgpt := codex.Clone()
	chatgpt.Set("Authorization", "Bearer chatgpt-token")
	chatgpt.Set("chatgpt-account-id", "acct")
	// VS Code's Agents window runs Codex, counted as VS Code's
	hosted := chatgpt.Clone()
	hosted.Set("User-Agent", "vscode_agent_host/0.177.3 (Mac OS 26.2.0; arm64)")
	hosted.Set("Originator", "vscode_agent_host")
	resp := func(model, effort string) string {
		return `{"model":"` + model + `","input":"Keep going.","stream":true,"reasoning":{"effort":"` + effort + `"}}`
	}
	chat := func(model, effort string) string {
		return `{"model":"` + model + `","messages":[{"role":"user","content":"Keep going."}],"stream":true,"reasoning_effort":"` + effort + `"}`
	}
	for i, c := range []struct {
		name, path, body string
		h                http.Header
		kept             [2]string // asked and sent, as the log has them
		want             [2]string // and as they read
	}{
		{"codex on a ChatGPT account", CodexPath + "/responses", resp("gpt-6.3-astra", "disabled"), chatgpt, [2]string{"disabled", "disabled"}, [2]string{"persistent", "persistent"}},
		{"codex run by VS Code", CodexPath + "/responses", resp("gpt-6.3-astra", "disabled"), hosted, [2]string{"disabled", "disabled"}, [2]string{"persistent", "persistent"}},
		{"codex on responses", "/v1/responses", resp("oai/gpt-6.3-astra", "disabled"), codex, [2]string{"disabled", "persistent"}, [2]string{"persistent", "persistent"}},
		{"codex on a member without it", "/v1/responses", resp("relaychat/gpt-6.3-astra", "disabled"), codex, [2]string{"disabled", "max"}, [2]string{"persistent", "max"}},
		{"another agent, by name", "/v1/responses", resp("oai/gpt-6.3-astra", "persistent"), nil, [2]string{"persistent", "disabled"}, [2]string{"persistent", "persistent"}},
		{"chat sent on responses", "/v1/chat/completions", chat("oai/gpt-6.3-astra", "persistent"), nil, [2]string{"persistent", "persistent"}, [2]string{"persistent", "persistent"}},
		{"chat's own disabled", "/v1/chat/completions", chat("relaychat/gpt-6.3-astra", "disabled"), nil, [2]string{"disabled", "disabled"}, [2]string{"disabled", "disabled"}},
	} {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", c.path, strings.NewReader(c.body))
		for k, vs := range c.h {
			req.Header[k] = vs
		}
		s.Handler().ServeHTTP(rec, req)
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", c.name, rec.Code, rec.Body)
		}
		var lines []string
		for until := time.Now().Add(20 * time.Second); len(lines) <= i && time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
			b, _ := os.ReadFile(usage.Path())
			lines = strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
		}
		if len(lines) != i+1 {
			t.Fatalf("%s: %d rows in the log, want %d", c.name, len(lines), i+1)
		}
		row := gjson.Parse(lines[i])
		r := usage.Record{Agent: row.Get("agent").String(), Endpoint: row.Get("ep").String(), Effort: row.Get("effort").String()}
		asked := row.Get("asked_effort").String()
		if got := [2]string{asked, r.Effort}; got != c.kept {
			t.Errorf("%s: the log has %q, want %q: %s", c.name, got, c.kept, lines[i])
		}
		if got := [2]string{usage.AskedLevel(r, asked), usage.SentLevel(r)}; got != c.want {
			t.Errorf("%s: the row reads %q, want %q: %s", c.name, got, c.want, lines[i])
		}
		kept := lastRoute(s)
		if len(kept.Tries) != 1 {
			t.Fatalf("%s: tries %+v", c.name, kept.Tries)
		}
		if got := [2]string{kept.Effort, kept.Tries[0].Effort}; got != c.kept {
			t.Errorf("%s: the trace has %q, want %q", c.name, got, c.kept)
		}
		if got := sessionRouteOf(kept); got.AskedEffort != c.want[0] || got.Effort != c.want[1] || got.Tries[0].Effort != c.want[1] {
			t.Errorf("%s: the route reads asked %q, sent %q, its try %q; want %q", c.name, got.AskedEffort, got.Effort, got.Tries[0].Effort, c.want)
		}
		if got := kept.Tries[0].Effort; got != c.kept[1] {
			t.Errorf("%s: naming the route wrote the trace's own: %q", c.name, got)
		}
	}
}
