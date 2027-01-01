package cli

import (
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestRetriesCmd(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := provider.Save(provider.Provider{ID: "xk", Name: "xk", Chat: "https://example.invalid/v1", Key: "k"}); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"retries", "xk", "count=4", "on=429", "pass=400"},
		{"set", "xk", "retries=3"}, {"set", "xk", "pass-errors=yes"}, {"set", "xk", "fallback=b/m"},
	} {
		if err := providerCmd(append([]string{"provider"}, args...)); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	p, err := provider.Find("xk")
	if err != nil {
		t.Fatal(err)
	}
	if p.RetryCount != nil || p.PassErrors || len(p.Fallback) != 0 {
		t.Error("retired routing options changed")
	}
}
