package tray

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

// fakeDesktopTools puts update-desktop-database and an xdg-mime that
// remembers the defaults it is given and answers `query default` with them,
// each call logged to calls (names only, or with arguments).
func fakeDesktopTools(t *testing.T, bin, calls string, args bool) {
	t.Helper()
	t.Setenv("MAGPIE_SCHEME_TEST_CALLS", calls)
	t.Setenv("PATH", bin)
	for _, name := range []string{"update-desktop-database", "xdg-mime"} {
		log := `printf '%s\n' '` + name + `'`
		if args {
			log = `printf '%s\n' '` + name + `' "$@"`
		}
		script := "#!/bin/sh\n" + log + ` >> "$MAGPIE_SCHEME_TEST_CALLS"` + "\n"
		if name == "xdg-mime" {
			script += `f="$MAGPIE_SCHEME_TEST_CALLS.${3##*/}"` + "\n" + // PATH holds only these two, so shell builtins
				`[ "$1" = query ] && { [ -f "$f" ] && read -r v < "$f" && echo "$v"; exit 0; }` + "\n" +
				`[ "$1" = default ] && echo "$2" > "$f"` + "\n"
		}
		testenv.Program(t, filepath.Join(bin, name), script)
	}
}

func TestRegisterScheme(t *testing.T) {
	for _, tc := range []struct {
		name     string
		flatpak  bool
		existing bool
	}{
		{"flatpak without entry", true, false},
		{"flatpak with entry", true, true},
		{"native without entry", false, false},
		{"native with entry", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FLATPAK_ID", "")
			if tc.flatpak {
				t.Setenv("FLATPAK_ID", "ai.usemagpie.Magpie")
			}
			root := t.TempDir()
			data := filepath.Join(root, "data")
			t.Setenv("XDG_DATA_HOME", data)
			bin := filepath.Join(root, "bin")
			if err := os.Mkdir(bin, 0o755); err != nil {
				t.Fatal(err)
			}
			calls := filepath.Join(root, "calls")
			fakeDesktopTools(t, bin, calls, true)
			dir := filepath.Join(data, "applications")
			path := filepath.Join(dir, "megapie.desktop")
			const old = "[Desktop Entry]\nExec=/usr/bin/magpie %u\nMimeType=x-scheme-handler/magpie;\n"
			if tc.existing {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := registerScheme(); err != nil {
				t.Fatal(err)
			}
			if tc.flatpak {
				if tc.existing {
					if got, err := os.ReadFile(path); err != nil || string(got) != old {
						t.Fatalf("existing desktop entry changed: %q, %v", got, err)
					}
				} else if _, err := os.Stat(dir); !os.IsNotExist(err) {
					t.Fatalf("applications directory was created: %v", err)
				}
				if _, err := os.Stat(filepath.Join(data, "icons")); !os.IsNotExist(err) {
					t.Fatalf("icon was installed: %v", err)
				}
				if got, err := os.ReadFile(calls); !os.IsNotExist(err) {
					t.Fatalf("desktop registration ran: %q, %v", got, err)
				}
				return
			}
			exe, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(path)
			if err != nil || !strings.Contains(string(got), "Exec="+exe+" %u\n") || !strings.Contains(string(got), "MimeType=x-scheme-handler/megapie;x-scheme-handler/magpie;\n") {
				t.Fatalf("desktop entry: %q, %v", got, err)
			}
			checkDesktopBinding(t, data, string(got))
			// An entry for this executable is already registered on the next run.
			if err := registerScheme(); err != nil {
				t.Fatal(err)
			}
			// ccswitch:// is CC Switch's: never asked about or claimed
			want := "update-desktop-database\n" + dir + "\n" + "xdg-mime\ndefault\nmegapie.desktop\nx-scheme-handler/megapie\nx-scheme-handler/magpie\n"
			if got, err := os.ReadFile(calls); err != nil || string(got) != want {
				t.Fatalf("registration calls: %q, want %q (%v)", got, want, err)
			}
		})
	}
}

// checkDesktopBinding: the entry names the window's class and an icon that
// is installed, so neither the dock nor the app grid draws a gear (#2626).
func checkDesktopBinding(t *testing.T, data, entry string) {
	t.Helper()
	if !strings.Contains(entry, "\nStartupWMClass="+programName+"\n") || !strings.Contains(entry, "\nIcon=megapie\n") {
		t.Fatalf("desktop entry doesn't bind the window %q and its icon: %q", programName, entry)
	}
	icon, err := os.ReadFile(filepath.Join(data, "icons", "hicolor", "256x256", "apps", "megapie.png"))
	if err != nil || !bytes.Equal(icon, desktopIcon) {
		t.Fatalf("icon not installed: %d bytes, %v", len(icon), err)
	}
	if c, err := png.DecodeConfig(bytes.NewReader(icon)); err != nil || c.Width != 256 || c.Height != 256 {
		t.Fatalf("icon in 256x256 is %dx%d (%v)", c.Width, c.Height, err)
	}
}

// The entry of a magpie in a folder with a space in its name starts that
// magpie: unquoted, the desktop ran the part before the space (#11656).
func TestSchemeEntryQuotesItsPath(t *testing.T) {
	run, entry := schemeEntry("/home/u/my apps/magpie")
	if run != `Exec="/home/u/my apps/magpie" %u` || !strings.Contains(entry, "\n"+run+"\n") {
		t.Fatalf("%s in %q", run, entry)
	}
	if run, _ := schemeEntry("/usr/bin/magpie"); run != "Exec=/usr/bin/magpie %u" {
		t.Fatalf("a plain path: %s", run)
	}
}

// An entry an older magpie (or install.sh) wrote for this executable has no
// megapie:// link; it is written again, once, and the icon put beside it.
func TestRegisterSchemeBindsAnOlderEntry(t *testing.T) {
	t.Setenv("FLATPAK_ID", "")
	root := t.TempDir()
	data := filepath.Join(root, "data")
	t.Setenv("XDG_DATA_HOME", data)
	bin := filepath.Join(root, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(root, "calls")
	fakeDesktopTools(t, bin, calls, false)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(data, "applications")
	path := filepath.Join(dir, "megapie.desktop")
	// it names the window class: claiming no megapie:// is what it lacks
	older := "[Desktop Entry]\nStartupWMClass=" + programName + "\nType=Application\nName=magpie\nComment=Every agent's model. One place.\nExec=" + exe +
		" %u\nIcon=magpie\nCategories=Development;Utility;\nMimeType=x-scheme-handler/magpie;\nTerminal=false\n"
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(older), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := registerScheme(); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checkDesktopBinding(t, data, string(got))
	if c, err := os.ReadFile(calls); err != nil || string(c) != "update-desktop-database\nxdg-mime\n" {
		t.Fatalf("registered %q, want once (%v)", c, err)
	}
}

func TestRegisterSchemeTakesOverTheOldName(t *testing.T) {
	t.Setenv("FLATPAK_ID", "")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mine := range []bool{true, false} {
		root := t.TempDir()
		data := filepath.Join(root, "data")
		t.Setenv("XDG_DATA_HOME", data)
		bin := filepath.Join(root, "bin")
		os.Mkdir(bin, 0o755)
		fakeDesktopTools(t, bin, filepath.Join(root, "calls"), false)
		run := exe
		if !mine {
			run = "/usr/bin/magpie"
		}
		old := filepath.Join(data, "applications", "magpie.desktop")
		if err := os.MkdirAll(filepath.Dir(old), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(old, []byte("[Desktop Entry]\nExec="+run+" %u\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := registerScheme(); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(old); (mine && !os.IsNotExist(err)) || (!mine && err != nil) {
			t.Errorf("mine %v: old entry %v", mine, err)
		}
		if _, err := os.Stat(filepath.Join(data, "applications", "megapie.desktop")); err != nil {
			t.Error(err)
		}
	}
}
