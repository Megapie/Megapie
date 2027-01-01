package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// fallbackProviders saves "plan" (key kp, model m), a (ka, x) and b (kb, x),
// none with a fallback of its own.
func fallbackProviders(t *testing.T) (plan, a, b *keyed) {
	t.Helper()
	fresh(t)
	plan, a, b = &keyed{}, &keyed{}, &keyed{}
	serveOn(t, "plan", "kp", []string{"m"}, plan)
	serveOn(t, "a", "ka", []string{"x"}, a)
	serveOn(t, "b", "kb", []string{"x"}, b)
	return plan, a, b
}

func setOwnFallback(t *testing.T, id string, fallback ...string) {
	t.Helper()
	p, err := provider.Find(id)
	if err != nil {
		t.Fatal(err)
	}
	p.Fallback = fallback
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyFallbackNeverAddsAnAttempt(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   int
		fallback []string
	}{
		{"none", 429, nil},
		{"provider", 429, []string{"a/x"}},
		{"ordered", 429, []string{"b/x", "a/x"}},
		{"reversed", 429, []string{"a/x", "b/x"}},
		{"group", 429, []string{"auto/x"}},
		{"cycle", 500, []string{"a/x", "plan/m"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan, a, b := fallbackProviders(t)
			orderedTestGroup(t, "x", "b/x", "a/x")
			setOwnFallback(t, "plan", tc.fallback...)
			setOwnFallback(t, "a", "plan/m", "b/x")
			plan.fail = map[string]int{"kp": tc.status}
			s := New()
			for n := 1; n <= 2; n++ {
				code, body := postAs(t, s, "", `{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`)
				if code != tc.status || body != `{"error":{"message":"slow down"}}` || len(plan.tried) != n || plan.tried[n-1] != "kp" || len(a.tried) != 0 || len(b.tried) != 0 {
					t.Fatalf("turn %d: %d %s (plan %v, a %v, b %v)", n, code, body, plan.tried, a.tried, b.tried)
				}
				r := lastRoute(s)
				if r.Status != tc.status || len(r.Tries) != 1 || r.Tries[0].ID != "plan" || r.Tries[0].Rest != nil {
					t.Fatalf("route: %+v", r)
				}
			}
		})
	}
}

// A count or decision is sent only to the selected provider.
func TestAloneStaysOnProvider(t *testing.T) {
	fallbackProviders(t)
	setOwnFallback(t, "plan", "a/x")
	p, err := provider.Find("plan")
	if err != nil {
		t.Fatal(err)
	}
	s := New()
	with := s.candidates(*p, "m", provider.Chat)
	if len(with) != 1 || with[0].p.ID != "plan" {
		t.Fatalf("plan/m's candidates with a/x: %v", candidateIDs(with))
	}
	if alone := s.candidates(p.Alone(), "m", provider.Chat); len(alone) != 1 || alone[0].p.ID != "plan" {
		t.Fatalf("alone: %v", candidateIDs(alone))
	}
	if p.Alone().Fallback != nil || len(p.Fallback) != 1 || p.Fallback[0] != "a/x" {
		t.Fatalf("provider fallback changed by Alone: %v", p.Fallback)
	}
}

func candidateIDs(cs []candidate) []string {
	var out []string
	for _, c := range cs {
		out = append(out, c.p.ID+"/"+c.model)
	}
	return out
}

func TestCountTokensSkipsProviderFallback(t *testing.T) {
	fresh(t)
	var asked []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		key := r.Header.Get("x-api-key")
		asked = append(asked, key)
		w.Header().Set("Content-Type", "application/json")
		if key == "kp" {
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"message":"limited"}}`)
			return
		}
		io.WriteString(w, `{"input_tokens":7}`)
	}))
	t.Cleanup(up.Close)
	for _, p := range []provider.Provider{
		{ID: "plan", Name: "Plan", Key: "kp", Anthropic: up.URL, Models: []string{"m"}},
		{ID: "other", Name: "Other", Key: "ko", Anthropic: up.URL, Models: []string{"x"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	setOwnFallback(t, "plan", "other/x")
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages/count_tokens", strings.NewReader(
		`{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`)))
	if rec.Code != 429 || rec.Body.String() != `{"error":{"message":"limited"}}` || strings.Join(asked, ",") != "kp" {
		t.Fatalf("count asked %v (%d %s): the fallback counted", asked, rec.Code, rec.Body.String())
	}
}

func TestCappedDirectCodexNeverUsesAnotherGroup(t *testing.T) {
	for _, stream := range []bool{true, false} {
		t.Run(fmt.Sprint(stream), func(t *testing.T) {
			codexSignedIn(t)
			b := newResetBackend(t)
			capUsage(t, map[string]float64{"me@example.com": 75})
			if err := provider.SetAccountCap("codex", "me@example.com", 70); err != nil {
				t.Fatal(err)
			}
			a := &scripted{replies: []reply{{200, "", chatSSEReply("OK")}}}
			c := &scripted{replies: []reply{{200, "", chatSSEReply("OK")}}}
			serveOn(t, "a", "ka", []string{"gpt-5.5"}, a)
			serveOn(t, "c", "kc", []string{"gpt-5.5"}, c)
			typeCodexModels(t, "gpt-5.5")
			orderedTestGroup(t, "gpt-5.5", "codex/gpt-5.5", "a/gpt-5.5")
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(fmt.Sprintf(`{"model":"codex/gpt-5.5","stream":%v,"input":"hi"}`, stream)))

			req.Header.Set("Authorization", "Bearer chatgpt-token")
			req.Header.Set("chatgpt-account-id", "acct-1")
			New().Handler().ServeHTTP(rec, req)
			tried, _ := b.seen()
			if rec.Code != 429 || !strings.Contains(rec.Body.String(), "70% cap") || tried != "" || a.n != 0 || c.n != 0 {
				t.Fatalf("%d %s (codex %q, group's a %d, unrelated c %d)", rec.Code, rec.Body.String(), tried, a.n, c.n)
			}
		})
	}
}
