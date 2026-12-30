// Package compositor places the tray's quick panel on Linux desktops whose
// Wayland compositor lets no window place itself: Hyprland, niri and
// Umbriel. The app knows only Panel; what each compositor is asked, and
// how, stays in here.
package compositor

import (
	"log"
	"sync"
)

// Panel is the app's quick panel, as the compositor it runs under is asked
// to place it. On any other desktop every method does nothing.
type Panel struct {
	Title   string      // the window's, which no other window of magpie's has
	Visible func() bool // whether it is open; called off the main thread
	Hide    func()      // closes it; called off the main thread

	clicks, niriWatch, umbrielWatch sync.Once

	niri    niriPanel
	umbriel umbrielPanel
}

// Here is whether magpie runs under a compositor Panel places for.
func (p *Panel) Here() bool { return hyprland() || niri() || umbriel() }

// ClosesByHand is whether the app must close the open panel itself when
// its icon is clicked: Hyprland tells it of no focus lost to close on
// (see reportClicks).
func (p *Panel) ClosesByHand() bool { return hyprland() }

// Open readies the panel, about to open width wide by a click at clickX
// across the tray's bar, nil when no click opened it. room is how tall it
// may grow, ok whether the compositor said.
func (p *Panel) Open(width int, clickX *int) (room int, ok bool) {
	switch {
	case hyprland():
		return p.openHypr(width)
	case niri():
		p.niriWatch.Do(func() { go p.niri.Watch(p.Title) })
		p.niri.Opening(clickX)
	case umbriel():
		p.umbrielWatch.Do(func() { go p.umbriel.Watch(p.Title) })
		p.umbriel.Opening(clickX)
	}
	return 0, false
}

func (p *Panel) openHypr(width int) (room int, ok bool) {
	mon, x, y, room, ok := cursorSpot(width)
	if !ok {
		return 0, false
	}
	if err := placePanel(p.Title, mon, x, y); err != nil {
		log.Println("hyprland:", err)
		return 0, false
	}
	p.clicks.Do(func() {
		go watchClicks(func() {
			switch {
			case !p.Visible(): // Escape closed it
				stopClicks()
			case clickedOutside(p.Title):
				p.Hide()
			}
		})
	})
	if err := reportClicks(); err != nil {
		log.Println("hyprland:", err)
	}
	return room, true
}

// Closed says the panel has closed.
func (p *Panel) Closed() {
	if hyprland() {
		go stopClicks()
	}
}
