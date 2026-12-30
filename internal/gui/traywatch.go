package gui

import (
	"context"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/egress"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

type TrayReading struct {
	Cells            []TrayCell
	Label, Tip       string
	NoNumber, NoBird bool
	Served           bool // an account in use changed
}

// WatchTrayUsage keeps the tray's cards up to date, and magpie's name over
// today's total in the tooltip while there are none (trayIdleTip).
func WatchTrayUsage(ready <-chan struct{}, show func(TrayReading)) (refresh, wakeNow func()) {
	lifetime := backend.Context()
	done := lifetime.Done()
	wake := make(chan struct{}, 1)
	woken := func() {
		select {
		case wake <- struct{}{}:
		default:
		}
	}
	var mu sync.Mutex
	paint := func(s settings.Settings, lang string, cards []provider.SubscriptionQuota, served bool) string {
		mu.Lock()
		defer mu.Unlock()
		if lifetime.Err() != nil {
			return ""
		}
		cells, label, tip := trayDisplay(s, lang, cards)
		show(TrayReading{Cells: cells, Label: label, Tip: tip, NoNumber: s.TrayNoNumber, NoBird: s.TrayNoBird, Served: served})
		return label
	}
	// a card ticked or unticked in Settings, or another of its choices:
	// drawn at once from the last reading (trayPickedNow), then read again
	refresh = func() {
		go func() {
			select {
			case <-ready:
			case <-done:
				return
			}
			s := settings.Load()
			lang := TrayLanguage(s.Lang)
			if cards, ok := trayPickedNow(lang, s.TrayUsages); ok {
				paint(s, lang, cards, false)
			}
		}()
		woken()
	}
	// a card read while stale is refreshed behind it: read it again once
	// that lands, not a tick later, so the menu bar says what the panel does
	provider.OnSubscriptionUsage(woken)
	// another account answering, or the agent switched to another: a card
	// following the account in use reads it (#1516), paced (trayServedWait)
	moved := make(chan struct{}, 1)
	provider.OnServedMoved(func() {
		select {
		case moved <- struct{}{}:
		default:
		}
	})
	// the Claude accounts' way out moved into, or out of, a region
	// Anthropic doesn't list: the tooltip says so at once
	egress.OnChange(woken)
	go func() {
		select {
		case <-ready:
		case <-done:
			return
		} // the tray is made once the app runs
		served := false // woken by another account answering
		waiting := true // no figure yet: the vendors read as ever
		for lifetime.Err() == nil {
			ran := time.Now()
			ctx, cancel := context.WithTimeout(lifetime, 15*time.Second)
			if !waiting {
				// read on its interval, reusing recent readings
				// (provider.ReadEvery)
				ctx = provider.ReadEvery(ctx, trayRefreshInterval)
			}
			// the accounts shown are read first, and the rest wake it again
			trayReadCards(provider.InParts(ctx), settings.Load().TrayUsages)
			cancel()
			if lifetime.Err() != nil {
				return
			}
			// what is ticked now, a tick made during the read too (a card
			// ticked then is read again on the wake the tick left)
			s := settings.Load()
			// in magpie's language, as the tray menu is (yi_time)
			lang := TrayLanguage(s.Lang)
			cards, _ := trayPickedNow(lang, s.TrayUsages)
			label := paint(s, lang, cards, served)
			// the first answer can take a while; look again soon after it
			next := trayRefreshInterval
			if waiting = label == "" && len(s.TrayUsages) > 0; waiting {
				next = 20 * time.Second
			}
			served = false
			timer := time.After(next)
		wait:
			select {
			case <-wake:
			case <-timer:
			case <-moved:
				run, pause := trayServedWait(s.TrayUsages, time.Since(ran))
				if !run {
					goto wait
				}
				select {
				case <-time.After(pause):
				case <-done:
					return
				}
				served = true
			case <-done:
				// handed the gateway to the new version, whose icon
				// shows the usage now: this one's is hidden (#4938)
				return
			}
		}
	}()
	return refresh, woken
}
