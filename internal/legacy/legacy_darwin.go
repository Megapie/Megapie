package legacy

import (
	"errors"
	"html"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/magpie/internal/lazyre"
)

var agentProgram = lazyre.New(`<key>ProgramArguments</key>\s*<array>\s*<string>([^<]+)</string>`)

// Agent is the launch agent MegaPie wrote under the old label, "" when
// there is none. magpie itself writes that file too, for its own program:
// that one isn't MegaPie's to change.
func Agent(label string) string {
	home, _ := os.UserHomeDir()
	p := filepath.Join(home, "Library", "LaunchAgents", label+".plist")
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	m := agentProgram.FindSubmatch(b)
	if m == nil || filepath.Base(html.UnescapeString(string(m[1]))) != "megapie" {
		return ""
	}
	return p
}

// CarryApp gives the app named id what macOS kept for it under the old
// bundle id: the pages' storage, and the defaults that hold where the menu
// bar icon is. Each only when id has none of its own. run runs a program
// (this package can't import proc).
func CarryApp(id string, run func(name string, args ...string) error) error {
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	web := filepath.Join(home, "Library", "WebKit")
	return errors.Join(carryFolder(filepath.Join(web, BundleID), filepath.Join(web, id)), carryDefaults(BundleID, id, run))
}

func carryFolder(from, to string) error {
	if _, err := os.Stat(from); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	tmp := to + ".new"
	if err := os.RemoveAll(tmp); err != nil {
		return err
	}
	if err := os.CopyFS(tmp, os.DirFS(from)); err != nil {
		return errors.Join(err, os.RemoveAll(tmp))
	}
	return os.Rename(tmp, to)
}

func carryDefaults(from, to string, run func(string, ...string) error) error {
	if run("defaults", "read", to) == nil {
		return nil
	}
	if run("defaults", "read", from) != nil {
		return nil // none kept
	}
	f, err := os.CreateTemp("", "megapie-defaults-*.plist")
	if err != nil {
		return err
	}
	f.Close()
	defer os.Remove(f.Name())
	if err := run("defaults", "export", from, f.Name()); err != nil {
		return err
	}
	return run("defaults", "import", to, f.Name())
}

// AppLeft is what macOS still keeps for the app under its old bundle id,
// once the app named id has its own of it. None while an app by the old id
// (the magpie MegaPie was forked from) is installed: it is that one's.
func AppLeft(id string) (left []string) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil
	}
	for _, dir := range []string{"/Applications", filepath.Join(home, "Applications")} {
		if b, err := os.ReadFile(filepath.Join(dir, "magpie.app", "Contents", "Info.plist")); err == nil && strings.Contains(string(b), BundleID) {
			return nil
		}
	}
	lib := filepath.Join(home, "Library")
	for _, p := range []string{"WebKit/%s", "Caches/%s", "HTTPStorages/%s", "Preferences/%s.plist", "Saved Application State/%s.savedState"} {
		old := filepath.Join(lib, strings.ReplaceAll(p, "%s", BundleID))
		if _, err := os.Lstat(old); err != nil {
			continue
		}
		if _, err := os.Lstat(filepath.Join(lib, strings.ReplaceAll(p, "%s", id))); err == nil {
			left = append(left, old)
		}
	}
	return left
}
