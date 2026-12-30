package shortcut

import (
	"strings"
	"testing"
)

func TestTarget(t *testing.T) {
	for in, want := range map[string]string{
		`C:\Tools\megapie-windows-amd64.exe`:         `C:\Tools\megapie-windows-amd64.exe`,
		`C:\Tools\megapie.exe.old`:                   `C:\Tools\megapie.exe`,
		`C:\Tools\megapie.exe.old-3`:                 `C:\Tools\megapie.exe`,
		`C:\Tools\megapie.exe.new`:                   `C:\Tools\megapie.exe`,
		`C:\Tools\MAGPIE.EXE.OLD`:                    `C:\Tools\MAGPIE.EXE`,
		`C:\old\megapie.exe`:                         `C:\old\megapie.exe`,
		`C:\Tools\megapie.exe.older`:                 `C:\Tools\megapie.exe.older`,
		`/usr/local/bin/magpie`:                      `/usr/local/bin/magpie`,
		`C:\Users\me\Downloads\magpie (1).exe.old-2`: `C:\Users\me\Downloads\magpie (1).exe`,
	} {
		if got := Target(in); got != want {
			t.Errorf("Target(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStale(t *testing.T) {
	exe := "/tools/megapie.exe"
	for _, c := range []struct {
		target, dir string
		stale       bool
	}{
		{"", "", true},                             // no shortcut yet
		{"/tools/megapie.exe", "/tools", false},    // already this one
		{"/TOOLS/Megapie.EXE", "/Tools/", false},   // the same, in another case
		{"/downloads/megapie.exe", "/tools", true}, // the exe was moved
		{"/tools/megapie.exe", "/downloads", true}, // starts in another folder
		{"/tools/megapie.exe", "", true},           // in no folder
	} {
		if got := Stale(c.target, c.dir, exe); got != c.stale {
			t.Errorf("Stale(%q, %q) = %v, want %v", c.target, c.dir, got, c.stale)
		}
	}
}

// Installed apps runs the exe it names, quoted, with the arguments the
// CLI opens the window on (the path has spaces under a user's name).
func TestUninstallCommand(t *testing.T) {
	got := UninstallCommand(`C:\Users\Ann Lee\AppData\Local\Programs\megapie\megapie.exe`)
	want := `"C:\Users\Ann Lee\AppData\Local\Programs\megapie\megapie.exe" uninstall --window`
	if got != want {
		t.Fatalf("UninstallCommand = %s, want %s", got, want)
	}
}

// winget takes an Installed apps entry for the package whose product code
// is the entry's key name, or whose name and publisher are the entry's.
// Under "magpie" it was newdee.Magpie's (product code "magpie"), and
// `winget upgrade` installed that app beside magpie (liushiqi on X). The
// names below are winget's own for packages that aren't magpie, read from
// its index (cdn.winget.microsoft.com/cache/source2.msix, 2026-12-03).
func TestInstalledAppsEntryIsNoOtherPackages(t *testing.T) {
	for _, code := range LegacyProductCodes {
		if strings.EqualFold(ProductCode, code) {
			t.Errorf("ProductCode %q is another package's in winget", ProductCode)
		}
	}
	// name "magpie" with publisher "blinue" (Blinue.Magpie) and "dfine"
	// (newdee.Magpie): the publisher alone tells them apart
	for _, pub := range []string{"blinue", "dfine"} {
		if strings.EqualFold(Publisher, pub) {
			t.Errorf("Publisher %q is another MegaPie's in winget", Publisher)
		}
	}
}
