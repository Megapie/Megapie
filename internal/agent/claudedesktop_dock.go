package agent

import (
	"context"
	_ "embed"
	"fmt"
	"log"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/desktopiso"
	"github.com/yetone/magpie/internal/proc"
)

//go:embed claudedesktop_dock.js
var desktopDockScript string

var desktopDockMu sync.Mutex

var desktopDock = func(path string, pin bool) error {
	if runtime.GOOS != "darwin" || testing.Testing() {
		return nil
	}
	action := "remove"
	if pin {
		action = "pin"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := proc.CommandContext(ctx, "/usr/bin/osascript", "-l", "JavaScript", "-", action, path, desktopiso.Name, desktopiso.BundleID, claudeDesktopApp.id)
	cmd.Stdin = strings.NewReader(desktopDockScript)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func updateDesktopDock(path string, pin bool) {
	if path == "" {
		return
	}
	desktopDockMu.Lock()
	defer desktopDockMu.Unlock()
	if err := desktopDock(path, pin); err != nil {
		log.Printf("Claude MegaPie Dock (pin=%t): %v", pin, err)
	}
}
