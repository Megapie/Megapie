package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// `magpie provider rm` keeps a provider a setting is on a model of, saying
// where (#11601), and moves the agents on it once none is.
func TestProviderRmInUse(t *testing.T) {
	groupsHome(t)
	claude := filepath.Join(os.Getenv("HOME"), ".claude/settings.json")
	if err := os.MkdirAll(filepath.Dir(claude), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claude, []byte(`{"model":"a/m"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := provider.Find("a")
	if err != nil {
		t.Fatal(err)
	}
	s := settings.Load()
	s.Vision = "a/m"
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	if err := providerCmd([]string{"provider", "rm", "a"}); err == nil || err.Error() != p.Name+" is used by Settings › Models › Image recognition: pick another model there first" {
		t.Errorf("removed under a setting: %v", err)
	}
	if b, _ := os.ReadFile(claude); !strings.Contains(string(b), "a/m") {
		t.Errorf("refused, yet the agent moved: %s", b)
	}
	s.Vision = ""
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	if _, err := stdoutOf(t, func() error { return providerCmd([]string{"provider", "rm", "a"}) }); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Find("a"); err == nil {
		t.Error("still there")
	}
}
