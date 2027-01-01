package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

func refusedPinned(t *testing.T, relay, other *keyedUpstream, path, body string) {
	t.Helper()
	w := askGroup(New().Handler(), "", path, body)
	if w.Code != http.StatusNotFound || !strings.Contains(w.Body.String(), "no longer routes") {
		t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
	}
	if len(relay.asked()) != 0 || len(other.asked()) != 0 {
		t.Fatalf("%s reached an upstream: relay %v, other %v", path, relay.asked(), other.asked())
	}
}

func TestGroupMemberAccountsTraceIdentity(t *testing.T) {
	relay, other := groupAccountsSetup(t)
	work := provider.KeyID("sk-work")
	if err := provider.RestoreGroups([]provider.Group{{ID: "trace", Name: "Trace", Routing: provider.Ordered,
		Members: []string{"relay/m", "other/m"}, Accounts: []string{"relay/" + work}}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	w := askGroup(s.Handler(), "", "/v1/chat/completions", `{"model":"group/trace","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != http.StatusOK || !slices.Equal(relay.asked(), []string{"sk-work"}) || len(other.asked()) != 0 {
		t.Fatalf("request: %d %s, relay %v, other %v", w.Code, w.Body, relay.asked(), other.asked())
	}
	raw, err := json.Marshal(lastRoute(s).Order)
	if err != nil {
		t.Fatal(err)
	}
	var seats []struct {
		AccountID string `json:"accountId"`
	}
	if err := json.Unmarshal(raw, &seats); err != nil {
		t.Fatal(err)
	}
	if len(seats) != 2 || seats[0].AccountID != work || seats[1].AccountID != provider.KeyID("sk-other") {
		t.Fatalf("allowed account IDs in routing order: %+v", seats)
	}

	t.Run("account seat", func(t *testing.T) {
		p := provider.Provider{ID: "codex", Account: &provider.Account{Agent: "codex", User: "a@example.com"}}
		w := weighed(candidate{p: p, rest: p.ID, model: "m"}, p, weighing{}, false, provider.Chat)
		if want := provider.LoginID("codex", "a@example.com"); w.AccountID != want || want == "" {
			t.Fatalf("account seat id = %q, want %q", w.AccountID, want)
		}
	})
}

func TestGroupMemberAccountNeverSpills(t *testing.T) {
	relay, other := groupAccountsSetup(t)
	if err := provider.RestoreGroups([]provider.Group{{ID: "work", Name: "Work", Routing: provider.Ordered,
		Members: []string{"relay/m"}, Accounts: []string{"relay/" + provider.KeyID("sk-work")}}}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	for _, rt := range groupRoutes("group/work") {
		relay.reset()
		w := askGroup(h, "", rt[0], rt[1])
		if w.Code != http.StatusOK || !slices.Equal(relay.asked(), []string{"sk-work"}) || len(other.asked()) != 0 {
			t.Fatalf("%s: %d %s, relay %v, other %v", rt[0], w.Code, w.Body, relay.asked(), other.asked())
		}
	}
	relay.mu.Lock()
	relay.refuse = map[string]bool{"sk-work": true}
	relay.mu.Unlock()
	for range 2 {
		relay.reset()
		w := askGroup(h, "", "/v1/chat/completions", `{"model":"group/work","messages":[{"role":"user","content":"hi"}]}`)
		if w.Code != 429 || !strings.Contains(w.Body.String(), "rate limited") || !slices.Equal(relay.asked(), []string{"sk-work"}) || len(other.asked()) != 0 {
			t.Fatalf("refused: %d %s, relay %v, other %v", w.Code, w.Body, relay.asked(), other.asked())
		}
	}
}

func TestGroupRejectsLegacyAccountPins(t *testing.T) {
	relay, other := groupAccountsSetup(t)
	if err := provider.RestoreGroups([]provider.Group{{ID: "pinned", Name: "Pinned", Routing: provider.Ordered,
		Members: []string{"relay/m#" + provider.KeyID("sk-work")}}}); err != nil {
		t.Fatal(err)
	}
	for _, rt := range groupRoutes("group/pinned") {
		relay.reset()
		other.reset()
		w := askGroup(New().Handler(), "", rt[0], rt[1])
		body := w.Body.String()
		want := "no longer routes"
		if strings.HasSuffix(rt[0], "/count_tokens") {
			want = "knows no model"
		}
		if w.Code != http.StatusNotFound || !strings.Contains(body, want) {
			t.Errorf("%s: %d %s", rt[0], w.Code, body)
		}
		if len(relay.asked()) != 0 || len(other.asked()) != 0 {
			t.Fatalf("%s reached an upstream: relay %v, other %v", rt[0], relay.asked(), other.asked())
		}
	}
}

// A group's allowed account can exclude the model in its own local list.
// The refusal names that list, and no upstream is asked. Chat and
// embeddings are separate same-model groups.
func TestGroupAccountModelListRefusal(t *testing.T) {
	for _, member := range []bool{false, true} {
		t.Run(map[bool]string{false: "group accounts", true: "member account"}[member], func(t *testing.T) {
			relay, other := groupAccountsSetup(t)
			p, err := provider.Find("relay")
			if err != nil {
				t.Fatal(err)
			}
			p.Models = append(p.Models, "embed-1")
			saveVendor(t, *p)
			work := provider.KeyID("sk-work")
			if err := provider.SetAccountModels("relay", work, []string{"small"}); err != nil {
				t.Fatal(err)
			}
			chat := provider.Group{ID: "pinned", Name: "Pinned", Routing: provider.Ordered, Members: []string{"relay/m"}}
			embed := provider.Group{ID: "pinned-embed", Name: "Pinned embed", Routing: provider.Ordered, Members: []string{"relay/embed-1"}}
			if member {
				chat.Members[0] += "#" + work
				embed.Members[0] += "#" + work
			} else {
				chat.Accounts = []string{"relay/" + work}
				embed.Accounts = []string{"relay/" + work}
			}
			if err := provider.RestoreGroups([]provider.Group{chat, embed}); err != nil {
				t.Fatal(err)
			}
			keys, secrets := newCaller(t, "Models")
			if _, err := access.Update("models-key", access.Change{Key: keys[0].ID, Models: []string{"group/pinned", "group/pinned-embed"}}); err != nil {
				t.Fatal(err)
			}
			h := New().Handler()
			routes := append(groupRoutes("group/pinned")[:6], [2]string{"/v1/embeddings", `{"model":"group/pinned-embed","input":"text"}`})
			for _, rt := range routes {
				w := askGroup(h, "", rt[0], rt[1])
				body := w.Body.String()
				if member {
					want := "no longer routes"
					if rt[0] == "/v1/embeddings" {
						want = "knows no embedding model"
					}
					if w.Code != http.StatusNotFound || !strings.Contains(body, want) {
						t.Errorf("%s %s: %d %s", rt[0], rt[1], w.Code, body)
					}
					w = askGroup(h, secrets[0], rt[0], rt[1])
					body = w.Body.String()
					if w.Code != http.StatusNotFound || !strings.Contains(body, want) || strings.Contains(body, provider.Mask("sk-work")) || strings.Contains(body, work) {
						t.Errorf("%s with a models key: %d %s", rt[0], w.Code, body)
					}
					continue
				}
				if !strings.Contains(body, provider.Mask("sk-work")) {
					t.Errorf("owner missing the account in %s", body)
				}
				if w.Code != http.StatusForbidden || !strings.Contains(body, "own list of models") || !strings.Contains(body, "Providers") || !strings.Contains(body, "account-models relay") {
					t.Errorf("%s %s: %d %s", rt[0], rt[1], w.Code, body)
				}
				w = askGroup(h, secrets[0], rt[0], rt[1])
				body = w.Body.String()
				if w.Code != 403 || !strings.Contains(body, "own list of models") || strings.Contains(body, provider.Mask("sk-work")) || strings.Contains(body, work) {
					t.Errorf("%s with a models key: %d %s", rt[0], w.Code, body)
				}
			}
			if len(relay.asked()) != 0 || len(other.asked()) != 0 {
				t.Fatalf("a refused request reached an upstream: relay %v, other %v", relay.asked(), other.asked())
			}
		})
	}
}

// An account outside the group leaving the model out of its own list is
// not what holds the group: the 403 names the group's accounts, and does
// not send the user to a list the group can't use.
func TestGroupAccountOutsideListNotNamed(t *testing.T) {
	relay, other := groupAccountsSetup(t)
	p, err := provider.Find("relay")
	if err != nil {
		t.Fatal(err)
	}
	p.Keys = []provider.KeyAccount{{Key: "sk-work", Off: true}, {Key: "sk-third"}}
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if err := provider.SetAccountModels("relay", provider.KeyID("sk-mine"), []string{"small"}); err != nil {
		t.Fatal(err)
	}
	if err := provider.RestoreGroups([]provider.Group{{ID: "pinned", Name: "Pinned", Routing: provider.Ordered,
		Members: []string{"relay/m"}, Accounts: []string{"relay/" + provider.KeyID("sk-work")}}}); err != nil {
		t.Fatal(err)
	}
	g, _, ok := provider.FindGroup("group/pinned")
	if !ok || g.Name == "" {
		t.Fatal("restored group not found")
	}
	h := New().Handler()
	for _, rt := range groupRoutes("group/pinned")[:6] {
		w := askGroup(h, "", rt[0], rt[1])
		body := w.Body.String()
		if w.Code != http.StatusForbidden || strings.Contains(body, "own list of models") || !strings.Contains(body, g.Name) {
			t.Errorf("%s %s: %d %s", rt[0], rt[1], w.Code, body)
		}
	}
	if len(relay.asked()) != 0 || len(other.asked()) != 0 {
		t.Fatalf("a refused request reached an upstream: relay %v, other %v", relay.asked(), other.asked())
	}
}

// An account pin is not saved onto a routing group. A restored group of
// one model at several providers, with no pin, is still served.
func TestGroupMemberAccountSaved(t *testing.T) {
	relay, other := groupAccountsSetup(t)
	work := provider.KeyID("sk-work")
	if err := provider.SaveGroup(provider.Group{Name: "Named", Members: []string{"relay/m#Company", "relay/m"}}); err == nil {
		t.Fatal("an account-pinned member was saved")
	}
	if err := provider.SaveGroup(provider.Group{Name: "Bad", Members: []string{"relay/m#nobody"}}); err == nil {
		t.Fatal("an account the provider lacks was saved")
	}
	if err := provider.SaveGroup(provider.Group{Name: "Bad", Members: []string{"group/named#" + work}}); err == nil {
		t.Fatal("a group on an account was saved")
	}
	if err := provider.RestoreGroups([]provider.Group{{ID: "named", Name: "Named", Routing: provider.Ordered,
		Members: []string{"relay/m#" + work, "relay/m"}}}); err != nil {
		t.Fatal(err)
	}
	refusedPinned(t, relay, other, "/v1/chat/completions", `{"model":"group/named","messages":[{"role":"user","content":"hi"}]}`)

	if err := provider.RestoreGroups([]provider.Group{{ID: "old", Name: "Old", Routing: provider.Ordered,
		Members: []string{"relay/m", "other/m"}}}); err != nil {
		t.Fatal(err)
	}
	g, _, ok := provider.FindGroup("group/old")
	if !ok || g.Incompatible || len(g.Accounts) != 0 {
		t.Fatalf("a group without accounts restored as %+v", g)
	}
	relay.reset()
	other.reset()
	w := askGroup(New().Handler(), "", "/v1/chat/completions", `{"model":"group/old","messages":[{"role":"user","content":"hi"}]}`)
	if w.Code != 200 {
		t.Fatalf("unpinned group: %d %s", w.Code, w.Body.String())
	}
	if len(relay.asked()) != 1 || len(other.asked()) != 0 {
		t.Fatalf("unpinned group: relay %v, other %v", relay.asked(), other.asked())
	}
}

func TestGroupMemberAccountsDraw(t *testing.T) {
	fresh(t)
	t.Cleanup(noRests)
	var mu sync.Mutex
	var asked []string
	var refuse bool
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		mu.Lock()
		asked = append(asked, key)
		no := refuse
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if no {
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"message":"rate limited","type":"rate_limit_error"}}`)
			return
		}
		io.WriteString(w, `{"created":1,"data":[{"b64_json":"iVBORw0KGgo="}]}`)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "art", Name: "Art", Chat: up.URL + "/v1", Key: "sk-mine",
		Keys: []provider.KeyAccount{{Key: "sk-work"}}, Models: []string{"gpt-image-1"}}); err != nil {
		t.Fatal(err)
	}
	work, mine := provider.KeyID("sk-work"), provider.KeyID("sk-mine")
	if err := provider.RestoreGroups([]provider.Group{
		{ID: "work", Name: "Work", Routing: provider.Ordered, Members: []string{"art/gpt-image-1"}, Accounts: []string{"art/" + work}},
		{ID: "easel", Name: "Easel", Routing: provider.Ordered, Members: []string{"art/gpt-image-1#" + work, "art/gpt-image-1#" + mine}},
		{ID: "pinned", Name: "Pinned", Routing: provider.Ordered, Members: []string{"art/gpt-image-1#" + work}},
	}); err != nil {
		t.Fatal(err)
	}
	s := New()
	for _, tc := range []struct {
		group   string
		limited bool
		status  int
		body    string
		keys    []string
	}{
		{"work", false, 200, "iVBORw0KGgo=", []string{"sk-work"}},
		{"work", true, 429, "rate limited", []string{"sk-work"}},
		{"easel", false, 404, "knows no model", nil},
		{"pinned", false, 404, "knows no model", nil},
	} {
		mu.Lock()
		asked, refuse = nil, tc.limited
		mu.Unlock()
		code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"group/`+tc.group+`","prompt":"a MegaPie"}`)
		mu.Lock()
		got := slices.Clone(asked)
		mu.Unlock()
		if code != tc.status || !strings.Contains(raw, tc.body) || !slices.Equal(got, tc.keys) {
			t.Fatalf("%s: %d %s asked %v", tc.group, code, raw, got)
		}
	}
}
