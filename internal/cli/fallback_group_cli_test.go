package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestFallbackCmdRejectsGroupsAndModels(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("DSH_HOME", "")
	for _, p := range []provider.Provider{
		{ID: "plan", Name: "Plan", Key: "kp", Models: []string{"m", "x"}, Chat: "http://127.0.0.1:1/v1"},
		{ID: "a", Name: "A", Key: "ka", Models: []string{"x"}, Chat: "http://127.0.0.1:2/v1"},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{"group/auto-x", "a/x", "group/nothing"} {
		if err := providerCmd([]string{"provider", "fallback", "plan", target}); err == nil {
			t.Errorf("accepted fallback %s", target)
		}
	}
	p, err := provider.Find("plan")
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Fallback) != 0 {
		t.Fatalf("fallback saved: %v", p.Fallback)
	}
}
