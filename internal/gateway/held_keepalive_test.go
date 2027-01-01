package gateway

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func thinkingOn(t *testing.T, id, reply string, heard <-chan struct{}) {
	t.Helper()
	events := strings.SplitAfter(reply, "\n\n")
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		f := w.(http.Flusher)
		io.WriteString(w, events[0]+events[1]+events[2])
		f.Flush()
		select {
		case <-heard:
		case <-time.After(3 * time.Second):
			t.Error("no heartbeat after the thinking events")
		}
		for _, ev := range events[3:] {
			io.WriteString(w, ev)
		}
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{"m"}, Anthropic: up.URL}); err != nil {
		t.Fatal(err)
	}
}

// askThinking posts claudeCodeAsk to the gateway over HTTP and reads the reply as
// it comes, closing heard once a keepalive arrived.
func askThinking(t *testing.T, s *Server, model string, heard chan struct{}) (int, string) {
	t.Helper()
	gw := httptest.NewServer(s.Handler())
	t.Cleanup(gw.Close)
	resp, err := http.Post(gw.URL+"/v1/messages", "application/json", strings.NewReader(strings.Replace(claudeCodeAsk, "group/g", model, 1)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var once sync.Once
	var body strings.Builder
	rd := bufio.NewReader(resp.Body)
	for {
		line, err := rd.ReadString('\n')
		body.WriteString(line)
		if strings.HasPrefix(line, ": keepalive") {
			once.Do(func() { close(heard) })
		}
		if err != nil {
			break
		}
	}
	return resp.StatusCode, body.String()
}

func TestThinkingKeepsTheOpenStreamAndAccount(t *testing.T) {
	fresh(t)
	quietFast(t)
	heard := make(chan struct{})
	thinkingOn(t, "a", anthropicThoughtThenRefused, heard)
	b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "b", provider.Anthropic, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := askThinking(t, s, "auto/m", heard)
	alive := strings.Index(body, ": keepalive")
	if code != 200 || alive < 0 || !strings.Contains(body[:alive], "user wants") || !strings.Contains(body[alive:], `"stop_reason":"refusal"`) || strings.Contains(body, "from b") || b.n != 0 {
		t.Fatalf("%d %q (b %d)", code, body, b.n)
	}
	if strings.Count(body, "event: message_start") != 1 {
		t.Fatalf("one reply in the stream: %q", body)
	}
	r := lastRoute(s)
	if len(r.Tries) != 1 || r.Status != 200 {
		t.Fatalf("tries: %+v", r.Tries)
	}

	// thinking that goes on to its answer comes through whole after them
	fresh(t)
	heard = make(chan struct{})
	thinkingOn(t, "a", anthropicThoughtThenAnswered, heard)
	scriptedOn(t, "b", provider.Anthropic, &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}})
	orderedTestGroup(t, "m", "a/m", "b/m")
	code, body = askThinking(t, New(), "auto/m", heard)
	alive = strings.Index(body, ": keepalive")
	if code != 200 || alive < 0 || !strings.Contains(body[:alive], `"thinking":"hm"`) || !strings.Contains(body[alive:], "from a") || strings.Contains(body, "from b") {
		t.Fatalf("answered: %d %q", code, body)
	}

	fresh(t)
	heard = make(chan struct{})
	thinkingOn(t, "a", anthropicThoughtThenRefused, heard)
	code, body = askThinking(t, New(), "a/m", heard)
	if code != 200 || !strings.Contains(body, "user wants") || !strings.Contains(body, `"stop_reason":"refusal"`) || strings.Count(body, "event: message_start") != 1 {
		t.Fatalf("refused, nobody left: %d %q", code, body)
	}
}

// A stream's last event written after the agent went away reached nobody:
// the reply isn't whole, and the request is recorded as canceled (499), not
// as a 200 done (#751, a Claude Code run stopped by Alma's timeout).
func TestClientGoneRecordedAsCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	h := newHoldWriter(httptest.NewRecorder())
	h.ctx = ctx
	h.Header().Set("Content-Type", "text/event-stream")
	h.Write([]byte(sse(`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"m"}}`)))
	cancel()
	h.Write([]byte(sse(`event: message_stop` + "\n" + `data: {"type":"message_stop"}`)))
	if h.ended {
		t.Fatal("a stream ended after its agent left taken as whole")
	}

	// Claude Code's run stopped mid-reply, written to the holdWriter the
	// gateway gives it. Its stream ends one of two ways, whichever comes
	// first: abort closes the run's segment and relay ends the stream it
	// was encoding (message_stop), or Claude Code's output reaches its end
	// first, its reply unended, and it ends with an error event (#4822).
	// Neither is the reply made whole.
	fakeClaudeCalling(t)
	s := New()
	t.Cleanup(s.subscription.abortAll)
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	rec := saidOn("thinking it over")
	go func() {
		// its reply under way: its words reached the client
		select {
		case <-rec.said:
		case <-time.After(10 * time.Second):
		}
		cancel()
	}()
	h = newHoldWriter(rec)
	h.ctx = ctx
	p := provider.Provider{ID: "claude", Account: &provider.Account{Agent: "claude", User: "u"}}
	body := `{"model":"claude-sonnet-5","max_tokens":100,"stream":true,"messages":[{"role":"user","content":"hang on"}]}`
	var u Usage
	s.serveClaudeSubscription(h, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body)).WithContext(ctx), provider.Anthropic, p, "claude-sonnet-5", []byte(body), &u)
	got := rec.Body.String()
	if !strings.Contains(got, "thinking it over") || !strings.Contains(got, "event: message_stop") && !strings.Contains(got, "ended by MegaPie before it ended its reply") {
		t.Fatalf("the run's reply: %q", got)
	}
	if h.ended {
		t.Fatal("a Claude Code run stopped as its agent left taken as a whole reply, recorded as a 200")
	}
}
