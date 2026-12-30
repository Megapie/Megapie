package update

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestCopiedCLI(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("only the Mac keeps the command apart from the app")
	}

	bin := t.TempDir()
	t.Setenv("MAGPIE_BIN_DIR", bin)
	cli := filepath.Join(bin, "megapie")
	check := func(want string) {
		t.Helper()
		if got := CopiedCLI(); got != want {
			t.Errorf("copied command = %q, want %q", got, want)
		}
	}
	check("")
	if err := os.WriteFile(cli, []byte("standalone copy"), 0755); err != nil {
		t.Fatal(err)
	}
	check(cli)
	if err := os.Remove(cli); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/Applications/MegaPie.app/Contents/MacOS/megapie", cli); err != nil {
		t.Fatal(err)
	}
	check("")
}
