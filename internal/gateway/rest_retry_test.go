package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"

	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// onceRefused is an upstream that refuses each key once, with status,
// header and body, and serves it after: a local aggregator switching
// upstreams (zoecats on Discord), or a relay's moment of "quota
// exhausted".
type onceRefused struct {
	status int
	header http.Header
	body   string

	mu    sync.Mutex
	asked []string
	seen  map[string]bool
}

func (o *onceRefused) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	o.mu.Lock()
	o.asked = append(o.asked, key)
	first := !o.seen[key]
	o.seen[key] = true
	o.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if first {
		for k, v := range o.header {
			w.Header()[k] = v
		}
		w.WriteHeader(o.status)
		io.WriteString(w, o.body)
		return
	}
	io.WriteString(w, `{"id":"c1","object":"chat.completion","model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
}

func (o *onceRefused) took() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	out := o.asked
	o.asked = nil
	return out
}

func onceChain(t *testing.T, o *onceRefused, keys ...string) *Server {
	t.Helper()
	noRests()
	t.Cleanup(noRests)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	o.seen = map[string]bool{}
	up := httptest.NewServer(o)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "agg", Name: "Agg", Key: keys[0], Models: []string{"m1"}, Chat: up.URL + "/v1", Routing: provider.Ordered}
	for _, k := range keys[1:] {
		p.Keys = append(p.Keys, provider.KeyAccount{Key: k})
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return New()
}

func postAgg(t *testing.T, srv *Server) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"agg/m1","messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	srv.Handler().ServeHTTP(rec, req)
	return rec
}

// zoecats on Discord (#feedback, 10-25), by default, with no switch
// turned: a provider's key refused once out of its quota or credit, and
// served the moment after. The agent's retry, and every request after
// it, reach the upstream and are answered; magpie doesn't answer them
// from the rest, "out of its allowance: not asked again before …", for
// the half hour it guessed. Each refusal a vendor gives for a limit: its
// "insufficient_quota" (read as out of credit), a usage limit that names
// no reset, the same with a Retry-After of 0, and every key of the
// provider refused at once.
func TestRetryAfterALimitIsAsked(t *testing.T) {
	cases := []struct {
		name   string
		status int
		header http.Header
		body   string
		keys   []string
	}{
		{"insufficient_quota", 429, nil, `{"error":{"message":"quota exhausted","type":"insufficient_quota"}}`, []string{"k1"}},
		{"usage limit", 429, nil, `{"error":{"message":"you have reached your usage limit","type":"rate_limit_error"}}`, []string{"k1"}},
		{"retry-after 0", 429, http.Header{"Retry-After": {"0"}}, `{"error":{"message":"you have reached your usage limit","type":"rate_limit_error"}}`, []string{"k1"}},
		{"402", 402, nil, `{"error":{"message":"insufficient balance"}}`, []string{"k1"}},
		{"every key", 429, nil, `{"error":{"message":"quota exhausted","type":"insufficient_quota"}}`, []string{"k1", "k2"}},
		// a rate limit was asked again before too (restLast, the retries
		// within the request): held to that
		{"rate limited, retry-after 0", 429, http.Header{"Retry-After": {"0"}}, `{"error":{"message":"Too many requests","type":"rate_limit_error"}}`, []string{"k1"}},
		{"rate limited, every key", 429, http.Header{"Retry-After": {"1"}}, `{"error":{"message":"Too many requests","type":"rate_limit_error"}}`, []string{"k1", "k2"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			o := &onceRefused{status: tc.status, header: tc.header, body: tc.body}
			srv := onceChain(t, o, tc.keys...)
			// a rate limit is asked again within the request, and answered
			if rec := postAgg(t, srv); rec.Code != tc.status || rec.Body.String() != tc.body || rec.Header().Get("Retry-After") != tc.header.Get("Retry-After") {
				t.Fatalf("first: %d %s", rec.Code, rec.Body)
			}
			if got := o.took(); len(got) != 1 || got[0] != tc.keys[0] {
				t.Fatalf("first request asked %v", got)
			}
			for i := 0; i < 2; i++ {
				rec := postAgg(t, srv)
				got := o.took()
				if rec.Code != http.StatusOK || len(got) != 1 || got[0] != tc.keys[0] {
					t.Fatalf("request %d after the refusal: %d %s, upstream asked %v", i+2, rec.Code, rec.Body, got)
				}
			}
		})
	}
}

func TestDirectLimitLeavesEveryNewRequestToTheClient(t *testing.T) {
	d, srv := deadChain(t, "dead-a")
	for i := 0; i < 2; i++ {
		if rec := postDead(t, srv); rec.Code != 429 {
			t.Fatalf("refusal %d: %d %s", i+1, rec.Code, rec.Body)
		}
	}
	if got := d.took(); len(got) != 2 {
		t.Fatalf("two refusals asked %v", got)
	}
	for i := 3; i <= 6; i++ {
		rec := postDead(t, srv)
		got := d.took()
		if rec.Code != 429 || strings.Join(got, ",") != "dead-a" || rec.Header().Get("Retry-After") != "" || !strings.Contains(rec.Body.String(), "weekly usage limit") {
			t.Fatalf("client request %d: %d %s, headers %v asked %v", i, rec.Code, rec.Body, rec.Header(), got)
		}
	}
}
