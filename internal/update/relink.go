package update

import (
	"os"
	"path/filepath"
	"runtime"

	"github.com/yetone/magpie/internal/appdir"
)

// Starting a copied CLI to check its version can migrate the user's settings.
func CopiedCLI() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	bin := appdir.Getenv("MAGPIE_BIN_DIR")
	if bin == "" {
		home := os.Getenv("HOME")
		if home == "" {
			return ""
		}
		bin = filepath.Join(home, ".local", "bin")
	}
	cli := filepath.Join(bin, "megapie")
	st, err := os.Lstat(cli)
	if err != nil || !st.Mode().IsRegular() {
		return "" // absent, the installer's link, or nothing to point at
	}
	return cli
}
