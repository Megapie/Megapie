package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// forgetRated is a clean slate for what rests, sank and was read again.
func forgetRated(t *testing.T) {
	t.Helper()
	noRests()
	t.Cleanup(noRests)
}

const (
	bareRate  = `{"error":{"message":"Too many requests","type":"rate_limit_error"}}`
	quotaGone = `{"error":{"message":"You've reached your usage limit","code":"usage_limit_reached"}}`
)

// window is one of an allowance's, spanning span and starting again in
// back (none told at 0).
func window(used float64, span, back time.Duration) provider.Limit {
	l := provider.Limit{Used: used, Span: span}
	if back > 0 {
		l.Resets = time.Now().Add(back)
	}
	return l
}

// rateRelay is a relay that refuses the keys in limited with a bare 429
// and answers the others, counting how often each is asked.
type rateRelay struct {
	*httptest.Server
	mu      sync.Mutex
	limited map[string]bool
	asked   map[string]int
	when    []time.Time // each ask, in order
}

func newRateRelay(t *testing.T, limited ...string) *rateRelay {
	r := &rateRelay{limited: map[string]bool{}, asked: map[string]int{}}
	for _, k := range limited {
		r.limited[k] = true
	}
	r.Server = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.Close)
	return r
}

func (r *rateRelay) serve(w http.ResponseWriter, req *http.Request) {
	io.Copy(io.Discard, req.Body)
	k := strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer ")
	r.mu.Lock()
	r.asked[k]++
	r.when = append(r.when, time.Now())
	no := r.limited[k]
	r.mu.Unlock()
	if no {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, bareRate)
		return
	}
	if strings.HasPrefix(k, "stream-") {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","content":"from `+k+`"},"finish_reason":null}]}`+"\n\n")
		io.WriteString(w, `data: {"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{"id":"x","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"from `+k+`"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`)
}

// took is how often each key was asked since the last took.
func (r *rateRelay) took() map[string]int {
	r.mu.Lock()
	defer r.mu.Unlock()
	n := r.asked
	r.asked = map[string]int{}
	return n
}

func TestRateRestOffPasses429(t *testing.T) {
	fresh(t)
	forgetRated(t)
	up := newRateRelay(t, "k1", "solo")
	of := map[string]provider.Allowance{"k1": week(60, time.Now().Add(72*time.Hour))}
	keyWindows(t, of)
	for _, p := range []provider.Provider{
		{ID: "two", Name: "Two", Key: "k1", Keys: []provider.KeyAccount{{Key: "k2"}}, Models: []string{"m1"}, Chat: up.URL + "/v1", Routing: provider.Ordered, RateRestOff: true},
		{ID: "one", Name: "One", Key: "solo", Models: []string{"m1"}, Chat: up.URL + "/v1", RateRestOff: true},
		{ID: "back", Name: "Back", Key: "kb", Models: []string{"m1"}, Chat: up.URL + "/v1"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "m1", "one/m1", "back/m1")
	s := New()
	said := 0
	ask := func(model string, want map[string]int) {
		t.Helper()
		said++
		code, body := sendTo(s, "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"hi `+strconv.Itoa(said)+`"}]}`)
		if code != 429 || body != bareRate {
			t.Fatalf("%s: %d %s, want the original rate limit", model, code, body)
		}
		got := up.took()
		for k, n := range want {
			if got[k] != n {
				t.Fatalf("%s: asked %v, want %v", model, got, want)
			}
		}
	}
	for range 2 {
		ask("two/m1", map[string]int{"k1": 1, "k2": 0})
		ask("group/auto-m1", map[string]int{"solo": 1, "kb": 0})
	}
	of["k1"] = week(100, time.Now().Add(72*time.Hour))
	orderedTestGroup(t, "m1", "two/m1", "back/m1")
	for range 2 {
		code, body := sendTo(s, "/v1/chat/completions", `{"model":"group/auto-m1","messages":[{"role":"user","content":"hi"}]}`)
		if got := up.took(); code != 200 || !strings.Contains(body, "from k2") || got["k1"] != 0 || got["k2"] != 1 || got["kb"] != 0 {
			t.Fatalf("group skips the full window: %d %s, asked %v", code, body, got)
		}
	}
}

func TestRateRestOffOneKeyNoTightLoop(t *testing.T) {
	fresh(t)
	forgetRated(t)
	keyWindows(t, nil)
	up := newRateRelay(t, "solo")
	first := map[string]int{}
	for _, rests := range []string{provider.LimitRestBoth, provider.LimitRestNever, provider.LimitRestQuota} {
		noRests()
		p, _ := provider.Provider{ID: "one", Name: "One", Key: "solo", Models: []string{"m1"}, Chat: up.URL + "/v1"}.WithLimitRests(rests)
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		s := New()
		for i := range 2 {
			up.when = nil
			code, body := sendTo(s, "/v1/chat/completions", `{"model":"one/m1","messages":[{"role":"user","content":"hi `+strconv.Itoa(i)+`"}]}`)
			if code != 429 || body != bareRate {
				t.Fatalf("%s: %d %s", rests, code, body)
			}
			n := up.took()["solo"]
			if i == 0 {
				first[rests] = n
			} else if rests != provider.LimitRestBoth && n != first[rests] {
				t.Fatalf("%s: the second request asked %d times, the first %d", rests, n, first[rests])
			}
			if n != 1 {
				t.Fatalf("request %d: %d attempts", i, n)
			}
		}
	}
	if first[provider.LimitRestQuota] != first[provider.LimitRestNever] || first[provider.LimitRestQuota] != first[provider.LimitRestBoth] {
		t.Fatalf("a request asks the key %v times", first)
	}
	if n := first[provider.LimitRestQuota]; n != 1 {
		t.Fatalf("one request asked the key %d times", n)
	}
}

func TestRateRestOffPluginAccounts(t *testing.T) {
	up := &rateRelay{limited: map[string]bool{"stream-k1": true}, asked: map[string]int{}}
	pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// a plugin's account is asked for a stream
		r.Header.Set("Authorization", "Bearer stream-"+strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "))
		up.serve(w, r)
	}))
	forgetRated(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.APIKey(ctx, "fakeco", 0, nil, "k2", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetLimitRests(pid, provider.LimitRestQuota); err != nil {
		t.Fatal(err)
	}
	p, err := provider.Find(pid)
	if err != nil {
		t.Fatal(err)
	}
	q := *p
	q.Routing = provider.Ordered
	if err := provider.Save(q); err != nil {
		t.Fatal(err)
	}
	if p, _ = provider.Find(pid); p == nil || !p.IsPlugin() || !p.RateRestOff || p.LimitRestOff {
		t.Fatalf("read back %+v", p)
	}
	s := New()
	ask := func() map[string]int {
		t.Helper()
		code, body := sendTo(s, "/v1/chat/completions", `{"model":"`+pid+`/fake-1","messages":[{"role":"user","content":"hi"}]}`)
		if code != 429 || body != bareRate {
			t.Fatalf("%d %s", code, body)
		}
		return up.took()
	}
	for i := range 2 {
		if n := ask(); n["stream-k1"] != 1 || n["stream-k2"] != 0 {
			t.Fatalf("request %d asked %v, want only k1 once", i+1, n)
		}
	}
	users := []string{}
	for _, c := range perKey(*p, "fake-1", provider.Chat) {
		users = append(users, c.p.Account.User)
	}
	if len(users) != 2 {
		t.Fatalf("accounts %v", users)
	}
	old := allowances
	t.Cleanup(func() { allowances = old })
	allowances = func(string) map[string]provider.Allowance {
		full, room := week(100, time.Now().Add(72*time.Hour)), week(10, time.Now().Add(72*time.Hour))
		return map[string]provider.Allowance{users[0]: full, users[1]: room}
	}
	other := httptest.NewServer(http.HandlerFunc(up.serve))
	t.Cleanup(other.Close)
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Chat: other.URL + "/v1", Key: "kb", Models: []string{"fake-1"}}); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "fake-1", pid+"/fake-1", "other/fake-1")
	code, body := sendTo(s, "/v1/chat/completions", `{"model":"group/auto-fake-1","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from stream-k2") {
		t.Fatalf("group: %d %s", code, body)
	}
	if n := up.took(); n["stream-k1"] != 0 || n["stream-k2"] != 1 || n["kb"] != 0 {
		t.Fatalf("its window at 100%%: asked %v, want k2 alone", n)
	}
}
