package gui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
)

// A group tells its accounts in the order the gateway would try them, each
// by its number in its provider's list, with when its quota resets and
// whether it is nearly used up; reading it moves no turn.
func TestGroupSeatsAreTheGatewaysOrder(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	now := time.Now()
	renews := map[string]time.Time{"secret-a1": now.Add(120 * time.Hour), "secret-a2": now.Add(48 * time.Hour), "secret-a3": now.Add(24 * time.Hour)}
	used := map[string]int{"secret-a1": 400, "secret-a2": 300, "secret-a3": 796}
	relay := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		fmt.Fprintf(w, `{"isValid":true,"mode":"quota_limited","status":"active","rate_limits":[{"window":"7d","limit":800,"used":%d,"remaining":%d,"reset_at":%q}]}`,
			used[key], 800-used[key], renews[key].Format(time.RFC3339))
	}))
	t.Cleanup(relay.Close)
	t.Cleanup(func() { provider.ReadsOutEnded(time.Minute) })
	a := provider.Provider{ID: "a", Name: "A", Key: "secret-a1", KeyName: "one", Keys: []provider.KeyAccount{{Key: "secret-a2", Name: "two"}, {Key: "secret-a3", Name: "three"}},
		Chat: relay.URL + "/v1", BalanceURL: relay.URL + "/v1/usage", Models: []string{"qwen"}}
	for _, p := range []provider.Provider{a, {ID: "b", Name: "B", Key: "secret-b", Chat: "http://127.0.0.1:1/v1", Models: []string{"qwen"}}} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	saved, err := provider.Find("a")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range saved.KeysOn() {
		for end := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if _, ok := provider.KeyAllowance(saved.WithKey(k)); ok {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("%s's windows were never read", k.Name)
			}
		}
	}
	seats := func(routing string) string {
		t.Helper()
		if err := provider.ConfigureGroup("auto-qwen", nil, &routing, nil); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range groupsState().Groups[0].Plan {
			if strings.Contains(s.Key, "secret-a") {
				t.Fatalf("key leaked: %+v", s)
			}
			said := fmt.Sprintf("%s#%d", s.Member, s.N)
			if s.Resets != nil {
				said += fmt.Sprintf(" %.0fh", time.Until(*s.Resets).Hours())
			}
			out = append(out, strings.TrimSpace(said+" "+s.State))
		}
		return strings.Join(out, ", ")
	}
	if got, want := seats(""), "a/qwen#2 48h, a/qwen#1 120h, a/qwen#3 24h spent, b/qwen#1"; got != want {
		t.Errorf("quota first: %s, want %s", got, want)
	}
	if err := provider.SetOff("b", true); err != nil {
		t.Fatal(err)
	}
	if got, want := seats(""), "a/qwen#2 48h, a/qwen#1 120h, a/qwen#3 24h spent"; got != want {
		t.Errorf("b switched off: %s, want %s", got, want)
	}
	if info := groupsState().Groups[0].Info; info[0].Off || !info[1].Off {
		t.Errorf("which provider is off: %+v", info)
	}
	if err := provider.SetOff("b", false); err != nil {
		t.Fatal(err)
	}
	routes.Forget(provider.GroupPrefix + "auto-qwen")
	t.Cleanup(func() { routes.Forget(provider.GroupPrefix + "auto-qwen") })
	first := seats(provider.Rotate)
	for range 2 {
		if again := seats(provider.Rotate); again != first {
			t.Errorf("read again, in turn went from %s to %s", first, again)
		}
	}
}
