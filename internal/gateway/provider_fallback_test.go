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

func TestFallbackIsScopedToTheProvider(t *testing.T) {
	plan, a, b := fallbackProviders(t)
	plan.fail = map[string]int{"kp": 429}
	setOwnFallback(t, "plan", "a/x")
	code, body := postAs(t, New(), "", `{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from ka") || len(plan.tried) != 1 || len(a.tried) != 1 || len(b.tried) != 0 {
		t.Fatalf("plan/m out of quota, a/x: %d %s (plan %v, a %v, b %v)", code, body, plan.tried, a.tried, b.tried)
	}
	// With no fallback, an in-place retry still goes to plan/m.
	fastPauses(t)
	retryRulesSet(t, 1, "", "")
	plan.tried, a.tried = nil, nil
	noRests()
	setOwnFallback(t, "plan")
	if code, _ := postAs(t, New(), "", `{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`); code != 429 || strings.Join(plan.tried, ",") != "kp,kp" || len(a.tried)+len(b.tried) != 0 {
		t.Fatalf("no fallback set: %d, plan %v, a %v, b %v", code, plan.tried, a.tried, b.tried)
	}
}

func TestProviderFallbackOrder(t *testing.T) {
	plan, a, b := fallbackProviders(t)
	plan.fail = map[string]int{"kp": 429}
	setOwnFallback(t, "plan", "b/x", "a/x")
	code, body := postAs(t, New(), "", `{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from kb") || len(a.tried) != 0 {
		t.Fatalf("own b/x, then a/x: %d %s (a %v, b %v)", code, body, a.tried, b.tried)
	}
	b.fail = map[string]int{"kb": 429}
	code, body = postAs(t, New(), "", `{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from ka") || len(a.tried) != 1 {
		t.Fatalf("own b/x out too: %d %s (a %v, b %v)", code, body, a.tried, b.tried)
	}
	noRests()
	plan.tried, a.tried, b.tried = nil, nil, nil
	b.fail = nil
	setOwnFallback(t, "plan", "a/x", "b/x")
	a.fail = map[string]int{"ka": 500}
	code, body = postAs(t, New(), "", `{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from kb") || len(a.tried) != 1 || len(b.tried) != 1 {
		t.Fatalf("own a/x, b/x: %d %s (a %v, b %v)", code, body, a.tried, b.tried)
	}
}

func TestProviderFallbacksAreNotRecursive(t *testing.T) {
	plan, a, b := fallbackProviders(t)
	a.fail = map[string]int{"ka": 500}
	b.fail = map[string]int{"kb": 500}
	plan.fail = map[string]int{"kp": 500}
	setOwnFallback(t, "a", "plan/m")
	setOwnFallback(t, "plan", "b/x")
	if code, _ := postAs(t, New(), "", `{"model":"a/x","messages":[{"role":"user","content":"hi"}]}`); code == 200 {
		t.Fatal("every one failing answered 200")
	}
	if len(a.tried) == 0 || len(plan.tried) != len(a.tried) || len(b.tried) != 0 {
		t.Fatalf("a/x should try only its own plan/m: a %v, plan %v, b %v", a.tried, plan.tried, b.tried)
	}
}

func TestGroupAsProviderFallback(t *testing.T) {
	plan, a, b := fallbackProviders(t)
	plan.fail = map[string]int{"kp": 429}
	if err := provider.SaveGroup(provider.Group{ID: "backup", Name: "Backup", Members: []string{"b/x", "a/x"}, Routing: provider.Ordered}); err != nil {
		t.Fatal(err)
	}
	setOwnFallback(t, "plan", "group/backup")
	code, body := postAs(t, New(), "", `{"model":"plan/m","messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || !strings.Contains(body, "from kb") || len(a.tried) != 0 {
		t.Fatalf("group/backup: %d %s (a %v, b %v)", code, body, a.tried, b.tried)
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
	if len(with) != 2 || with[0].p.ID != "plan" || with[1].p.ID != "a" {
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
	if !strings.Contains(strings.Join(asked, ","), "kp") || strings.Contains(strings.Join(asked, ","), "ko") {
		t.Fatalf("count asked %v (%d %s): the fallback counted", asked, rec.Code, rec.Body.String())
	}
}

func TestCappedCodexUsesConfiguredGroup(t *testing.T) {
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
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "c", provider.Chat, c)
			if err := provider.SaveGroup(provider.Group{Name: "G", Members: []string{"codex/gpt-5.5", "a/m"}}); err != nil {
				t.Fatal(err)
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(fmt.Sprintf(`{"model":"gpt-5.5","stream":%v,"input":"hi"}`, stream)))
			req.Header.Set("Authorization", "Bearer chatgpt-token")
			req.Header.Set("chatgpt-account-id", "acct-1")
			New().Handler().ServeHTTP(rec, req)
			tried, _ := b.seen()
			if rec.Code != 200 || tried != "" || a.n != 1 || c.n != 0 {
				t.Fatalf("%d %s (codex %q, group's a %d, unrelated c %d)", rec.Code, rec.Body.String(), tried, a.n, c.n)
			}
		})
	}
}
