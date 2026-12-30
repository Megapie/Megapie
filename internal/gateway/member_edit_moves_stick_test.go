package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// #6718: a provider's own accounts routed another way take the
// conversation at its next turn too, by the way chosen now; a save that
// leaves the routing as it was doesn't.
func TestReroutedAccountsTakeTheConversationAtItsNextTurn(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*provider.Provider)
		want string
	}{
		{"rerouted", func(p *provider.Provider) { p.Routing = provider.LeastUsed }, "a a b b"},
		{"renamed keeps its cache", func(p *provider.Provider) { p.Name = "Two" }, "a a a a"},
	} {
		t.Run(c.name, func(t *testing.T) {
			talk := talkOn(t)
			p := provider.Provider{ID: "two", Name: "2", Key: "a", Keys: []provider.KeyAccount{{Key: "b"}}, Models: []string{"m1"},
				Routing: provider.Ordered, Anthropic: talk.url + "/v1"}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			talk.turn(t, "two/m1")
			talk.turn(t, "two/m1")
			c.edit(&p)
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			talk.turn(t, "two/m1")
			talk.turn(t, "two/m1")
			talk.want(t, c.want)
		})
	}
}

// talk is one Claude Code conversation with a gateway in front of three
// providers, pa, pb and pc, each of one model and answering as itself.
type talk struct {
	s    *Server
	up   *talkUp
	url  string
	conv string
	got  []string
	n    int
}

func talkOn(t *testing.T) *talk {
	t.Helper()
	fresh(t)
	up := &talkUp{cacheWriter: cacheWriter{wrote: 2800}}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	for _, k := range []string{"a", "b", "c"} {
		if err := provider.Save(provider.Provider{ID: "p" + k, Name: "P" + strings.ToUpper(k), Key: k, Models: []string{"m1"}, Anthropic: srv.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
	}
	forgetRouting()
	k := &talk{s: New(), up: up, url: srv.URL}
	t.Cleanup(func() { k.s.subscription.abortAll() })
	return k
}

// turn is the user saying the next thing, tool the agent going on with
// the turn it is in, beside what else is in the message of its result.
func (k *talk) turn(t *testing.T, model string) {
	t.Helper()
	k.ask(t, model, `{"role":"user","content":"and more"}`, `{"role":"assistant","content":"done"}`)
}

func (k *talk) tool(t *testing.T, model string, beside ...string) {
	t.Helper()
	id := fmt.Sprintf("toolu_%d", k.n)
	parts := append([]string{`{"type":"tool_result","tool_use_id":"` + id + `","content":"ok"}`}, beside...)
	k.ask(t, model, `{"role":"user","content":[`+strings.Join(parts, ",")+`]}`,
		`{"role":"assistant","content":[{"type":"tool_use","id":"`+id+`","name":"Bash","input":{"command":"ls"}}]}`)
}

func (k *talk) ask(t *testing.T, model, says, answered string) {
	t.Helper()
	if k.conv != "" {
		k.conv += "," + answered + ","
	}
	k.conv += says
	k.n++
	body := `{"model":"` + model + `","max_tokens":100,"tools":[{"name":"Bash","input_schema":{"type":"object"}}],"messages":[` + k.conv + `]}`
	r := httptest.NewRequest("POST", "/v1/messages", strings.NewReader(body))
	r.Header.Set("x-claude-code-session-id", "s-talk")
	rec := httptest.NewRecorder()
	k.s.Handler().ServeHTTP(rec, r)
	if rec.Code != 200 {
		t.Fatalf("request %d: %d %s", k.n, rec.Code, rec.Body)
	}
	for _, who := range []string{"a", "b", "c"} {
		if strings.Contains(rec.Body.String(), "from "+who+`"`) {
			k.got = append(k.got, who)
			return
		}
	}
	t.Fatalf("request %d answered by nobody known: %s", k.n, rec.Body)
}

func (k *talk) want(t *testing.T, want string) {
	t.Helper()
	if got := strings.Join(k.got, " "); got != want {
		t.Fatalf("answered by %s, want %s", got, want)
	}
}

// restart is magpie quitting and starting again: what it holds in memory
// is gone, what it wrote is read back.
func (k *talk) restart(t *testing.T) {
	t.Helper()
	k.s.subscription.abortAll()
	flushSticks()
	sticks.Lock()
	sticks.m, sticks.from, sticks.mod = map[string]stick{}, "", time.Time{}
	sticks.Unlock()
	forgetRouting()
	k.s = New()
}

// talkUp is cacheWriter, but for the key it is told to refuse for now.
type talkUp struct {
	cacheWriter
	no string
}

func (u *talkUp) refuse(key string) { u.mu.Lock(); u.no = key; u.mu.Unlock() }

func (u *talkUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	u.mu.Lock()
	no := u.no
	u.mu.Unlock()
	if key := r.Header.Get("x-api-key"); no != "" && (key == no || r.Header.Get("Authorization") == "Bearer "+no) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("retry-after", "600")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`)
		return
	}
	u.cacheWriter.ServeHTTP(w, r)
}
