package agent

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// T3 Code's app by each name its builds take (#8790's reporter runs the
// nightly build).
func TestT3CodeAppNames(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("T3 Code's app is looked for on a Mac")
	}
	for _, n := range []string{"T3 Code (Nightly).app", "T3 Code (Beta).app"} {
		home := syncHome(t)
		if t3App(home) {
			t.Skipf("T3 Code installed in this machine's /Applications")
		}
		must := os.MkdirAll(filepath.Join(home, "Applications", n, "Contents"), 0o755)
		if must != nil {
			t.Fatal(must)
		}
		if !t3App(home) || !t3code(home).Detected() {
			t.Errorf("%s not found", n)
		}
	}
}
