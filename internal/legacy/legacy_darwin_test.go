package legacy

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestCarryFolder(t *testing.T) {
	d := t.TempDir()
	from, to := filepath.Join(d, "com.old"), filepath.Join(d, "new")
	if err := carryFolder(from, to); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(from, "WebsiteData", "db"), "prefs")
	if err := carryFolder(from, to); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(to, "WebsiteData", "db")) != "prefs" {
		t.Error("the storage didn't come along")
	}
	write(t, filepath.Join(to, "WebsiteData", "db"), "newer")
	if err := carryFolder(from, to); err != nil {
		t.Fatal(err)
	}
	if read(t, filepath.Join(to, "WebsiteData", "db")) != "newer" {
		t.Error("the storage the app has now was written over")
	}
}

// Against the system's own defaults, under names of this test's.
func TestCarryDefaults(t *testing.T) {
	run := func(name string, args ...string) error { return exec.Command(name, args...).Run() }
	base := "app.megapie-test-" + strconv.Itoa(os.Getpid())
	from, to := base+".from", base+".to"
	me, err := user.Current() // defaults writes there whatever HOME is
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for _, d := range []string{from, to} {
			run("defaults", "delete", d) // leaves an empty plist
			os.Remove(filepath.Join(me.HomeDir, "Library", "Preferences", d+".plist"))
		}
	})
	key := "NSStatusItem Preferred Position Item-0"
	if err := run("defaults", "write", from, key, "-float", "321"); err != nil {
		t.Fatal(err)
	}
	if err := carryDefaults(from, to, run); err != nil {
		t.Fatal(err)
	}
	get := func() string {
		out, _ := exec.Command("defaults", "read", to, key).Output()
		return strings.TrimSpace(string(out))
	}
	if get() != "321" {
		t.Fatalf("the icon's place is %q", get())
	}
	run("defaults", "write", from, key, "-float", "1")
	if err := carryDefaults(from, to, run); err != nil || get() != "321" {
		t.Errorf("carried over what is there: %q, %v", get(), err)
	}
}
