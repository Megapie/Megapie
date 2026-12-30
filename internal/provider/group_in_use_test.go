package provider

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/settings"
)

func inUseHome(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	for _, id := range []string{"a", "b"} {
		if err := Save(Provider{ID: id, Name: id, Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"x", "y"}}); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"Pool", "Spare"} {
		if err := SaveGroup(Group{Name: name, Members: []string{"a/x", "b/y"}}); err != nil {
			t.Fatal(err)
		}
	}
}

// Removing a provider left the settings on its models naming one that was
// gone (#11601). It is refused as a group's removal is, by every setting a
// rename follows, and takes no setting on another provider's model for its
// own.
func TestDeleteProviderASettingIsOn(t *testing.T) {
	for _, j := range jobModels {
		t.Run(j.says+" "+j.label, func(t *testing.T) {
			inUseHome(t)
			s := settings.Load()
			*j.at(&s) = "a/x"
			if err := settings.Save(s); err != nil {
				t.Fatal(err)
			}
			err := Delete("a")
			var used *InUse
			if !errors.As(err, &used) || len(used.Of) != 1 || used.Of[0].ID != "a" || len(used.Of[0].Places) != 1 ||
				used.Of[0].Places[0].Label != j.label || used.Of[0].Places[0].Agent != j.says {
				t.Fatalf("removed under it: %v", err)
			}
			if want := "a is used by " + inPage(t, j) + ": pick another model there first"; err.Error() != want {
				t.Errorf("%v; want %s", err, want)
			}
			if _, err := Find("a"); err != nil {
				t.Fatalf("refused, yet it went: %v", err)
			}
			s = settings.Load()
			*j.at(&s) = "b/y"
			if err := settings.Save(s); err != nil {
				t.Fatal(err)
			}
			if err := Delete("a"); err != nil {
				t.Fatalf("not on it any more: %v", err)
			}
			if _, err := Find("a"); err == nil {
				t.Error("still there")
			}
		})
	}
}

// However the setting spells the provider, it is that provider; a group
// with its model in it isn't, for the group picks another member.
func TestDeleteProviderInUseSpellings(t *testing.T) {
	inUseHome(t)
	was := AgentHere
	t.Cleanup(func() { AgentHere = was })
	AgentHere = func(id string) bool { return id != "dsh" }
	set := func(ref string) {
		t.Helper()
		if err := settings.Save(settings.Settings{DesktopSubagentModel: ref}); err != nil {
			t.Fatal(err)
		}
	}
	for _, ref := range []string{"a/x", "a/x:high", "magpie/a/x", "a/gone"} {
		set(ref)
		if err := providerInUse("a"); err == nil || !strings.Contains(err.Error(), "Claude Desktop subagent model") {
			t.Errorf("%s: %v", ref, err)
		}
		if err := providerInUse("b"); err != nil {
			t.Errorf("%s holds b: %v", ref, err)
		}
	}
	for _, ref := range []string{"", "off", "group/pool", "auto/x", "nobody/x"} {
		set(ref)
		if err := providerInUse("a"); err != nil {
			t.Errorf("%q: %v", ref, err)
		}
	}
	// renamed: a setting on the id it had is on it still
	if err := Rename("a", "relay"); err != nil {
		t.Fatal(err)
	}
	set("a/x")
	if err := Delete("relay"); err == nil {
		t.Error("removed under a setting on the id it had")
	}
	// no such provider is Delete's own to say
	if err := Delete("nobody"); err == nil || strings.Contains(err.Error(), "used by") {
		t.Errorf("no such provider: %v", err)
	}
	for _, f := range []string{settings.Path(), settings.Path() + ".bak"} {
		if err := os.WriteFile(f, []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := Delete("relay"); err == nil {
		t.Error("removed with settings that can't be read")
	}
}

// inPage is how a refusal says a setting: the way to its row, as the page
// has it, then the row's name.
func inPage(t *testing.T, j jobModel) string {
	t.Helper()
	page := "Settings › Models"
	switch j.label {
	case "Translation":
		page = "Settings › Models › Advanced"
	case "Instead of masking, send to":
		page = "Settings › Privacy & Security"
	}
	if j.agent != "" {
		page = "Agents"
	}
	return page + " › " + strings.TrimSpace(j.says+" "+j.label)
}
