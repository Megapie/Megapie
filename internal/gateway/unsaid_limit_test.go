package gateway

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// limitedModels is a custom provider's upstream, and another provider's
// beside it: the models limited are refused as refuse does, any other is
// answered. It keeps the models asked, in order.
type limitedModels struct {
	mu      sync.Mutex
	limited map[string]bool
	refuse  func(w http.ResponseWriter)
	log     []string
}

func (u *limitedModels) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model string `json:"model"`
	}
	json.NewDecoder(r.Body).Decode(&req)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.log = append(u.log, req.Model)
	w.Header().Set("Content-Type", "application/json")
	if u.limited[req.Model] {
		u.refuse(w)
		return
	}
	fmt.Fprintf(w, `{"id":"c1","object":"chat.completion","model":%q,"choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, req.Model)
}

func (u *limitedModels) limit(models ...string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	u.limited = map[string]bool{}
	for _, m := range models {
		u.limited[m] = true
	}
}

func (u *limitedModels) asked() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	out := u.log
	u.log = nil
	return out
}

// endRests ends every rest, as its time coming does.
func endRests() {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	for k := range restingUntil.m {
		restingUntil.m[k] = time.Now().Add(-time.Second)
	}
}

func limitReply(status int, header, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		if k, v, ok := strings.Cut(header, ": "); ok {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}
}

const limitUnsaid = `{"error":{"message":"Too many requests, please slow down","type":"rate_limit_error"}}`

func TestUnscopedKeyLimitPassesThrough(t *testing.T) {
	for _, body := range []string{
		limitUnsaid,
		`{"error":{"message":"今日额度已用完"}}`,
		`{"error":{"message":"You exceeded your current quota","type":"insufficient_quota"}}`,
	} {
		assertGroupError(t, 429, body, false)
	}
}

func TestOneModelsLimitByName(t *testing.T) {
	fresh(t)
	up := &limitedModels{refuse: limitReply(429, "Retry-After: 300", limitUnsaid)}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "mine", Name: "Mine", Chat: srv.URL + "/v1", Models: []string{"a", "b", "c"}, Key: "k-one"}); err != nil {
		t.Fatal(err)
	}
	saved, err := provider.Find("mine")
	if err != nil {
		t.Fatal(err)
	}
	s := New()
	h := s.Handler()
	ask := func(model string, code int, want ...string) {
		t.Helper()
		rec := askGroup(h, "", "/v1/chat/completions", `{"model":"mine/`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		if got := up.asked(); rec.Code != code || !slices.Equal(got, want) {
			t.Fatalf("%s: %d, asked %v; want %d, %v (rests %v)", model, rec.Code, got, code, want, rests())
		}
	}
	up.limit("a", "b")
	ask("a", 429, "a")
	ask("a", 429, "a")
	ask("c", 200, "c")
	ask("b", 429, "b")
	ask("c", 200, "c")
	if s.resting(saved.RestKey(saved.KeyList()[0])) {
		t.Fatal("two refusals blocked the key")
	}
	ask("c", 200, "c")
}
