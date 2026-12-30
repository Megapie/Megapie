package update

import (
	"context"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"time"

	"github.com/yetone/magpie/internal/proc"
)

const retiredName = ".megapie-old"

func retiredDir(bundle string) string {
	return filepath.Join(filepath.Dir(bundle), retiredName)
}

// RemoveRetired clears unused app bundles left by earlier installations.
func RemoveRetired(bundle string) {
	for _, p := range unusedRetired(bundle) {
		if err := os.RemoveAll(p); err != nil && !errors.Is(err, os.ErrPermission) {
			log.Println("update: the app an update replaced is kept:", err)
		}
	}
	os.Remove(retiredDir(bundle)) // only when empty
}

// unusedRetired is the copies in bundle's retiredDir no process runs from.
func unusedRetired(bundle string) []string {
	if runtime.GOOS != "darwin" || bundle == "" {
		return nil
	}
	entries, err := os.ReadDir(retiredDir(bundle))
	if err != nil {
		return nil
	}
	var unused []string
	for _, e := range entries {
		if !e.IsDir() { // a link is never followed to what it names
			continue
		}
		p := filepath.Join(retiredDir(bundle), e.Name())
		if !runFrom(p) {
			unused = append(unused, p)
		}
	}
	return unused
}

// runFrom says whether a process may be running a program in app's
// Contents/MacOS: true unless lsof, asked about each of them, finds none
// open. The process table holds the path a program was started at, which
// the move aside doesn't change, so it is asked by the file itself.
var runFrom = func(app string) bool {
	dir := filepath.Join(app, "Contents", "MacOS")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false // nothing to run: a copy cut short
	}
	if err != nil {
		return true
	}
	args := []string{"-F", "p", "--"}
	for _, e := range entries {
		if e.Type().IsRegular() {
			args = append(args, filepath.Join(dir, e.Name()))
		}
	}
	if len(args) == 3 {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := proc.Ask(ctx, "/usr/sbin/lsof", args...)
	// lsof exits 1, saying nothing, when no process has any of them open;
	// anything else (one found, a time out, a warning) keeps the copy
	var exit *exec.ExitError
	return ctx.Err() != nil || !errors.As(err, &exit) || exit.ExitCode() != 1 || len(out) != 0
}
