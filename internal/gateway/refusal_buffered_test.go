package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// The ChatGPT backend holding a gpt-6.x reply back for extra safety checks,
// as it did for Koohoko (#248): it says so in a response.metadata event,
// reasons a while, and then fails the response with bio_policy.
var bufferedStart = []string{
	`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"r0","status":"in_progress"}}`,
	`event: response.metadata` + "\n" + `data: {"type":"response.metadata","response_id":"r0","metadata":{"type":"safety_buffering","use_cases":["bio"],"reasons":["user_risk"]}}`,
	`event: response.in_progress` + "\n" + `data: {"type":"response.in_progress","response":{"id":"r0","status":"in_progress"}}`,
}

const bioFailed = `event: response.failed` + "\n" + `data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"bio_policy","message":"This content was flagged for possible biological risk."}}}`

func TestRefusalAfterResponseMetadataGoesToClient(t *testing.T) {
	for _, x := range []struct {
		name string
		lead []string
	}{
		{"safety buffering", bufferedStart},
		{"moderation metadata", []string{bufferedStart[0],
			`data: {"type":"response.metadata","metadata":{"openai_chatgpt_moderation_metadata":{"presentation":"inline"}}}`}},
	} {
		t.Run(x.name, func(t *testing.T) {
			codexSignedIn(t, "spare@example.com")
			if err := provider.SetRouting("codex", provider.Ordered); err != nil {
				t.Fatal(err)
			}
			var tried []string
			chatgptRefusing(t, &tried, func(w http.ResponseWriter) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, sse(append(append([]string{}, x.lead...), bioFailed)...))
			})
			s := New()
			code, body := codexAskOn(s, `{"model":"gpt-5.5","stream":true,"input":"ping"}`)
			if code != 200 || !strings.Contains(body, "response.failed") || !strings.Contains(body, "bio_policy") || strings.Contains(body, "pong") || strings.Join(tried, ",") != "acct-1" {
				t.Fatalf("status %d: %s (tried %v)", code, body, tried)
			}
			if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil {
				t.Fatalf("tries: %+v", r.Tries)
			}
		})
	}
}

func TestBoundRefusalNeverSwitchesAccounts(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	sticks.Lock()
	sticks.m = map[string]stick{}
	sticks.Unlock()
	var tried []string
	chatgptRefusing(t, &tried, refusing400)
	typeCodexModels(t, "gpt-5.5")
	b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "b", provider.Anthropic, b)
	change(t, "b", func(p *provider.Provider) { p.Models = []string{"gpt-5.5"} })
	orderedTestGroup(t, "gpt-5.5", "b/gpt-5.5", "codex/gpt-5.5")
	s := New()
	g, ms, _ := provider.FindGroup("auto/gpt-5.5")
	cands, _ := s.planGroup(g, ms, provider.Responses)
	var own candidate
	for _, c := range cands {
		if c.p.ID == "codex" {
			own = c
			break
		}
	}
	if own.p.ID == "" {
		t.Fatalf("no Codex account in %+v", cands)
	}
	// within a turn: a tool's result sent back
	body := `{"model":"auto/gpt-5.5","stream":true,"input":[{"role":"user","content":[{"type":"input_text","text":"run it"}]},` +
		`{"type":"function_call","call_id":"c1","name":"shell","arguments":"{}"},{"type":"function_call_output","call_id":"c1","output":"ok"}]}`
	sticks.Lock()
	sticks.m[provider.GroupPrefix+g.ID+"|"+conversationID(http.Header{}, []byte(body))] = stick{rest: own.rest, who: own.who(), model: own.model, turn: 1, at: time.Now()}
	sticks.Unlock()
	code, out := codexAskOn(s, body)
	if code != 400 || out != bioPolicy || strings.Join(tried, ",") != "acct-1" || b.n != 0 {
		t.Fatalf("status %d: %s (codex %v, b %d)", code, out, tried, b.n)
	}
	r := lastRoute(s)
	if r.Affinity == nil || !r.Affinity.Kept || len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Status != 400 || r.Tries[0].Rest != nil {
		t.Fatalf("affinity %+v, tries: %+v", r.Affinity, r.Tries)
	}
}
