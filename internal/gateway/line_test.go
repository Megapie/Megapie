package gateway

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// lineVendor answers every request the gateway sends, each after as long as
// takes says of it, and notes who came to which key when. It is asked in a
// synctest bubble, so a minute's wait takes no time and two events never
// race.
type lineVendor struct {
	began time.Time
	takes map[string]time.Duration
	convo map[string]string // the conversation a request says it is of
	mu    sync.Mutex
	sent  []string
}

var (
	lineAsk    = regexp.MustCompile(`"(r\d+)"`)
	lineAnswer = regexp.MustCompile(`"ok"|0\.5|iVBORw0KGgo=|ID3`)
)

func (v *lineVendor) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	tag := lineAsk.FindStringSubmatch(string(b))[1]
	v.mu.Lock()
	who := cmp.Or(r.Header.Get("chatgpt-account-id"), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	v.sent = append(v.sent, fmt.Sprintf("%s %s %s", tag, who, time.Since(v.began)))
	v.mu.Unlock()
	select {
	case <-time.After(v.takes[tag]):
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
	return lineReply(r), nil
}

// lineReply is a vendor's answer to r, whole.
func lineReply(r *http.Request) *http.Response {
	kind, reply := "application/json", `{"id":"x","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":1,"total_tokens":4}}`
	switch {
	case strings.HasSuffix(r.URL.Path, "/embeddings"):
		reply = `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.5]}],"usage":{"prompt_tokens":3,"total_tokens":3}}`
	case strings.HasSuffix(r.URL.Path, "/images/generations"):
		reply = `{"created":1,"data":[{"b64_json":"iVBORw0KGgo="}]}`
	case strings.HasSuffix(r.URL.Path, "/audio/speech"):
		kind, reply = "audio/mpeg", "ID3"
	case strings.HasSuffix(r.URL.Path, "/responses"):
		kind, reply = "text/event-stream", sse(
			`data: {"type":"response.created","response":{"id":"r","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"ok"}`,
			`data: {"type":"response.completed","response":{"id":"r","usage":{"input_tokens":3,"output_tokens":1}}}`)
	}
	return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {kind}}, Body: io.NopCloser(strings.NewReader(reply)), Request: r}
}

// lineUp sends s one request after another, each at the time at has for it,
// and answers what each agent was told ("r1 answered"), in the order they were
// answered. path and body are the call, body with a %q for who asks. An
// agent told nothing in an hour hangs up.
func lineUp(s *Server, v *lineVendor, path, body string, at ...time.Duration) []string {
	s.client = &http.Client{Transport: rpmTransport{v}}
	v.began = time.Now()
	var mu sync.Mutex
	var told []string
	var wg sync.WaitGroup
	for i, d := range at {
		tag := fmt.Sprintf("r%d", i+1)
		wg.Go(func() {
			time.Sleep(d)
			ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
			defer cancel()
			rec := httptest.NewRecorder()
			req := httptest.NewRequestWithContext(ctx, "POST", path, strings.NewReader(fmt.Sprintf(body, tag)))
			req.Header.Set("Content-Type", "application/json")
			if v.convo[tag] != "" {
				req.Header.Set(SessionHeader, v.convo[tag])
			}
			if strings.HasPrefix(path, CodexPath) {
				// Codex's own, signed in to ChatGPT
				req.Header.Set("Authorization", "Bearer chatgpt-token")
				req.Header.Set("chatgpt-account-id", "acct-1")
			}
			s.Handler().ServeHTTP(rec, req)
			said := tag + " answered"
			if rec.Code != 200 || !lineAnswer.MatchString(rec.Body.String()) {
				said = fmt.Sprintf("%s %d at %s: %s", tag, rec.Code, time.Since(v.began), rec.Body)
			}
			mu.Lock()
			told = append(told, said)
			mu.Unlock()
		})
	}
	wg.Wait()
	return told
}

const lineChat = `{"model":"%s","messages":[{"role":"user","content":%%q}]}`

func everySecond(n int) []time.Duration {
	at := make([]time.Duration, n)
	for i := range at {
		at[i] = time.Duration(i) * time.Second
	}
	return at
}

// A key held to one request at once and two a minute: each request goes to
// the vendor in the order it came, and is answered. The fourth's place in
// the minute comes while the third, a long one, still has the slot: it used
// to lose both and go behind the two after it.
func TestMaxRPMKeepsTheLine(t *testing.T) {
	for _, c := range []struct{ name, path, body string }{
		{"chat", rlPath, fmt.Sprintf(lineChat, "v/m")},
		{"embeddings", "/v1/embeddings", `{"model":"v/text-embedding-3-small","input":%q}`},
		{"image", "/v1/images/generations", `{"model":"v/gpt-image-1","prompt":%q}`},
		{"speech", "/v1/audio/speech", `{"model":"v/gpt-4o-mini-tts","input":%q,"voice":"alloy"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			if err := provider.Save(provider.Provider{ID: "v", Name: "V", Key: "k", Chat: "http://v.test/v1", MaxConcurrency: new(1), MaxRPM: 2,
				Models: []string{"m", "text-embedding-3-small", "gpt-image-1", "gpt-4o-mini-tts"}}); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				v := &lineVendor{takes: map[string]time.Duration{}}
				for i := range 6 {
					v.takes[fmt.Sprintf("r%d", i+1)] = 15 * time.Second
				}
				v.takes["r3"] = 30 * time.Second
				told := lineUp(New(), v, c.path, c.body, everySecond(6)...)
				if want := []string{"r1 answered", "r2 answered", "r3 answered", "r4 answered", "r5 answered", "r6 answered"}; !slices.Equal(told, want) {
					t.Errorf("the agents were told %q", told)
				}
				if want := []string{"r1 k 0s", "r2 k 15s", "r3 k 1m1s", "r4 k 1m31s", "r5 k 2m2s", "r6 k 2m32s"}; !slices.Equal(v.sent, want) {
					t.Errorf("the vendor saw %q", v.sent)
				}
			})
		})
	}
}

// A request waiting for its minute has the slot it waits with: past it the
// provider queues as many as the user lets it, and says at once that it is
// full. It let the slot go, and those after it waited for minutes of their
// own and were told only then, or not at all.
func TestMaxRPMWaiterCountsInTheQueue(t *testing.T) {
	for _, c := range []struct {
		name string
		p    provider.Provider
		lane Lane // as r2 waits for its minute, r3 behind it if it may
		sent []string
		told []string
	}{
		{"queue none", provider.Provider{NoQueue: true}, Lane{Waiting: 1, Limit: 1},
			[]string{"r1 k 0s", "r2 k 1m1s"},
			[]string{"r1 answered", "r3 429 at 20s: set to queue none", "r4 429 at 30s: set to queue none", "r2 answered"}},
		{"one queued", provider.Provider{QueueLimit: 1}, Lane{Waiting: 2, Limit: 1},
			[]string{"r1 k 0s", "r2 k 1m1s", "r3 k 2m2s"},
			[]string{"r1 answered", "r4 429 at 30s: its queue is full (1 waiting)", "r2 answered", "r3 answered"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			p := c.p
			p.ID, p.Name, p.Key, p.Chat, p.Models = "v", "V", "k", "http://v.test/v1", []string{"m"}
			p.MaxConcurrency, p.MaxRPM = new(1), 1
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			synctest.Test(t, func(t *testing.T) {
				v := &lineVendor{takes: map[string]time.Duration{"r1": 5 * time.Second, "r2": 5 * time.Second, "r3": 5 * time.Second, "r4": 5 * time.Second}}
				s, lane := New(), make(chan Lane, 1)
				time.AfterFunc(25*time.Second, func() { lane <- s.Lanes()["v#"+provider.KeyID("k")] })
				told := lineUp(s, v, rlPath, fmt.Sprintf(lineChat, "v/m"), 0, 10*time.Second, 20*time.Second, 30*time.Second)
				if got := <-lane; got != c.lane {
					t.Errorf("the lane shows %+v, want %+v", got, c.lane)
				}
				if !slices.EqualFunc(told, c.told, func(got, want string) bool {
					when, why, _ := strings.Cut(want, ": ")
					return strings.HasPrefix(got, when) && strings.Contains(got, why)
				}) {
					t.Errorf("the agents were told %q", told)
				}
				if !slices.Equal(v.sent, c.sent) {
					t.Errorf("the vendor saw %q", v.sent)
				}
			})
		})
	}
}

// Three requests wait for a full key as another key's minute opens for one.
// One goes there; the others stay in the line they are in, and are sent as
// the full key frees. All three used to leave it for the one place.
func TestOneWaiterTakesTheMinuteThatOpens(t *testing.T) {
	fresh(t)
	for _, p := range []provider.Provider{
		{ID: "a", Name: "A", Key: "a", MaxConcurrency: new(1)},
		{ID: "b", Name: "B", Key: "b", MaxRPM: 1},
	} {
		p.Chat, p.Models = "http://"+p.ID+".test/v1", []string{"m"}
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m", "a/m", "b/m")
	synctest.Test(t, func(t *testing.T) {
		v := &lineVendor{takes: map[string]time.Duration{"r1": 70 * time.Second, "r2": 5 * time.Second, "r3": 5 * time.Second, "r4": 5 * time.Second, "r5": 5 * time.Second}}
		told := lineUp(New(), v, rlPath, fmt.Sprintf(lineChat, "auto/m"), everySecond(5)...)
		for _, said := range told {
			if !strings.HasSuffix(said, " answered") {
				t.Errorf("an agent was told %q", said)
			}
		}
		var went []string
		for _, s := range v.sent {
			_, where, _ := strings.Cut(s, " ")
			went = append(went, where)
		}
		if want := []string{"a 0s", "b 1s", "b 1m2s", "a 1m10s", "a 1m15s"}; !slices.Equal(went, want) {
			t.Errorf("the vendors saw %q", v.sent)
		}
	})
}

// A request that waits for a busy key is moved to another as it frees, and
// turned away there, that key's conversations full. Sent by the first after
// all, it counts in the first one's minute. The place it had booked at the
// other was taken for it, and the first sent one more than its limit.
func TestMaxRPMCountsAtTheKeyThatSends(t *testing.T) {
	fresh(t)
	if err := provider.Save(provider.Provider{ID: "v", Name: "V", Key: "a", Keys: []provider.KeyAccount{{Name: "B", Key: "b"}}, Chat: "http://v.test/v1", Models: []string{"m"},
		Routing: provider.Ordered, MaxConcurrency: new(1), MaxRPM: 3, MaxSessions: 2}); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		v := &lineVendor{
			takes: map[string]time.Duration{"r1": 30 * time.Second, "r2": 3 * time.Second, "r3": 10 * time.Second, "r4": 5 * time.Second, "r5": time.Second, "r6": time.Second},
			convo: map[string]string{"r1": "one", "r2": "two", "r3": "three", "r4": "four", "r5": "one", "r6": "one"},
		}
		told := lineUp(New(), v, rlPath, fmt.Sprintf(lineChat, "v/m"), 0, time.Second, 5*time.Second, 6*time.Second, 36*time.Second, 42*time.Second)
		if want := []string{"r2 answered", "r3 answered", "r1 answered", "r4 answered", "r5 answered", "r6 answered"}; !slices.Equal(told, want) {
			t.Errorf("the agents were told %q", told)
		}
		if want := []string{"r1 a 0s", "r2 b 1s", "r3 b 5s", "r4 a 30s", "r5 a 36s", "r6 a 1m1s"}; !slices.Equal(v.sent, want) {
			t.Errorf("the vendor saw %q", v.sent)
		}
	})
}

// nearAt stands in for the usage of ChatGPT accounts, read whenever asked.
func nearAt(t *testing.T, used map[string]float64) {
	t.Helper()
	a, at, now := allowances, usageRead, readUsageNow
	t.Cleanup(func() { allowances, usageRead, readUsageNow = a, at, now })
	allowances = func(agent string) map[string]provider.Allowance {
		all := map[string]provider.Allowance{}
		for user, n := range used {
			all[user] = provider.Allowance{{Used: n, Resets: time.Now().Add(2 * time.Hour), Span: 5 * time.Hour}}
		}
		return all
	}
	usageRead = func(string, string) (time.Time, bool, bool) { return time.Now(), false, true }
	readUsageNow = func(context.Context, string, ...string) bool { return true }
	// the version Codex is told by is looked up on the computer once and
	// kept: looked up in a bubble, no other test could look again
	provider.CodexClientVersion()
}

// Two ChatGPT accounts, one held to one request at once and busy, the other
// near its usage cap, where it takes one turn at a time. The two agents
// waiting go there one after the other. They used to wait for each other
// for good, one with the account's turn, one with a slot of it.
func TestNearCapTurnAndSlotNeverWaitOnEachOther(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	if err := provider.SetRouting("codex", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAccountConcurrency("codex", "me@example.com", new(1)); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAccountCap("codex", "spare@example.com", 90); err != nil {
		t.Fatal(err)
	}
	nearAt(t, map[string]float64{"me@example.com": 20, "spare@example.com": 86})
	synctest.Test(t, func(t *testing.T) {
		v := &lineVendor{takes: map[string]time.Duration{"r1": time.Minute, "r2": 10 * time.Second, "r3": 10 * time.Second, "r4": 10 * time.Second}}
		told := lineUp(New(), v, "/v1/responses", `{"model":"codex/gpt-5.5","stream":true,"input":%q}`, everySecond(4)...)
		for _, said := range told {
			if !strings.HasSuffix(said, " answered") {
				t.Errorf("an agent was told %q", said)
			}
		}
		var went []string
		for _, s := range v.sent {
			_, where, _ := strings.Cut(s, " ")
			went = append(went, where)
		}
		if want := []string{"acct-1 0s", "acct-2 1s", "acct-2 11s", "acct-2 21s"}; !slices.Equal(went, want) {
			t.Errorf("the vendor saw %q", v.sent)
		}
	})
}

// The one waiting is given the account near its cap, its turn and a slot,
// and as it goes another request is there, one that takes no turn, as a
// drawing. It waits for that one with the turn alone: the slot it was given
// counted as one still out, and it would have waited for itself.
func TestNearCapTurnWaitsForThoseThereAsItGoes(t *testing.T) {
	codexSignedIn(t, "spare@example.com")
	if err := cmp.Or(provider.SetRouting("codex", provider.Ordered), provider.SetAccountConcurrency("codex", "me@example.com", new(1)),
		provider.SetAccountCap("codex", "spare@example.com", 90)); err != nil {
		t.Fatal(err)
	}
	nearAt(t, map[string]float64{"me@example.com": 20, "spare@example.com": 86})
	synctest.Test(t, func(t *testing.T) {
		v := &lineVendor{takes: map[string]time.Duration{"r1": time.Minute, "r2": 10 * time.Second, "r3": 10 * time.Second}}
		s := New()
		nearPlanned = func() {
			if s.Lanes()["codex@spare@example.com"].Busy == 0 || time.Since(v.began) != 11*time.Second {
				return
			}
			drawing, _ := s.lanes.acquire(t.Context(), "codex@spare@example.com", 0)
			time.AfterFunc(5*time.Second, drawing)
		}
		defer func() { nearPlanned = nil }()
		told := lineUp(s, v, "/v1/responses", `{"model":"codex/gpt-5.5","stream":true,"input":%q}`, everySecond(3)...)
		if want := []string{"r2 answered", "r3 answered", "r1 answered"}; !slices.Equal(told, want) {
			t.Errorf("the agents were told %q", told)
		}
		if want := []string{"r1 acct-1 0s", "r2 acct-2 1s", "r3 acct-2 16s"}; !slices.Equal(v.sent, want) {
			t.Errorf("the vendor saw %q", v.sent)
		}
	})
}
