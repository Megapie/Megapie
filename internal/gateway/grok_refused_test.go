package gateway

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// What xAI answers with a 403, as its users' reports have the bodies
// (CLIProxyAPI, sub2api, inspect_ai), but for xaiOdd's sentence, which is
// one magpie doesn't know, and xaiOut's, whose code alone is the
// reporter's (IAn2018cs on X).
const (
	xaiCant    = `{"code":"permission-denied","error":"I'm sorry, I can't help with that request."}`
	xaiGuide   = `{"code":"permission-denied","error":"Content violates usage guidelines. "}`
	xaiBio     = `{"code":"The caller does not have permission to execute the specified operation","error":"Content violates usage guidelines. Team: 1f0a, API key ID: 2b3c, Model: grok-4.7, Failed check: SAFETY_CHECK_TYPE_BIO"}`
	xaiOdd     = `{"code":"permission-denied","error":"This request is not permitted."}`
	xaiOut     = `{"code":"personal-team-blocked:suspended","error":"Your team is suspended."}`
	xaiAway    = `{"code":"permission-denied","error":"Access to the chat endpoint is denied. Please ensure you're using the correct credentials. If you believe this is a mistake, please log into console.x.ai and update the permissions, or contact support."}`
	xaiSpent   = `{"code":"personal-team-blocked:spending-limit","error":"You have run out of credits or need a Grok subscription. Add credits at https://grok.com/?_s=usage or upgrade at https://grok.com/supergrok. [WKE=personal-team-blocked:spending-limit]"}`
	xaiNothing = `{"code":"permission-denied","error":"You have either run out of available resources or do not have an active Grok subscription. Manage subscriptions at https://grok.com"}`
	xaiStale   = `{"code":"permission-denied","error":"The OAuth2 access token could not be validated. [WKE=unauthenticated:bad-credentials]"}`
)

const grokFound = `{"type":"response.completed","response":{"id":"r1","object":"response","status":"completed","model":"grok-4.7","output":[{"type":"message","id":"msg_1","role":"assistant","status":"completed","content":[{"type":"output_text","text":"Found by grok.","annotations":[]}]}],"usage":{"input_tokens":5,"output_tokens":3,"total_tokens":8}}}`

// grokFake is xAI behind the Grok plugin's wire: what it answers each
// account (its key) for a body, and who was asked.
type grokFake struct {
	mu    sync.Mutex
	pid   string
	names map[string]string             // each account's key → k1, k2, … in the order they are asked
	ids   map[string]string             // k1, k2, … → the account's name
	said  func(key, body string) string // an error body (a 403's, or after its status: "402 {…}"), a stream's events ("event: …"), or "" to answer
	asked []string
	other *scripted
}

func (f *grokFake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	f.mu.Lock()
	if k := f.names[key]; k != "" {
		key = k
	}
	f.asked = append(f.asked, key)
	out := f.said(key, string(b))
	f.mu.Unlock()
	switch {
	case strings.HasPrefix(out, "event: "):
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, out)
	case out != "":
		status := http.StatusForbidden
		if n, rest, ok := strings.Cut(out, " "); ok && len(n) == 3 {
			if code, err := strconv.Atoi(n); err == nil {
				status, out = code, rest
			}
		}
		kind := "application/json"
		if strings.HasPrefix(out, "<") {
			kind = "text/html; charset=utf-8"
		}
		w.Header().Set("Content-Type", kind)
		w.WriteHeader(status)
		io.WriteString(w, out)
	default:
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "event: response.completed\ndata: "+grokFound+"\n\n")
	}
}

// says sets what the fake answers.
func (f *grokFake) says(said func(key, body string) string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.said = said
}

// since is who was asked since the last look.
func (f *grokFake) since() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := strings.Join(f.asked, " ")
	f.asked = nil
	return out
}

// again forgets what was refused and rests, for a test's next case on the
// same accounts.
func (f *grokFake) again() {
	noRests()
	f.since()
	f.other.n = 0
}

// grokGroup is the group G: a Grok subscription of so many accounts (k1,
// k2, …), served by a plugin as its own is, then, with other, another
// provider that answers.
func grokGroup(t *testing.T, accounts int, other bool) *grokFake {
	t.Helper()
	return pluginGroup(t, "grok", accounts, other)
}

// pluginGroup is grokGroup for the subscription another plugin serves.
func pluginGroup(t *testing.T, plug string, accounts int, other bool) *grokFake {
	t.Helper()
	t.Setenv("FAKE_GROK", "1")
	f := &grokFake{said: func(string, string) string { return xaiOdd }}
	f.pid = besideFake(t, plug, f)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	// the first is kept as "api key", the rest after it by a random name,
	// and they are asked in the order of their names
	f.names, f.ids = map[string]string{"k1": "k1"}, map[string]string{"k1": "api key"}
	var more []string
	keys := map[string]string{}
	for i := 2; i <= accounts; i++ {
		key := fmt.Sprintf("more%d", i)
		saved, err := plugin.APIKey(ctx, plug, 0, nil, key, plugin.NewAccount)
		if err != nil {
			t.Fatal(err)
		}
		more, keys[saved.Account] = append(more, saved.Account), key
	}
	slices.Sort(more)
	for i, id := range more {
		k := fmt.Sprintf("k%d", i+2)
		_, slot, _ := strings.Cut(id, "#")
		f.names[keys[id]], f.ids[k] = k, "api key ("+slot+")"
	}
	plugin.WaitListed(ctx)
	f.other = &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	members := []string{f.pid + "/grok-4.7"}
	if other {
		up := httptest.NewServer(f.other)
		t.Cleanup(up.Close)
		if err := provider.Save(provider.Provider{ID: "o", Name: "Other", Anthropic: up.URL, Models: []string{"grok-4.7"}, Key: "other-key"}); err != nil {
			t.Fatal(err)
		}
		members = append(members, "o/grok-4.7")
	}
	orderedTestGroup(t, "grok-4.7", members...)
	return f
}

// turns asks n turns of a conversation, each longer than the one before,
// and gives who of Grok's was asked on each and the last answer.
func (f *grokFake) turns(t *testing.T, s *Server, conv string, n int, want int) (asked []string, last string) {
	t.Helper()
	var said []string
	for i := range n {
		said = append(said, fmt.Sprintf("%s turn %d", conv, i))
		code, out := askConv(s, conv, said...)
		if code != want {
			t.Fatalf("%s turn %d: %d %s, want %d", conv, i, code, out, want)
		}
		asked, last = append(asked, f.since()), out
	}
	return asked, last
}

func wantAsked(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s: Grok's accounts asked, turn by turn: %q, want %q", what, got, want)
	}
}

// grokRest is the rest of the Grok account k's, if any.
func grokRest(t *testing.T, f *grokFake, k string) (Rest, bool) {
	t.Helper()
	restingUntil.Lock()
	defer restingUntil.Unlock()
	id := f.pid + "@" + strings.ToLower(f.ids[k])
	until, ok := restingUntil.m[id]
	if !ok || !time.Now().Before(until) {
		return Rest{}, false
	}
	r := restingUntil.note[id]
	r.Until = until
	return r, true
}

func TestSuspendedByTheirOwnWords(t *testing.T) {
	for _, c := range []struct{ plug, vendor, body string }{
		{"kiro", "Kiro", `{"type":"error","error":{"type":"permission_error","message":"Your User ID (d-1234567890.00000000-0000-0000-0000-000000000000) temporarily is suspended. We detected unusual user activity and locked it as a security precaution. To restore your access, please contact our support team to verify your identity: https://support.aws.amazon.com/#/contacts/kiro (TEMPORARILY_SUSPENDED)"}}`},
		{"autoclaw", "AutoClaw", `{"error":{"message":"AutoClaw: The account has been banned","type":"permission_error","code":410004}}`},
	} {
		t.Run(c.plug, func(t *testing.T) {
			f := pluginGroup(t, c.plug, 2, true)
			f.says(func(string, string) string { return c.body })
			s := New()
			got, _ := f.turns(t, s, "conv-1", 3, 403)
			wantAsked(t, c.vendor, got, "k1", "k1", "k1")
			if f.other.n != 0 || len(RestsUnder(f.pid+"@")) != 0 {
				t.Fatalf("switched or rested after %s rejected the request", c.vendor)
			}
		})
	}
}

func TestGrokRefusedInItsStream(t *testing.T) {
	f := grokGroup(t, 1, true)
	event := func(name string, v any) string {
		b, _ := json.Marshal(v)
		return "event: " + name + "\ndata: " + string(b) + "\n\n"
	}
	split := func(body string) (code, msg string) {
		var v struct{ Code, Error string }
		if err := json.Unmarshal([]byte(body), &v); err != nil {
			t.Fatal(err)
		}
		return v.Code, v.Error
	}
	failed := func(body string) string {
		code, msg := split(body)
		return event("response.failed", map[string]any{"type": "response.failed", "response": map[string]any{"id": "r1", "status": "failed", "error": map[string]string{"code": code, "message": msg}}})
	}
	bare := func(body string) string {
		code, msg := split(body)
		return event("error", map[string]string{"type": "error", "code": code, "message": msg})
	}
	begun := event("response.created", map[string]any{"type": "response.created", "response": map[string]any{"id": "r1", "status": "in_progress"}}) +
		event("response.output_text.delta", map[string]any{"type": "response.output_text.delta", "item_id": "msg_1", "output_index": 0, "content_index": 0, "delta": "Well, "})
	s := New()
	for _, c := range []struct{ name, events, words string }{
		{"failed", failed(xaiOdd), "not permitted"},
		{"content", failed(xaiCant), "help with that"},
		{"error", bare(xaiGuide), "usage guidelines"},
		{"suspended", failed(xaiOut), "suspended"},
		{"denied", bare(xaiAway), "denied"},
		{"after text", begun + failed(xaiCant), "help with that"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.says(func(string, string) string { return c.events })
			for range 2 {
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"auto/grok-4.7","stream":true,"input":"test"}`)))
				if got := f.since(); rec.Code != 200 || !strings.Contains(rec.Body.String(), c.words) || got != "k1" || f.other.n != 0 || len(RestsUnder(f.pid+"@")) != 0 {
					t.Fatalf("%d %s, asked %q, alternate %d", rec.Code, rec.Body, got, f.other.n)
				}
			}
		})
	}
}

// xAI's refusals, told apart: what is about the conversation, and what
// stays as it was read.
func TestXAIRefusalTellsApart(t *testing.T) {
	f := grokGroup(t, 2, false)
	grok, err := provider.Find(f.pid)
	if err != nil {
		t.Fatal(err)
	}
	key := provider.Provider{ID: "xai", Name: "xAI", Key: "k", Chat: "https://api.x.ai/v1"}
	relay := provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "https://relay.example.com/v1"}
	remote := provider.Provider{ID: "remote", Name: "Office", Key: "k", Chat: "http://office.local:3425/v1", Preset: provider.RemoteMagpiePreset}
	noResources := readError([]byte(xaiNothing))
	stale := readError([]byte(xaiStale))
	for _, c := range []struct {
		what   string
		p      provider.Provider
		status int
		body   string

		fail string
	}{
		{"can't help", *grok, 403, xaiCant, failOther},
		{"guidelines", *grok, 403, xaiGuide, failOther},
		{"its own code", *grok, 403, xaiBio, failOther},
		{"unknown", *grok, 403, xaiOdd, failOther},
		{"unknown, naming its code again", *grok, 403, `{"code":"permission-denied","error":"Not allowed. [WKE=permission-denied]"}`, failOther},
		{"code alone", *grok, 403, `{"code":"permission-denied"}`, failOther},
		{"suspended", *grok, 403, xaiOut, failRestricted},
		{"chat endpoint", *grok, 403, xaiAway, failRestricted},
		{"spending limit", *grok, 403, xaiSpent, failCredit},
		{"no resources", *grok, 403, xaiNothing, noResources.failureOf(&candidate{p: relay}, 403)},
		{"stale token", *grok, 403, xaiStale, stale.failureOf(&candidate{p: relay}, 403)},
		{"empty", *grok, 403, "", failOther},
		{"401", *grok, 401, `{"code":"unauthenticated","error":"No credentials"}`, failOther},
		// a key on api.x.ai: its permission-denied is most often what the
		// key may do, so only a sentence about the content is read
		{"a key, content", key, 403, xaiGuide, failOther},
		{"a key, unknown", key, 403, xaiOdd, failOther},
		{"a key, suspended", key, 403, xaiOut, failRestricted},
		// another vendor's words are its own
		{"a relay, content", relay, 403, xaiCant, failOther},
		{"a relay, unknown", relay, 403, xaiOdd, failOther},
		{"a relay, suspended", relay, 403, xaiOut, failCredit},
		{"a relay, chat endpoint", relay, 403, xaiAway, failOther},
		{"a remote, unknown", remote, 403, xaiOdd, failOther},
	} {
		text := readError([]byte(c.body))
		if got := text.failureOf(&candidate{p: c.p}, c.status); got != c.fail {
			t.Errorf("%s: failureOf = %q, want %q", c.what, got, c.fail)
		}
	}
}

func TestGrokRefusedConversationGoesToSameAccount(t *testing.T) {
	f := grokGroup(t, 2, true)
	s := New()
	for _, body := range []string{xaiCant, xaiOdd, xaiOut, xaiAway, xaiGuide, xaiBio, xaiSpent, xaiNothing, xaiStale} {
		f.says(func(string, string) string { return body })
		got, _ := f.turns(t, s, "conversation", 2, 403)
		wantAsked(t, body, got, "k1", "k1")
		if f.other.n != 0 || len(RestsUnder(f.pid+"@")) != 0 {
			t.Fatal("switched or held a rejected request")
		}
	}
	f.says(func(string, string) string { return "" })
	got, out := f.turns(t, s, "conversation", 1, 200)
	wantAsked(t, "after refusal", got, "k1")
	if !strings.Contains(out, "Found by grok") {
		t.Fatalf("missing successful reply: %s", out)
	}
}
