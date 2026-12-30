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

// kimiOut is a Kimi Code usage refusal, in the shape 0xBCD18E's
// screenshot shows (its words were blurred there).
const kimiOut = `{"error":{"code":null,"message":"You've reached your usage limit for this billing cycle.","param":null,"type":"rate_limit_error"}}`

// dshKimiOut saves kimi, serving kimi-for-coding and refusing every
// request as out of its usage (with a Retry-After when timed), and other,
// serving glm-5.2 with a window of window tokens. It returns the models
// each was asked for, by provider.
func dshKimiOut(t *testing.T, timed bool, window int) (asked func(string) []string) {
	t.Helper()
	fresh(t)
	noRests()
	t.Cleanup(noRests)
	var mu sync.Mutex
	seen := map[string][]string{}
	up := func(id string, out bool) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			model := modelOf(body)
			mu.Lock()
			seen[id] = append(seen[id], model)
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if out {
				if timed {
					w.Header().Set("Retry-After", "3600")
				}
				w.WriteHeader(429)
				io.WriteString(w, kimiOut)
				return
			}
			io.WriteString(w, `{"id":"reply","type":"message","role":"assistant","model":"`+model+`","content":[{"type":"text","text":"checkpoint"}],"stop_reason":"end_turn","usage":{"input_tokens":7,"output_tokens":1}}`)
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	if err := provider.Save(provider.Provider{ID: "kimi", Name: "Kimi Code", Key: "k", Anthropic: up("kimi", true), Models: []string{"kimi-for-coding"}, Contexts: map[string]int{"kimi-for-coding": 262144}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "other", Name: "Other", Key: "k", Anthropic: up("other", false), Models: []string{"glm-5.2"}, Contexts: map[string]int{"glm-5.2": window}}); err != nil {
		t.Fatal(err)
	}
	return func(id string) []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), seen[id]...)
	}
}

func TestDshCompactDoesNotSelectAnotherModel(t *testing.T) {
	for _, tc := range []struct {
		name   string
		timed  bool
		window int
	}{
		{"timed", true, 200000}, {"no retry time", false, 200000}, {"small window", true, 4000},
	} {
		t.Run(tc.name, func(t *testing.T) {
			asked := dshKimiOut(t, tc.timed, tc.window)
			s := New()
			for _, turn := range []string{"go on", dshCompactAsk, "go on"} {
				if code, body := dshSend(s, "kimi/kimi-for-coding", turn); code != 429 || !strings.Contains(body, "usage limit") {
					t.Fatalf("%s: %d %s", turn, code, body)
				}
				if r := lastRoute(s); r.Moved != nil || turn == dshCompactAsk && r.Kind != KindCompact {
					t.Fatalf("kind %q moved %+v", r.Kind, r.Moved)
				}
			}
			if got := asked("other"); len(got) != 0 {
				t.Fatalf("unexpected requests %v", got)
			}
		})
	}
}

// Kimi not out of its limit: its compaction stays on it.
func TestDshCompactUsesTheRequestedModel(t *testing.T) {
	asked := dshKimiOut(t, true, 200000)
	s := New()
	code, _ := dshSend(s, "other/glm-5.2", dshCompactAsk)
	if code != 200 || len(asked("other")) != 1 || len(asked("kimi")) != 0 {
		t.Fatalf("%d, other %v, kimi %v", code, asked("other"), asked("kimi"))
	}
	if r := lastRoute(s); r.Moved != nil {
		t.Fatalf("moved %+v", r.Moved)
	}
}
