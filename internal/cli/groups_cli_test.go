package cli

import (
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// groupsHome is a machine of its own with two providers: a serves m and
// only-a, b serves vendor/m (so magpie finds group/auto-m).
func groupsHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir()) // no agent signed in
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("DSH_HOME", "") // a dsh profile is found through it, not through HOME
	for _, p := range []provider.Provider{
		{ID: "a", Name: "A", Key: "ka", Models: []string{"m", "only-a", "claude-opus-5-5"}, Chat: "http://127.0.0.1:1/v1"},
		{ID: "b", Name: "B", Key: "kb", Models: []string{"vendor/m", "gpt-5.5"}, Chat: "http://127.0.0.1:1/v1"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
}

func TestParseTokens(t *testing.T) {
	for in, want := range map[string]int{"200000": 200000, "200k": 200000, "200K": 200000, "1m": 1000000, "1.5m": 1500000, "128_000": 128000, " 32k ": 32000} {
		if got, err := parseTokens(in); err != nil || got != want {
			t.Errorf("%q: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"", "k", "lots", "-5", "1g", "nan", "inf", "1e20"} {
		if _, err := parseTokens(in); err == nil {
			t.Errorf("%q read", in)
		}
	}
}
func TestSimpleGroupCLI(t *testing.T) {
	groupsHome(t)
	for _, args := range [][]string{
		{"group", "set", "auto-m", "routing=rotate", "members=b/vendor/m,a/m"},
		{"group", "on", "auto-m"},
	} {
		if err := groupCmd(args); err != nil {
			t.Fatal(err)
		}
	}
	g, err := findGroup("auto-m")
	if err != nil || g.Disabled || g.Routing != "rotate" || strings.Join(g.Members, ",") != "b/vendor/m,a/m" {
		t.Fatalf("group: %+v / %v", g, err)
	}
	for _, args := range [][]string{
		{"group", "set", "auto-m", "members=a/only-a,b/vendor/m"},
		{"group", "set", "auto-m", "routing=fast"},
		{"group", "set", "auto-m", "routing=weight"},
		{"group", "set", "auto-m", "affinity=off"},
		{"group", "add", "new", "models=a/m,b/vendor/m"},
		{"group", "rm", "auto-m"},
	} {
		if err := groupCmd(args); err == nil {
			t.Fatalf("accepted %v", args)
		}
	}
	if err := groupCmd([]string{"group", "off", "auto-m"}); err != nil {
		t.Fatal(err)
	}
	if g, err := findGroup("auto-m"); err != nil || !g.Disabled || g.Routing != "rotate" {
		t.Fatalf("after disabling %+v / %v", g, err)
	}
}
