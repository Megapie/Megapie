package provider

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/filememo"
)

func accountListFixture(t testing.TB, n int) (Provider, []string) {
	t.Helper()
	isolate(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("MAGPIE_NO_ACCOUNTS", "")
	Changed()
	const id = "fixture"
	p := Provider{ID: id, Name: "Fixture", Account: &Account{Agent: id, User: "USER-000", Plan: "live"}}
	var logins []savedLogin
	var users []string
	names := map[string]string{}
	for i := range n {
		u := fmt.Sprintf("user-%03d", i)
		users = append(users, u)
		names[u] = fmt.Sprintf("team %d", i)
		logins = append(logins, savedLogin{ID: fmt.Sprintf("stable-%03d", i), Agent: id, User: u, Plan: "remembered"})
	}
	logins = append(logins, savedLogin{ID: "other", Agent: "unrelated", User: "user-001"})
	if err := writeLogins(logins); err != nil {
		t.Fatal(err)
	}
	ps := make([]Provider, 48)
	for i := range ps {
		ps[i].ID = fmt.Sprintf("other-%02d", i)
	}
	ps = append(ps, Provider{ID: id, AccountNames: names})
	raw, err := json.Marshal(file{Providers: ps})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(Path(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	Changed()
	return p, users
}

func TestAccountListKeepsIDsWithoutCopyingSignIns(t *testing.T) {
	p, users := accountListFixture(t, 40)
	defer Hold()()
	first := p.AccountIDs()
	if len(first) != len(users) || first[0].ID != "stable-000" || first[0].User != "USER-000" || first[0].Plan != "live" {
		t.Fatalf("wanted the active account first and each account once, got %d accounts: %v", len(first), first)
	}
	before := loginsCopied.Load()
	names := p.AccountRefs()
	list := p.AccountIDs()
	if len(names) != len(users) || len(list) != len(users) {
		t.Fatalf("got %d refs and %d accounts, want %d", len(names), len(list), len(users))
	}
	for i, a := range list {
		if names[i] != a.User || a.ID != fmt.Sprintf("stable-%03d", i) {
			t.Fatalf("account %d: %+v, ref %s", i, a, names[i])
		}
	}
	if user, ok := p.accountRef("team 39"); !ok || user != "user-039" {
		t.Errorf("by alias: %q %t", user, ok)
	}
	if user, ok := p.accountRef("stable-018"); !ok || user != "user-018" {
		t.Errorf("by id: %q %t", user, ok)
	}
	if n := loginsCopied.Load() - before; n != 0 {
		t.Errorf("listing or resolving read-only account IDs copied all sign-ins %d times", n)
	}
	saved := readLogins()
	i := slices.IndexFunc(saved, func(l savedLogin) bool { return l.ID == "stable-018" })
	if i < 0 {
		t.Fatal("missing stable-018")
	}
	saved[i].User = "renamed"
	if err := writeLogins(saved); err != nil {
		t.Fatal(err)
	}
	if user, ok := p.accountRef("stable-018"); !ok || user != "renamed" {
		t.Errorf("after a rename: %q %t", user, ok)
	}
}

func TestAccountNameMustPickOneUser(t *testing.T) {
	p, users := accountListFixture(t, 3)
	if _, err := AccountByName(p.ID, append(users, "team 1 · seat"), "TEAM 1"); err == nil {
		t.Fatal("picked an alias that also names a different account")
	}
	if got, err := AccountByName(p.ID, users, "  TEAM 1  "); got != "user-001" || err != nil {
		t.Errorf("unique alias: %q, %v", got, err)
	}
	if got := LoginID("unrelated", "UsEr-001"); got != "other" {
		t.Errorf("ID crossed agents: %q", got)
	}
}

func BenchmarkListAccounts(b *testing.B) {
	for _, n := range []int{10, 100, 400} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			p, users := accountListFixture(b, n)
			defer Hold()()
			if got := p.AccountIDs(); len(got) != n {
				b.Fatalf("got %d accounts", len(got))
			}
			b.Run("list", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					if len(p.AccountIDs()) != n {
						b.Fatal("lost account")
					}
				}
			})
			b.Run("lookup", func(b *testing.B) {
				alias := fmt.Sprintf("team %d", n-1)
				b.ReportAllocs()
				for b.Loop() {
					u, err := AccountByName(p.ID, users, alias)
					if err != nil || u != users[n-1] {
						b.Fatal(u, err)
					}
				}
			})
		})
	}
}

func TestAccountIDAfterAnotherProcessChangesTheLogin(t *testing.T) {
	p, _ := accountListFixture(t, 3)
	defer func(d time.Duration) { heldFor = d }(heldFor)
	heldFor = time.Hour
	defer Hold()()
	if old := p.AccountID(); old != "stable-000" {
		t.Fatalf("initial account: %q", old)
	}
	logins := readLogins()
	for i := range logins {
		if logins[i].ID == "stable-000" {
			logins[i].ID = "replacement-for-000"
		}
	}
	raw, err := json.Marshal(logins)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(loginsPath(), raw, 0600); err != nil {
		t.Fatal(err)
	}
	filememo.Look(loginsPath())
	if got := p.AccountID(); got != "replacement-for-000" {
		t.Errorf("the active account kept its previous ID %q", got)
	}
	if got := p.AccountIDs()[0].ID; got != "replacement-for-000" {
		t.Errorf("the list kept the previous ID %q", got)
	}
}
