package gateway

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gwbudget"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

func TestMain(m *testing.M) { testenv.Main(m) }

func manifest(t *testing.T) pluginrt.Manifest {
	t.Helper()
	for _, m := range pluginrt.Registered() {
		if m.ID == "gateway" {
			return m
		}
	}
	t.Fatal("gateway sharing not registered")
	return pluginrt.Manifest{}
}

func sandbox(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
}

// On serves the limiter, off doesn't, and a key held to a limit is then
// refused rather than let in unlimited; on again serves it.
func TestOnServesOffDoesNot(t *testing.T) {
	sandbox(t)
	who := access.Identity{KeyID: "k1", KeyName: "Capped", Limit: &access.Limit{Period: "day", Tokens: 100}}
	rt := pluginrt.New([]pluginrt.Manifest{manifest(t)})
	defer rt.Stop()
	limited := func(want bool) {
		t.Helper()
		l, err := gwbudget.Limiting(who)
		if want && (l == nil || err != nil) {
			t.Fatalf("on: limiter %v, %v (%+v)", l, err, rt.Statuses())
		}
		if !want && (l != nil || !errors.Is(err, gwbudget.ErrUnlimited)) {
			t.Fatalf("off: limiter %v, %v, not refused (%+v)", l, err, rt.Statuses())
		}
	}
	limited(false)
	rt.Reconcile(map[string]bool{"gateway": true}, nil)
	limited(true)
	rt.Reconcile(map[string]bool{"gateway": false}, nil)
	limited(false)
	rt.Reconcile(map[string]bool{"gateway": true}, nil)
	limited(true)
	if l, err := gwbudget.Limiting(access.Identity{KeyID: "k2", KeyName: "Free"}); l != nil || err != nil {
		t.Errorf("a key with no limit asked the limiter: %v, %v", l, err)
	}
}

func TestSharingRequiresConsent(t *testing.T) {
	sandbox(t)
	m := manifest(t)
	preset := pluginrt.File{Preset: pluginrt.PresetAll}
	on := func() bool { return pluginrt.Compose([]pluginrt.Manifest{m}, preset)[0].Enabled }
	if on() {
		t.Fatal("preset exposed the gateway")
	}
	if err := m.Switch.Set(true); err != nil {
		t.Fatal(err)
	}
	keys, err := access.List()
	if err != nil || len(keys) != 1 || !on() {
		t.Fatal("missing initial sharing key", err)
	}
	if _, err = access.Update("limit-key", access.Change{Key: keys[0].ID, Limit: &access.Limit{Period: "day", Tokens: 700}}); err != nil {
		t.Fatal(err)
	}
	if err := settings.SetTunnels(true); err != nil {
		t.Fatal(err)
	}
	if err := pluginrt.Set("gateway", false); err == nil {
		t.Fatal("turned off with a key")
	}
	if err := access.ConfigureLAN(false, false); err != nil {
		t.Fatal(err)
	}
	if !on() || settings.Ref().LAN || settings.Ref().Tunnels {
		t.Fatal("keep management alone with keys")
	}
	keys, err = access.List()
	if err != nil || len(keys) != 1 || len(keys[0].Limits()) != 1 {
		t.Fatal("lost saved key or limits", err)
	}
	if _, err := access.Update("remove-key", access.Change{Key: keys[0].ID}); err != nil {
		t.Fatal(err)
	}
	if err := pluginrt.Set("gateway", false); err != nil || on() {
		t.Fatal("could not disable after last key", err)
	}
}
