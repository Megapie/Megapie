//go:build !nogui

package tray

import (
	"fmt"
	"log"
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/yetone/magpie/internal/gui"
)

func (h *host) watchTrayUsage() func() {
	paint := &trayPaint{h: h}
	refresh, wake := gui.WatchTrayUsage(h.ready, func(r gui.TrayReading) {
		mygo.RunOnMain(func() { paint.put(r) })
	})
	h.tray.OnAppearanceChange(func() {
		if runtime.GOOS == "linux" {
			h.setIcon(linuxTrayIcon(!h.tray.Dark()))
		}
		wake()
	})
	onTrayCellClick = func(id string) { go mygo.RunOnMain(func() { h.click(id) }) }
	return refresh
}

// trayPaint puts the cards up beside the tray icon: from the loop after
// a read, and from a tick in Settings at once, one at a time.
type trayPaint struct {
	h               *host
	shown, drawnAs  string // what was last set; the cells last put up
	drawn, numbered bool
}

func (p *trayPaint) put(reading gui.TrayReading) {
	h := p.h
	cells, label, tip := reading.Cells, reading.Label, reading.Tip
	fig, figKey := trayIconFigure(runtime.GOOS, reading.NoNumber, cells), ""
	if fig != "" {
		figKey = fmt.Sprint(fig, "@", trayIconSize(), h.tray.Dark())
	}
	if runtime.GOOS != "darwin" {
		cells = nil
	} else if label != "" {
		// the menu bar sets the text hard against the icon
		label = " " + label
	}
	// what is shown, to set it again only when it changes
	now := label + "\x00" + tip + "\x00" + figKey
	for _, c := range cells {
		now += "\x00" + c.Letter + strings.Join(c.Rows, "\x01")
		if c.Plain {
			now += "\x02"
		}
	}
	if now != p.shown {
		p.shown = now
		// the Mac's cells as an image, the text where it can't be
		if len(cells) > 0 {
			h.tray.SetTitle("")
		} else {
			if p.drawn {
				p.drawn = false
				trayImageHide()
				h.setBird(h.restFrame())
			}
			h.tray.SetTitle(label)
		}
		if runtime.GOOS == "windows" {
			p.numbered = h.setTrayNumber(fig, p.numbered)
		}
		h.tray.SetToolTip(tip)
	}
	// Reapply even unchanged cells: a system menu-bar rebuild can
	// replace the composed image with the plain bird icon. Not for
	// another account answering, which wakes it many times a
	// second when nothing shown has changed (trayServedGap).
	if len(cells) > 0 && (!reading.Served || now != p.drawnAs) {
		p.drawnAs = now
		bird := h.restFrame() // held while requests are in flight
		if reading.NoBird {
			bird = nil // the cards alone
		}
		if trayImageShow(cells, bird) {
			p.drawn = true
		} else {
			h.tray.SetTitle(label)
			p.shown, p.drawnAs = "", "" // and try again next time
		}
	}
}

// setTrayNumber makes Windows' tray icon fig (trayNumberIcon), or the
// app's icon again when there is none and it was one (numbered); it says
// whether the icon is a figure now. Windows uses one icon for a dark and a
// light taskbar alike, so it is drawn again when the taskbar's changes.
func (h *host) setTrayNumber(fig string, numbered bool) bool {
	if fig != "" {
		if icon := trayNumberIcon(fig, trayIconSize(), h.tray.Dark()); icon != nil {
			h.setIcon(icon)
			return true
		}
	}
	if numbered {
		h.setIcon(trayPNG(winTrayIcon))
	}
	return false
}

func (h *host) setIcon(png []byte) {
	if err := h.tray.SetIcon(png, false); err != nil {
		log.Print(err)
	}
}
