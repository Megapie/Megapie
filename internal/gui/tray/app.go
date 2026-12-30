//go:build !nogui

package tray

import (
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/yetone/magpie/internal/applog"
	"github.com/yetone/magpie/internal/autostart"
	"github.com/yetone/magpie/internal/ccswitchlink"
	"github.com/yetone/magpie/internal/compositor"
	"github.com/yetone/magpie/internal/gui"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/shortcut"
	"github.com/yetone/magpie/internal/update"
)

//go:embed tray.png
var trayIcon []byte // black glyph, tinted by the macOS menu bar

// trayFlap is the bird beating its wing and flicking its tail, played on
// the tray icon when it is clicked (build/icon/gen.go tray-flap).
//
//go:embed trayflap/*.png
var trayFlap embed.FS

// trayLoop is the bird's wingbeat, looped while requests are in flight
// (traybusy.go; build/icon/gen.go tray-loop).
//
//go:embed trayloop/*.png
var trayLoop embed.FS

// winTrayIcon is the tile for Windows' tray, at each size it asks for
// (build/icon/gen.go win-ico): filling its square as the icons beside it
// do, where the Mac's tile with its clear margin looked a size smaller.
//
//go:embed icon-windows.ico
var winTrayIcon []byte

// OpenPanel has Run open the quick panel once it starts, as `magpie panel`
// does. A second `magpie panel` toggles it in the running one.
var OpenPanel bool

// OpenUninstall asks for confirmation in the panel
// (Windows' Installed apps, shortcut.UninstallArgs).
var OpenUninstall bool

// OpenView is the view the browser opens on, as `magpie gui settings` asks:
// a restart to update comes back where it was asked for.
var OpenView string

// PlainOpen: magpie was opened with no arguments, as the Finder, the Dock,
// the Start menu, a desktop entry or another app's updater opens it, not
// by `magpie gui` (magpie's own restart with its window up), at login
// (`magpie tray`) or for a view. Such an open launches the browser unless
// Open browser on startup is Off (plainOpenInTray).
var PlainOpen bool

// plainOpenInTray says whether this start, asked to show the window,
// shows the tray icon alone instead: a plain open with Settings › General
// › Advanced › Open browser on startup Off (settings.OpenInTray;
// Alex on Discord, whose updater opens magpie again after each update).
func plainOpenInTray(showMain, plain bool, s settings.Settings) bool {
	return showMain && plain && s.OpenInTray && OpenView == "" && !OpenUninstall
}

var Started func()

type host struct {
	tray                       *mygo.Tray
	panel                      *mygo.Window
	tab, period, metric, split int
	placer                     compositor.Panel
	lastClick                  time.Time
	browserLink                func(string) (string, error)
	query                      string
	ready                      chan struct{}
	quitAt                     atomic.Int64

	flapping, birdActive atomic.Bool
	birdBeat             atomic.Pointer[[]byte]
	birdMu, busyMu       sync.Mutex
	busyStop, busyDone   chan struct{}
}

func newHost() *host {
	h := &host{ready: make(chan struct{})}
	h.placer.Title = "MegaPie panel"
	h.placer.Hide = h.HidePanel
	h.placer.Visible = func() bool {
		var open bool
		mygo.RunOnMain(func() { open = h.panel != nil })
		return open
	}
	if t := os.Getenv("MAGPIE_THEME"); t == "dark" || t == "light" {
		h.query = "&theme=" + t
	}
	return h
}

func (h *host) HidePanel() {
	mygo.RunOnMain(func() {
		if h.panel != nil {
			h.panel.Close()
		}
	})
}

func (h *host) ShowMain(view string) {
	if view == gui.UninstallView {
		go h.askUninstall()
		return
	}
	h.openBrowser(gui.MainURL(view, h.query))
}

func (h *host) openBrowser(path string) {
	h.HidePanel()
	go func() {
		link, err := h.browserLink(path)
		if err == nil {
			err = proc.OpenBrowser(link)
		}
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			// A launcher error can include the sign-in link.
			msg := word("Couldn't open MegaPie in the browser")
			log.Print(msg)
			mygo.Dialog.Error("MegaPie", msg)
		}
	}()
}

func (h *host) Quit()                          { mygo.App.Quit() }
func (h *host) OpenURL(link string) error      { return proc.OpenBrowser(link) }
func (h *host) OpenFolder(path string) error   { return mygo.Shell.OpenPath(path) }
func (h *host) RevealFolder(path string) error { return mygo.Shell.RevealItem(path) }
func (h *host) Copy(text string) bool {
	mygo.Clipboard.WriteText(text)
	return mygo.Clipboard.ReadText() == text
}
func (h *host) ChooseFolder(title string) (string, error) {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Title: title, Directory: true, CreateDirectories: true})
	if len(paths) == 0 {
		return "", err
	}
	return paths[0], err
}
func (h *host) SetTextSize(int) { h.HidePanel() }

func word(key string, args ...any) string {
	return gui.TrayText(gui.TrayLanguage(settings.Shared().Lang), key, args...)
}

func (h *host) openLink(link string) {
	if ccswitchlink.Is(link) {
		go func() {
			if err := ccswitchlink.Forward(link); err != nil {
				log.Println("ccswitch:// link:", err)
			}
		}()
		return
	}
	if u := gui.ImportLink([]string{link}); u != "" {
		if view := gui.ImportView(u); view != "" {
			h.ShowMain(view)
		}
	}
}

func (h *host) second(args []string, _ string) {
	link := gui.ImportLink(args)
	switch {
	case link != "":
		h.openLink(link)
	case slices.Equal(args, []string{"tray"}):
	case slices.Equal(args, []string{"panel"}):
		h.togglePanel("")
	case slices.Equal(args, shortcut.UninstallArgs):
		h.ShowMain(gui.UninstallView)
	case len(args) == 2 && (args[0] == "gui" || args[0] == "app"):
		h.ShowMain(gui.ArgView(args[1]))
	default:
		h.ShowMain("")
	}
}

func Run(version string, showMain bool, link string) error {
	if ok, err := gui.PrepareDesktop(version); ok {
		return err
	}
	askInstallFolder()
	if from, to := update.Settle(); to != "" {
		err := update.Forward(from, to)
		if err == nil {
			if err := autostart.Repoint(from, to); err != nil {
				log.Println("open at login:", err)
			}
			return nil
		}
		log.Println("install:", err)
	}
	// A restart to update on a Mac or Linux started this one beside the
	// magpie before, which hands it the gateway (handover.go).
	before := gui.TakeOverDesktop()
	// After an update off the Mac, the old process starts this one and then
	// quits; let it go before looking for the gateway.
	update.AwaitPredecessor()
	// installed from a download just now: what magpie left beside it goes
	update.Settled()
	// the Mac's second launch hands over to the magpie already running
	if gui.RunningAlready(showMain || OpenPanel, link) {
		return nil
	}
	if runtime.GOOS != "darwin" {
		// Multiple configs on one computer run independently.
		digest := sha256.Sum256([]byte(settings.Dir()))
		mygo.App.SetName(fmt.Sprintf("MegaPie-%x", digest[:6]))
		if !mygo.App.RequestSingleInstanceLock() {
			return nil
		}
	}
	mygo.App.SetName("MegaPie")
	mygo.App.SetMenu(nil)
	mygo.App.SetVersion(version)
	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	h := newHost()
	pages := gui.StartDesktop(h)
	defer gui.StopServing()
	var err error
	h.browserLink, err = pages.StartBrowser()
	if err != nil {
		return fmt.Errorf("MegaPie Web: %w", err)
	}
	mygo.App.OnWindowAllClosed(func() {}) // Closing a flyout leaves the tray running.
	mygo.App.OnSecondInstance(h.second)
	mygo.App.OnActivate(func(bool) { go dockFlap(); h.ShowMain("") })
	mygo.App.OnOpenURL(h.openLink)
	mygo.App.OnQuit(func() {
		applog.Quitting()
		defer applog.Ended("quit")
		gui.ShutdownDesktop()
	})
	var startErr error
	mygo.App.WhenReady(func() {
		if startErr = h.startTray(version); startErr != nil {
			mygo.App.Quit()
			return
		}
		applog.Running()
		if Started != nil {
			Started()
		}
		if before != 0 {
			go gui.ClearPrevious(before)
		}
		go setupLaunch()
		if link != "" {
			h.openLink(link)
		} else if OpenUninstall {
			h.ShowMain(gui.UninstallView)
		} else if OpenPanel {
			h.togglePanel("")
		} else if showMain && !plainOpenInTray(showMain, PlainOpen, settings.Shared()) {
			h.ShowMain(gui.ArgView(OpenView))
		}
	})
	if err := mygo.App.Run(); err != nil {
		return err
	}
	return startErr
}

func setupLaunch() {
	if err := registerScheme(); err != nil {
		log.Println("megapie:// links:", err)
	}
	shortcut.Ensure()
	if err := autostart.Refresh(); err != nil {
		log.Println("open at login:", err)
	}
}

func (h *host) pause() {
	go func() {
		if r := gui.SetGatewayPaused(!gui.GatewayPaused()); r.Error != "" || r.Fix != nil {
			log.Printf("gateway pause: %s %s", r.Agent, r.Error)
			h.ShowMain("settings")
		}
	}()
}

func (h *host) menu(version string) *mygo.Menu {
	labels := gui.TrayMenuLabels(gui.TrayLanguage(settings.Shared().Lang), version, "", gui.GatewayPaused())
	item := func(title string, run func()) *mygo.MenuItem {
		return &mygo.MenuItem{Label: title, Click: func(*mygo.MenuItem, *mygo.Window) { run() }}
	}
	return mygo.NewMenu([]*mygo.MenuItem{
		item(labels.Open, func() { h.ShowMain("") }),
		item(word("Quick panel"), func() { h.togglePanel("") }),
		item(labels.Pause, h.pause),
		mygo.Separator(),
		{Label: labels.Version, Disabled: true},
		item(labels.Restart, func() { go gui.RestartDesktop(h.Quit) }),
		mygo.Separator(),
		item(labels.Quit, func() { go h.AskQuit() }),
	})
}

func (h *host) startTray(version string) error {
	icon, template := trayIconFor(runtime.GOOS, false)
	var err error
	h.tray, err = mygo.NewTray(mygo.TrayOptions{ID: "megapie", Icon: trayPNG(icon), IconIsTemplate: template, ToolTip: "MegaPie"})
	if err != nil {
		return fmt.Errorf("tray: %w", err)
	}
	h.tray.SetVisible(true)
	h.tray.OnClick(func() { h.click("") })
	updateMenu := func() {
		if runtime.GOOS == "linux" {
			h.tray.SetMenu(h.menu(version))
		}
	}
	updateMenu()
	if runtime.GOOS != "linux" {
		h.tray.OnRightClick(func() {
			h.HidePanel()
			h.tray.SetMenu(h.menu(version))
			defer h.tray.SetMenu(nil)
			h.tray.PopUpMenu()
		})
	}
	trayOwnClicks()
	refresh := h.watchTrayUsage()
	unobserve := gui.ObserveTray(gui.TrayEvents{
		Menu: updateMenu, Fonts: h.HidePanel, Activity: func() { go h.followTrayBusy() }, Usage: refresh,
		HandedOver: func() { h.HidePanel(); h.tray.SetVisible(false) },
	})
	mygo.App.OnWillQuit(func(*mygo.QuitEvent) { unobserve(); h.tray.Destroy() })
	close(h.ready)
	go h.followTrayBusy()
	h.watchAlerts()
	return nil
}

func (h *host) click(card string) {
	if cmdClick() {
		return
	}
	if runtime.GOOS == "darwin" {
		go h.flap()
	}
	now := time.Now()
	double := trayDoubleClicks(runtime.GOOS) && now.Sub(h.lastClick) < 500*time.Millisecond
	h.lastClick = now
	if settings.Shared().Tray == "window" || double {
		if card != "" {
			h.ShowMain(gui.QuotaView(card))
		} else {
			h.ShowMain("")
		}
		return
	}
	h.togglePanel(card)
}

// flap plays trayFlap on the tray icon, a frame every 30ms as they were
// drawn — the .9s of the header logo's flap — and ends on the bird at
// rest: still, or beating or held while requests are in flight
// (restFrame).
func (h *host) flap() {
	if !h.flapping.CompareAndSwap(false, true) {
		return
	}
	names, _ := fs.Glob(trayFlap, "trayflap/*.png")
	for _, n := range names {
		b, err := trayFlap.ReadFile(n)
		if err != nil {
			break
		}
		h.setBird(b)
		time.Sleep(30 * time.Millisecond)
	}
	// let go first, then read the pose: one changed meanwhile either saw
	// the flap over and set itself, or is read here
	h.flapping.Store(false)
	h.birdMu.Lock()
	defer h.birdMu.Unlock()
	h.setBird(h.restFrame())
}

func (h *host) setBird(b []byte) {
	mygo.RunOnMain(func() {
		if !trayImageFrame(b) {
			if err := h.tray.SetIcon(b, true); err != nil {
				log.Print(err)
			}
		}
	})
}
