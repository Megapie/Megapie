package gateway

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// limitedUp is a vendor that has every key or account it serves over its
// rate limit for the next five minutes, and says so as refuse does. It
// counts what it was asked.
type limitedUp struct {
	refuse       func(w http.ResponseWriter)
	n            atomic.Int32
	header, want string
}

func (u *limitedUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	io.Copy(io.Discard, r.Body)
	u.n.Add(1)
	if got := r.Header.Get(u.header); got != u.want {
		w.WriteHeader(400)
		return
	}
	w.Header()["Content-Type"] = nil
	u.refuse(w)
}

// limitedFor is the 300 seconds hsjzg58958's vendor named.
const limitedFor = 300 * time.Second

// rateRefusals are the ways a vendor says an account or key is rate
// limited for limitedFor: the Retry-After header, Anthropic's
// anthropic-ratelimit-*-reset and OpenAI's x-ratelimit-reset-* headers
// with no Retry-After, and ChatGPT's resets_in_seconds in the error.
var rateRefusals = []struct {
	name   string
	refuse func(w http.ResponseWriter)
}{
	{"Retry-After", func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "300")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"Rate limit reached for requests","type":"rate_limit_error"}}`)
	}},
	{"anthropic-ratelimit reset", func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("anthropic-ratelimit-requests-remaining", "0")
		w.Header().Set("anthropic-ratelimit-requests-reset", time.Now().Add(limitedFor).UTC().Format(time.RFC3339))
		w.WriteHeader(429)
		io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"This request would exceed your account's rate limit. Please try again later."}}`)
	}},
	{"x-ratelimit reset", func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("x-ratelimit-remaining-requests", "0")
		w.Header().Set("x-ratelimit-reset-requests", "5m0s")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"Rate limit reached for gpt-5.5 on requests per min (RPM): Limit 3, Used 3, Requested 1.","type":"requests","code":"rate_limit_exceeded"}}`)
	}},
	{"resets_in_seconds", func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"type":"rate_limit_exceeded","message":"Rate limit reached. Please try again later.","resets_in_seconds":300}}`)
	}},
}

func checkClientRequests(t *testing.T, up *limitedUp, ask func() *httptest.ResponseRecorder) {
	t.Helper()
	want := httptest.NewRecorder()
	up.refuse(want)
	for i := 1; i <= 5; i++ {
		rec := ask()
		if rec.Code != 429 || rec.Body.String() != want.Body.String() || rec.Header().Get("Retry-After") != want.Header().Get("Retry-After") || int(up.n.Load()) != i {
			t.Fatalf("request %d: %d %s, Retry-After %q, vendor received %d", i, rec.Code, rec.Body, rec.Header().Get("Retry-After"), up.n.Load())
		}
	}
}
func TestDirectKeysPassRateLimits(t *testing.T) {
	for _, x := range rateRefusals {
		for _, keys := range [][]string{{"k-a"}, {"k-a", "k-b"}} {
			t.Run(x.name+"/"+strconv.Itoa(len(keys))+" keys", func(t *testing.T) {
				fresh(t)
				up := &limitedUp{refuse: x.refuse, header: "Authorization", want: "Bearer " + keys[0]}
				srv := httptest.NewServer(up)
				t.Cleanup(srv.Close)
				p := provider.Provider{ID: "lim", Name: "lim", Chat: srv.URL + "/v1", Models: []string{"m"}, Key: keys[0]}
				for _, k := range keys[1:] {
					p.Keys = append(p.Keys, provider.KeyAccount{Key: k})
				}
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
				s := New()
				ask := func() *httptest.ResponseRecorder {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"lim/m","messages":[{"role":"user","content":"hi"}]}`))
					req.Header.Set("Content-Type", "application/json")
					s.Handler().ServeHTTP(rec, req)
					return rec
				}
				checkClientRequests(t, up, ask)
			})
		}
	}
}

func TestGroupPassesTimedLimit(t *testing.T) {
	const fable, opus = "claude-fable-5-2", "claude-opus-5-5"
	const keyA, keyB = "key-a", "key-b"
	for _, x := range []struct {
		name      string
		modelOnly bool
		withSpare bool
	}{
		{"account limit with spare", false, true},
		{"account limit without spare", false, false},
		{"model limit", true, true},
	} {
		t.Run(x.name, func(t *testing.T) {
			fresh(t)
			var mu sync.Mutex
			var asked []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" {
					http.NotFound(w, r)
					return
				}
				var req struct {
					Model string `json:"model"`
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}
				key := r.Header.Get("X-Api-Key")
				mu.Lock()
				asked = append(asked, key+"/"+req.Model)
				mu.Unlock()

				w.Header().Set("Content-Type", "application/json")
				if key == keyA && (!x.modelOnly || req.Model == fable) {
					message := "This request would exceed your account's rate limit."
					if x.modelOnly {
						message = "Rate limit reached for model " + fable
					}
					w.Header().Set("Retry-After", strconv.Itoa(int(limitedFor/time.Second)))
					w.WriteHeader(http.StatusTooManyRequests)
					fmt.Fprintf(w, `{"type":"error","error":{"type":"rate_limit_error","message":%q}}`, message)
					return
				}
				fmt.Fprintf(w, `{"id":"msg_1","type":"message","role":"assistant","model":%q,"content":[{"type":"text","text":"pong"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`, req.Model)
			}))
			t.Cleanup(srv.Close)

			err := provider.Save(provider.Provider{
				ID: "relay", Name: "Relay", Anthropic: srv.URL, Models: []string{fable, opus},
				Key: keyA, Keys: []provider.KeyAccount{{Key: keyB}},
			})
			if err != nil {
				t.Fatal(err)
			}
			if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Anthropic: srv.URL, Models: []string{fable}, Key: keyB}); err != nil {
				t.Fatal(err)
			}
			members := []string{"relay/" + fable}
			if x.withSpare {
				members = append(members, "other/"+fable)
			}
			orderedTestGroup(t, fable, members...)
			h := New().Handler()
			ask := func() *httptest.ResponseRecorder {
				return askGroup(h, "", "/v1/messages", `{"model":"group/`+provider.AutoGroupID(fable)+`","max_tokens":30,"messages":[{"role":"user","content":"hello"}]}`)
			}
			for range 2 {
				rec := ask()
				if rec.Code != 429 || rec.Header().Get("Retry-After") != "300" || !strings.Contains(rec.Body.String(), "rate_limit_error") {
					t.Fatalf("got %d %v %s", rec.Code, rec.Header(), rec.Body)
				}
			}
			mu.Lock()
			got := slices.Clone(asked)
			mu.Unlock()
			want := []string{keyA + "/" + fable, keyA + "/" + fable}
			if !slices.Equal(got, want) {
				t.Fatalf("upstream requests %v, want %v", got, want)
			}
		})
	}
}

func TestDirectCodexPassesRateLimits(t *testing.T) {
	cases := append([]struct {
		name   string
		refuse func(w http.ResponseWriter)
	}{{"usage_limit_reached", func(w http.ResponseWriter) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"type":"usage_limit_reached","message":"The usage limit has been reached","plan_type":"plus","resets_in_seconds":300}}`)
	}}}, rateRefusals[0], rateRefusals[3])
	for _, x := range cases {
		for _, spares := range [][]string{nil, {"spare@example.com"}} {
			t.Run(x.name+"/"+strconv.Itoa(len(spares)+1)+" accounts", func(t *testing.T) {
				codexSignedIn(t, spares...)
				up := &limitedUp{refuse: x.refuse, header: "chatgpt-account-id", want: "acct-1"}
				srv := httptest.NewServer(up)
				t.Cleanup(srv.Close)
				was := provider.CodexBase
				provider.CodexBase = srv.URL + "/backend-api/codex"
				t.Cleanup(func() { provider.CodexBase = was })
				s := New()
				ask := func() *httptest.ResponseRecorder {
					rec := httptest.NewRecorder()
					req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(oneAccountTurn))
					req.Header.Set("Authorization", "Bearer chatgpt-token")
					req.Header.Set("chatgpt-account-id", "acct-1")
					s.Handler().ServeHTTP(rec, req)
					return rec
				}
				checkClientRequests(t, up, ask)
			})
		}
	}
}
