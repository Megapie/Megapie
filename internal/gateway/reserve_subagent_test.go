package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// badGateway stands in for the ChatGPT backend: it answers the next fails
// subagent requests (collab_spawn) acct-1 is sent with a 502 gateway
// page, every other request with a reply naming the account, a cache read
// with it.
type badGateway struct {
	mu    sync.Mutex
	fails int
	asked []string // account, as each request came
}

func (b *badGateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	acct := r.Header.Get("chatgpt-account-id")
	b.mu.Lock()
	b.asked = append(b.asked, acct)
	fail := b.fails > 0 && acct == "acct-1" && r.Header.Get("x-openai-subagent") == "collab_spawn"
	if fail {
		b.fails--
	}
	b.mu.Unlock()
	if fail {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, "<html><body><h1>502 Bad Gateway</h1></body></html>")
		return
	}
	io.WriteString(w, sse(
		`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
		fmt.Sprintf(`data: {"type":"response.output_text.delta","delta":"from %s"}`, acct),
		`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":60000,"input_tokens_details":{"cached_tokens":50000},"output_tokens":10}}}`))
}

func (b *badGateway) failNext(n int) {
	b.mu.Lock()
	b.fails = n
	b.mu.Unlock()
}

func (b *badGateway) take() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := b.asked
	b.asked = nil
	return out
}

// codexAgentTurn sends a turn of Codex's thread session on its own model,
// a subagent's (collab_spawn, its lead parent) when parent is set.
func codexAgentTurn(s *Server, session, parent, input string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	body := `{"model":"gpt-5.5","stream":true,"input":[` + input + `]}`
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	req.Header.Set("session_id", session)
	if parent != "" {
		req.Header.Set("x-openai-subagent", "collab_spawn")
		req.Header.Set("x-codex-parent-thread-id", parent)
	}
	s.Handler().ServeHTTP(rec, req)
	return rec
}

func refusedSubagent(t *testing.T, s *Server, b *badGateway, worker string) {
	t.Helper()
	rec := codexAgentTurn(s, worker, "lead-1", workerTask)
	checkReply(t, rec.Code, rec.Body.String(), 502, "502 Bad Gateway")
	tried := b.take()
	r := lastRoute(s)
	if len(tried) != 1 || tried[0] != "acct-1" || len(r.Tries) != 1 || r.Tries[0].Rest != nil {
		t.Fatalf("subagent sent to %v: %+v", tried, r.Tries)
	}
	checkNoAccountPenalty(t, "codex@me@example.com", "codex@spare@example.com")
}

func TestReserveKeepsNoSubagentAfterOneBadGateway(t *testing.T) {
	s, b, turn := reserveBehind(t)
	turn("lead", "lead-1", "", leadAsk, "acct-1")
	// the first answers 502: the reserve takes the request
	b.failNext(1)
	refusedSubagent(t, s, b, "worker-1")
	turn("the subagent sends again", "worker-1", "lead-1", workerTask, "acct-1")
	turn("a new subagent", "worker-2", "lead-1", workerTask, "acct-1")
	turn("the lead's next turn", "lead-1", "", leadAsk+replyOf("acct-1"), "acct-1")
	turn("the subagent's turn after", "worker-1", "lead-1", workerTask+replyOf("acct-1"), "acct-1")
}

func TestReserveDoesNotTakeOverAfterRepeatedBadGateway(t *testing.T) {
	s, b, turn := reserveBehind(t)
	turn("lead", "lead-1", "", leadAsk, "acct-1")
	b.failNext(2)
	refusedSubagent(t, s, b, "worker-1")
	refusedSubagent(t, s, b, "worker-2")
	turn("the lead keeps its account", "lead-1", "", leadAsk+replyOf("acct-1"), "acct-1")
	if a := lastRoute(s).Affinity; a == nil || a.Why == "resting" {
		t.Fatalf("lead lost its affinity: %+v", a)
	}
}

const workerTask = `{"type":"message","role":"user","content":[{"type":"input_text","text":"look into the tests"}]}`

// replyOf is acct's reply to the turn before, and the user's next.
func replyOf(acct string) string {
	return `,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"from ` + acct + `"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}`
}

// reserveBehind is Codex signed in to acct-1, with acct-2 its reserve
// (accounts at once 1), on the backend b, and turn: a turn sent, which
// acct want must answer.
func reserveBehind(t *testing.T) (*Server, *badGateway, func(what, session, parent, input, want string)) {
	t.Helper()
	codexSignedIn(t, "spare@example.com")
	b := &badGateway{}
	up := httptest.NewServer(b)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	one := 1
	if err := provider.SetAtOnce("codex", &one); err != nil {
		t.Fatal(err)
	}
	s := New()
	return s, b, func(what, session, parent, input, want string) {
		t.Helper()
		rec := codexAgentTurn(s, session, parent, input)
		asked := b.take()
		if len(asked) != 1 || asked[0] != want || rec.Code != 200 || !strings.Contains(rec.Body.String(), "from "+want) {
			var why string
			if a := lastRoute(s).Affinity; a != nil {
				why = a.Why
			}
			t.Fatalf("%s: %d, accounts asked %v, affinity %q; want answered by %s: %s", what, rec.Code, asked, why, want, rec.Body.String())
		}
	}
}
