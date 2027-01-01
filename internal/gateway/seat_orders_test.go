package gateway

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// Requests held to a key's limits, in every order they can come, be
// answered, be refused, be given up and wait. Whatever the order: a vendor
// gets no more of a key's than its limits let it; those that can go to one
// key alone go in the order they came; none waits while a key it may go to
// has room; every agent that stays is answered; nothing is held once all are.
//
// Each order is played from the start on the real gateway, time and vendor
// alone made up. An order is what happens between two moments with nothing
// left for the gateway to do; which of two of its goroutines runs first
// within one is left to the scheduler.
func TestSeatsInEveryOrder(t *testing.T) {
	chat := func(model string, keys ...string) seatAsk {
		return seatAsk{path: rlPath, body: fmt.Sprintf(lineChat, model), keys: keys}
	}
	embed := seatAsk{path: "/v1/embeddings", body: `{"model":"v/text-embedding-3-small","input":%q}`, keys: []string{"v"}}
	codex := func(caller *string, keys ...string) seatAsk {
		return seatAsk{path: "/v1/responses", body: `{"model":"codex/gpt-5.5","stream":true,"input":%q}`, keys: keys, caller: caller}
	}
	save := func(t *testing.T, ps ...provider.Provider) {
		for _, p := range ps {
			p.Name, p.Key, p.Chat, p.Models = p.ID, p.ID, "http://"+p.ID+".test/v1", []string{"m", "text-embedding-3-small"}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
		}
	}
	// me@example.com held to one request at once, and spare@example.com to
	// 90% of its allowance: near that it takes one turn at a time
	spareAt := func(used float64) func(*testing.T) {
		return func(t *testing.T) {
			codexSignedIn(t, "spare@example.com")
			if err := cmp.Or(provider.SetRouting("codex", provider.Ordered), provider.SetAccountConcurrency("codex", "me@example.com", new(1)),
				provider.SetAccountCap("codex", "spare@example.com", 90)); err != nil {
				t.Fatal(err)
			}
			nearAt(t, map[string]float64{"me@example.com": 20, "spare@example.com": used})
		}
	}
	either := slices.Repeat([]seatAsk{codex(nil, "acct-1", "acct-2")}, 4)
	var held, free string // two gateway keys, one held to one request at once
	one := seatLimit{atOnce: 1}
	for _, x := range []seatSetup{
		{
			name: "one key, a chat and embeddings", save: func(t *testing.T) {
				save(t, provider.Provider{ID: "v", MaxConcurrency: new(1), MaxRPM: 1})
			},
			keys: map[string]seatLimit{"v": {atOnce: 1, perMinute: 1}},
			asks: []seatAsk{chat("v/m", "v"), embed, chat("v/m", "v"), embed}, waits: 2, leaves: 1,
		},
		{
			name: "one key, two at once", save: func(t *testing.T) {
				save(t, provider.Provider{ID: "v", MaxConcurrency: new(2), MaxRPM: 2})
			},
			keys: map[string]seatLimit{"v": {atOnce: 2, perMinute: 2}},
			asks: []seatAsk{chat("v/m", "v"), embed, chat("v/m", "v"), embed}, waits: 2,
		},
		{
			name: "a group of two", save: func(t *testing.T) {
				save(t, provider.Provider{ID: "a", MaxConcurrency: new(1)}, provider.Provider{ID: "b", MaxRPM: 1})
				orderedTestGroup(t, "m", "a/m", "b/m")
			},
			keys: map[string]seatLimit{"a": one, "b": {perMinute: 1}},
			asks: []seatAsk{chat("auto/m", "a", "b"), chat("auto/m", "a", "b"), chat("auto/m", "a", "b"), chat("a/m", "a")}, waits: 1, leaves: 1,
		},
		{
			name: "a group that caps its members", save: func(t *testing.T) {
				writeAt(t, provider.Path(), `{"groups":[{"id":"auto-m","members":["a/m","b/m"],"routing":"order","caps":{"a/m":1,"b/m":1}}]}`)
				save(t, provider.Provider{ID: "a", MaxConcurrency: new(2)}, provider.Provider{ID: "b", MaxRPM: 1})
			},
			keys: map[string]seatLimit{"a": one, "b": {atOnce: 1, perMinute: 1}},
			asks: slices.Repeat([]seatAsk{chat("auto/m", "a", "b")}, 4), waits: 1, leaves: 1,
		},
		{
			name: "two accounts, one near its usage cap", save: spareAt(86),
			keys: map[string]seatLimit{"acct-1": one, "acct-2": one},
			asks: either, leaves: 1,
		},
		{
			// a turn may spend 5 points till one there is known: the third
			// waits for the two out to come back
			name: "two accounts, one near its usage cap with two turns out", save: spareAt(76),
			keys: map[string]seatLimit{"acct-1": one, "acct-2": {atOnce: 2, careful: true}},
			asks: either, leaves: 1,
		},
		{
			name: "a gateway key held to one, one account near its usage cap", save: func(t *testing.T) {
				codexSignedIn(t)
				if err := provider.SetAccountCap("codex", "me@example.com", 90); err != nil {
					t.Fatal(err)
				}
				nearAt(t, map[string]float64{"me@example.com": 86})
				keys, secrets := newCaller(t, "held", "free")
				keyCap(t, keys[0].ID, 1)
				held, free = secrets[0], secrets[1]
			},
			keys: map[string]seatLimit{"acct-1": one},
			asks: []seatAsk{codex(&held, "acct-1"), codex(&free, "acct-1"), codex(&held, "acct-1"), codex(&free, "acct-1")}, refusals: 1, leaves: 1,
		},
	} {
		t.Run(x.name, func(t *testing.T) {
			fresh(t)
			x.save(t)
			n, script := 0, []int(nil)
			for script != nil || n == 0 {
				o := &seatOrder{seatSetup: x, script: script}
				synctest.Test(t, o.play)
				n++
				script = o.next()
			}
			t.Logf("%d orders", n)
		})
	}
}

// seatSetup is who asks and what each key may have. A key is what the vendor
// is told: an API key, or a ChatGPT account's id. The counts are how often
// half a minute passes, an agent leaves and the vendor refuses, at most.
type seatSetup struct {
	name                    string
	save                    func(*testing.T)
	keys                    map[string]seatLimit
	asks                    []seatAsk // in the order they come
	waits, leaves, refusals int
}

// seatLimit is what a key may have out at once and be sent in a minute. A
// careful one may keep one more waiting till none is out, as an account does
// that those out could bring to its cap.
type seatLimit struct {
	atOnce, perMinute int
	careful           bool
}

type seatAsk struct {
	path, body string
	keys       []string // those it may go to
	caller     *string  // its gateway key
}

// seatOrder is one order played: script has which of the things that could
// happen did at each step, the first past its end.
type seatOrder struct {
	seatSetup
	script     []int
	picked, of []int // which, of how many
	story      []string

	mu    sync.Mutex // the vendor's side and the agents' write what is below
	calls []*seatCall
	sent  map[string][]time.Time // to each key
	wrong []string
}

type seatCall struct {
	seatAsk
	tag     string
	leave   context.CancelFunc
	left    bool
	at      string // the key it is out on now
	went    time.Time
	answer  chan bool // false: refused
	refused bool
	told    *httptest.ResponseRecorder
	ended   bool
}

// next is the script of the order after this one, nil after the last.
func (o *seatOrder) next() []int {
	for i, n := range slices.Backward(o.picked) {
		if n+1 < o.of[i] {
			return append(slices.Clone(o.picked[:i]), n+1)
		}
	}
	return nil
}

func (o *seatOrder) RoundTrip(r *http.Request) (*http.Response, error) {
	b, _ := io.ReadAll(r.Body)
	r.Body.Close()
	tag := lineAsk.FindStringSubmatch(string(b))[1]
	key := cmp.Or(r.Header.Get("chatgpt-account-id"), strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
	now := time.Now()
	o.mu.Lock()
	i := slices.IndexFunc(o.calls, func(c *seatCall) bool { return c.tag == tag })
	c := o.calls[i]
	for _, later := range o.calls[i+1:] {
		if len(o.keys) == 1 && later.caller == c.caller && c.went.IsZero() && !later.went.IsZero() && later.went.Before(now) {
			o.wrong = append(o.wrong, fmt.Sprintf("%s went before %s", later.tag, tag))
		}
	}
	out, lately := o.tally(key, rpmWindow)
	if limit := o.keys[key]; limit.atOnce > 0 && out >= limit.atOnce || limit.perMinute > 0 && lately >= limit.perMinute {
		o.wrong = append(o.wrong, fmt.Sprintf("%s had %d out and %d in its minute, and got %s", key, out, lately, tag))
	}
	if !c.went.IsZero() {
		o.wrong = append(o.wrong, fmt.Sprintf("%s sent more than once", tag))
	}
	c.at, c.went, c.answer = key, now, make(chan bool)
	o.sent[key] = append(o.sent[key], now)
	o.mu.Unlock()
	defer func() {
		o.mu.Lock()
		c.at = ""
		o.mu.Unlock()
	}()
	select {
	case ok := <-c.answer:
		if ok {
			return lineReply(r), nil
		}
		o.mu.Lock()
		c.refused = true
		o.mu.Unlock()
		return &http.Response{StatusCode: 500, Header: http.Header{"Content-Type": {"application/json"}}, Request: r,
			Body: io.NopCloser(strings.NewReader(`{"error":{"message":"An error occurred while processing your request.","type":"server_error"}}`))}, nil
	case <-r.Context().Done():
		return nil, r.Context().Err()
	}
}

// tally is how many key has out, and was sent within a minute that long.
func (o *seatOrder) tally(key string, minute time.Duration) (out, lately int) {
	for _, c := range o.calls {
		if c.at == key {
			out++
		}
	}
	for _, at := range o.sent[key] {
		if time.Since(at) < minute {
			lately++
		}
	}
	return out, lately
}

func (o *seatOrder) play(t *testing.T) {
	defer func() {
		if t.Failed() {
			t.Fatalf("after %s", strings.Join(o.story, ", "))
		}
	}()
	noRests()
	sticks.Lock()
	sticks.m = map[string]stick{}
	sticks.Unlock()
	o.sent = map[string][]time.Time{}
	s := New()
	s.client = &http.Client{Transport: rpmTransport{o}}
	h := s.Handler()

	for !t.Failed() {
		events := o.events(h)
		if len(events) == 0 {
			break
		}
		i := 0
		if n := len(o.picked); n < len(o.script) {
			i = min(o.script[n], len(events)-1)
		}
		o.picked, o.of, o.story = append(o.picked, i), append(o.of, len(events)), append(o.story, events[i].says)
		events[i].do()
		o.check(t)
	}
	// from here the vendor answers all, a minute after minute
	for n := 0; n < 2*len(o.asks) && o.asking(); n++ {
		for _, c := range o.out() {
			if !t.Failed() {
				c.answer <- true
				o.check(t)
			}
		}
		time.Sleep(rpmSpan())
	}
	o.checkTold(t)
	time.Sleep(rpmSpan())
	synctest.Wait()
	for who := range s.lanes.m {
		t.Errorf("a slot of %s is still held", who)
	}
	for who, h := range s.lanes.turns {
		if h.planned != 0 {
			t.Errorf("%d turns of %s are still counted out", h.planned, who)
		}
	}
	for who, turn := range s.nearCap.slots {
		if len(turn) != 0 {
			t.Errorf("the turn of %s is still held", who)
		}
	}
	for who := range s.rpms.m {
		if n := s.rpms.used(who); n != 0 {
			t.Errorf("%d places in the minute of %s are still held", n, who)
		}
	}
}

type seatEvent struct {
	says string
	do   func()
}

// events are what can happen next.
func (o *seatOrder) events(h http.Handler) (events []seatEvent) {
	asking := o.asking()
	o.mu.Lock()
	defer o.mu.Unlock()
	if n := len(o.calls); n < len(o.asks) {
		tag := fmt.Sprintf("r%d", n+1)
		events = append(events, seatEvent{tag + " asks", func() { o.ask(h, tag, o.asks[n]) }})
	}
	for _, c := range o.calls {
		if c.ended {
			continue
		}
		if c.at != "" {
			events = append(events, seatEvent{c.at + " answers " + c.tag, func() { c.answer <- true }})
			if o.refusals > 0 {
				events = append(events, seatEvent{c.at + " refuses " + c.tag, func() { o.refusals--; c.answer <- false; time.Sleep(10 * time.Second) }})
			}
		}
		if o.leaves > 0 {
			events = append(events, seatEvent{c.tag + "'s agent leaves", func() { o.leaves--; c.left = true; c.leave() }})
		}
	}
	if o.waits > 0 && asking {
		events = append(events, seatEvent{"31s pass", func() { o.waits--; time.Sleep(31 * time.Second) }})
	}
	return events
}

func (o *seatOrder) ask(h http.Handler, tag string, a seatAsk) {
	ctx, cancel := context.WithCancel(context.Background())
	c := &seatCall{seatAsk: a, tag: tag, leave: cancel, told: httptest.NewRecorder()}
	o.mu.Lock()
	o.calls = append(o.calls, c)
	o.mu.Unlock()
	req := httptest.NewRequestWithContext(ctx, "POST", a.path, strings.NewReader(fmt.Sprintf(a.body, tag)))
	req.Header.Set("Content-Type", "application/json")
	if a.caller != nil {
		req.Header.Set("Authorization", "Bearer "+*a.caller)
	}
	go func() {
		h.ServeHTTP(c.told, req)
		cancel()
		o.mu.Lock()
		c.ended = true
		o.mu.Unlock()
	}()
}

func (o *seatOrder) asking() bool {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.ContainsFunc(o.calls, func(c *seatCall) bool { return !c.ended })
}

// out are the requests at the vendor.
func (o *seatOrder) out() []*seatCall {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.DeleteFunc(slices.Clone(o.calls), func(c *seatCall) bool { return c.at == "" })
}

// check waits till the gateway has nothing left to do, for what holds then.
func (o *seatOrder) check(t *testing.T) {
	synctest.Wait()
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, w := range o.wrong {
		t.Error(w)
	}
	for _, c := range o.calls {
		if c.ended || c.at != "" {
			continue
		}
		for _, key := range c.keys {
			out, lately := o.tally(key, rpmSpan())
			if limit := o.keys[key]; out == 0 || !limit.careful && (limit.atOnce == 0 || out < limit.atOnce) {
				if limit.perMinute == 0 || lately < limit.perMinute {
					t.Errorf("%s waits with room on %s", c.tag, key)
				}
			}
		}
	}
}

func (o *seatOrder) checkTold(t *testing.T) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, c := range o.calls {
		if !c.ended {
			t.Errorf("%s never was answered", c.tag)
			c.leave()
		} else if !c.left && c.refused {
			if c.told.Code != 500 || !strings.Contains(c.told.Body.String(), "An error occurred while processing your request.") {
				t.Errorf("%s lost refusal: %d %s", c.tag, c.told.Code, c.told.Body)
			}
		} else if !c.left && (c.told.Code != 200 || !lineAnswer.MatchString(c.told.Body.String())) {
			t.Errorf("%s was told %d %s", c.tag, c.told.Code, c.told.Body)
		}
	}
}
