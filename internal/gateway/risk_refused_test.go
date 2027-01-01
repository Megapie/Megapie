package gateway

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// riskBlocked answers as an account whose vendor's risk control blocked it,
// in magpie's words (provider.ZCodeRestrictedHint, as the ZCode plugin
// puts its 3012).
func riskBlocked(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	io.WriteString(w, `{"error":{"message":"blocked — `+provider.ZCodeRestrictedHint+`","type":"permission_error"}}`)
}

func TestRiskRefusalNotSentToTheProvidersOtherAccounts(t *testing.T) {
	codexSignedIn(t, "b@example.com", "c@example.com")
	if err := provider.SetRouting("codex", provider.Ordered); err != nil {
		t.Fatal(err)
	}
	var tried []string
	chatgptRefusing(t, &tried, riskBlocked)
	other := &scripted{replies: []reply{{200, "", chatOK}}}
	typeCodexModels(t, "gpt-5.5")
	serveOn(t, "b", "kb", []string{"gpt-5.5"}, other)
	orderedTestGroup(t, "gpt-5.5", "codex/gpt-5.5", "b/gpt-5.5")
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/gpt-5.5","messages":[{"role":"user","content":"hi"}]}`)
	if code != 403 || !strings.Contains(body, provider.ZCodeRestrictedHint) || other.n != 0 {
		t.Fatalf("%d %s; the other provider asked %d times; accounts asked %v", code, body, other.n, tried)
	}
	if strings.Join(tried, ",") != "acct-1" {
		t.Fatalf("the restricted request was sent on to %v", tried)
	}
	r := lastRoute(s)
	if len(r.Tries) != 1 || r.Tries[0].Status != 403 || r.Tries[0].Rest != nil || r.Error == "" {
		t.Fatalf("tries %+v", r.Tries)
	}
	for _, who := range []string{"codex@me@example.com", "codex@b@example.com", "codex@c@example.com"} {
		if _, ok := restOf(who); ok {
			t.Fatalf("%s rests after a risk denial", who)
		}
	}
	tried = nil
	if code, body := postAs(t, s, "", `{"model":"codex/gpt-5.5","messages":[{"role":"user","content":"hi"}]}`); code != 403 || !strings.Contains(body, provider.ZCodeRestrictedHint) || other.n != 0 || strings.Join(tried, ",") != "acct-1" {
		t.Fatalf("next request: %d %s; asked %v", code, body, tried)
	}
}

func TestRiskRefusalReturnsWithoutRest(t *testing.T) {
	for _, x := range []struct {
		name   string
		spares []string
	}{{"lone account", nil}, {"two accounts", []string{"b@example.com"}}} {
		t.Run(x.name, func(t *testing.T) {
			codexSignedIn(t, x.spares...)
			if err := provider.SetRouting("codex", provider.Ordered); err != nil {
				t.Fatal(err)
			}
			var tried []string
			chatgptRefusing(t, &tried, riskBlocked)
			s := New()
			code, body := postAs(t, s, "", `{"model":"codex/gpt-5.5","messages":[{"role":"user","content":"hi"}]}`)
			if code != http.StatusForbidden || !strings.Contains(body, provider.ZCodeRestrictedHint) || strings.Join(tried, ",") != "acct-1" {
				t.Fatalf("%d %s; asked %v", code, body, tried)
			}
			r, ok := restOf("codex@me@example.com")
			if ok || len(lastRoute(s).Tries) != 1 || lastRoute(s).Tries[0].Rest != nil {
				t.Fatalf("unexpected route or rest %+v (%v)", r, ok)
			}
		})
	}
	t.Run("a plain 403 passes to client", func(t *testing.T) {
		codexSignedIn(t, "b@example.com")
		if err := provider.SetRouting("codex", provider.Ordered); err != nil {
			t.Fatal(err)
		}
		var tried []string
		chatgptRefusing(t, &tried, func(w http.ResponseWriter) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			io.WriteString(w, `{"error":{"message":"Forbidden"}}`)
		})
		if code, body := postAs(t, New(), "", `{"model":"codex/gpt-5.5","messages":[{"role":"user","content":"hi"}]}`); code != 403 || !strings.Contains(body, "Forbidden") || strings.Join(tried, ",") != "acct-1" {
			t.Fatalf("%d %s; asked %v", code, body, tried)
		}
	})
}
