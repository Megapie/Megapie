//go:build !nogui

package tray

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/magpie/internal/gui"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

const (
	routingTab = iota
	allowancesTab
	usageTab
	tabCount
)

var periods = [...]usage.Period{usage.Today, usage.Week, usage.Month, usage.All}

func (h *host) togglePanel(card string) {
	if h.panel != nil {
		h.panel.Close()
		return
	}
	if p, ok := gui.TrayTotalPeriod(card); ok {
		h.tab, h.period = usageTab, slices.Index(periods[:], p)
	} else if card != "" {
		h.tab = allowancesTab
	} else {
		h.tab = routingTab
	}
	prefs := settings.Shared()
	zoom := max(100, prefs.TextSize)
	width, height := panelFrame(panelMax, zoomOf(zoom), 0)
	if room, ok := h.placer.Open(width, nil); ok && room > 0 {
		height = min(room, height)
	}
	w := mygo.NewFlyout(mygo.FlyoutOptions{
		Tray: h.tray, Placement: mygo.PlacementBottom, Gap: 5,
		Width: width, Height: height, Shadow: true, Focusable: true, Popover: true, Hidden: true,
		FitContent: true, MinWidth: width, MaxWidth: width, MinHeight: min(height, zoomed(panelMin, zoomOf(zoom))), MaxHeight: height,
		Content: ui.View(func() { h.panelView(card, prefs.Theme, zoom) }),
	})
	h.panel = w
	w.OnClosed(func() {
		h.panel = nil
		h.placer.Closed()
	})
	w.SetTitle(h.placer.Title)
	w.Show()
}

func ink(light, dark string) s.Color { return s.LightDark(s.Hex(light), s.Hex(dark)) }

var (
	paper   = ink("#f3f3f6", "#1a1b1f")
	face    = ink("#ffffff", "#25262c")
	soft    = ink("#f8f8fa", "#212227")
	fg      = ink("#1c1c21", "#ededf1")
	detail  = ink("#4b4b53", "#b9b9c1")
	muted   = ink("#68686f", "#9c9ca6")
	rule    = ink("#e4e4e7", "#313238")
	rail    = ink("#ebebeb", "#36373e")
	accent  = ink("#4f46e5", "#a5b4fc")
	good    = ink("#189a58", "#6fd99b")
	warn    = ink("#b45309", "#f2b544")
	bad     = ink("#c13232", "#f28b82")
	center  = s.Of(s.Align(s.Center), s.Justify(s.Center))
	stretch = s.Of(s.Grow(1), s.Basis(0), s.MinWidth(0))
	one     = s.Of(s.MaxLines(1), s.MinWidth(0))
	tile    = s.Of(s.Background(face), s.Radius(11), s.Shadow(s.BoxShadow{Spread: 1, Color: rule}, s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, .04)}))
	hover   = s.Of(s.Cursor(s.CursorPointer), s.Hover(s.Background(soft)), s.Pressed(s.Background(rail)))
	active  = s.Of(s.Background(ink("#ffffff", "#4d4e53")), s.Shadow(s.BoxShadow{Spread: 1, Color: ink("#e2e2e7", "#34353a")}, s.BoxShadow{Y: 1, Blur: 2, Color: s.RGBA(0, 0, 0, .12)}))
)

func glyph(size int, path string) *ui.SVG {
	return ui.MustParseSVG([]byte(fmt.Sprintf(`<svg viewBox="0 0 %d %d" fill="none" stroke="currentColor" stroke-width="%.2f" stroke-linecap="round" stroke-linejoin="round"><path d="%s"/></svg>`, size, size, max(1.5, float64(size)/12), path)))
}

var (
	checkIcon    = glyph(16, "M2.5 8.5l3.5 3.5 7.5-8")
	refreshIcon  = glyph(16, "M13.5 8a5.5 5.5 0 1 1-1.6-3.9M13.5 2v3h-3")
	openIcon     = glyph(16, "M6 3H3.5A1.5 1.5 0 0 0 2 4.5v8A1.5 1.5 0 0 0 3.5 14h8a1.5 1.5 0 0 0 1.5-1.5V10M9 2h5v5M14 2 8 8")
	settingsIcon = glyph(24, "M12.22 2h-.44a2 2 0 0 0-2 2v.18a2 2 0 0 1-1 1.73l-.43.25a2 2 0 0 1-2 0l-.15-.08a2 2 0 0 0-2.73.73l-.22.38a2 2 0 0 0 .73 2.73l.15.1a2 2 0 0 1 1 1.72v.51a2 2 0 0 1-1 1.74l-.15.09a2 2 0 0 0-.73 2.73l.22.38a2 2 0 0 0 2.73.73l.15-.08a2 2 0 0 1 2 0l.43.25a2 2 0 0 1 1 1.73V20a2 2 0 0 0 2 2h.44a2 2 0 0 0 2-2v-.18a2 2 0 0 1 1-1.73l.43-.25a2 2 0 0 1 2 0l.15.08a2 2 0 0 0 2.73-.73l.22-.39a2 2 0 0 0-.73-2.73l-.15-.08a2 2 0 0 1-1-1.74v-.5a2 2 0 0 1 1-1.74l.15-.09a2 2 0 0 0 .73-2.73l-.22-.38a2 2 0 0 0-2.73-.73l-.15.08a2 2 0 0 1-2 0l-.43-.25a2 2 0 0 1-1-1.73V4a2 2 0 0 0-2-2zM12 9a3 3 0 1 1 0 6a3 3 0 1 1 0-6z")
	genericIcon  = glyph(20, "M10 2l7 4v8l-7 4-7-4V6zM3 6l7 4 7-4M10 10v8")
	downIcon     = glyph(16, "M5 6l3 3 3-3")
)

type panel struct {
	*host
	tab, period, metric, split *ui.Signal[int]
	reload                     [tabCount]func()
	refresh                    [tabCount]*ui.Signal[refreshState]
	age                        *ui.Signal[string]
	icons                      map[string]ui.ImageSource
	code                       string
	still                      bool
}

func (p *panel) icon(name string, size float32) {
	if name == "" {
		ui.Box().Style(s.Size(size))
		return
	}
	src := p.icons[name]
	if src == nil {
		data, mono := gui.TrayIconFile(name)
		if len(data) > 0 {
			if bytes.HasPrefix(data, []byte("\x89PNG")) {
				if bm, err := ui.DecodeBitmap(data); err == nil {
					src = bm
				}
			} else {
				if mono {
					data = bytes.Replace(data, []byte("<svg "), []byte(`<svg fill="currentColor" `), 1)
				}
				if svg, err := ui.ParseSVG(data); err == nil {
					src = svg
				}
			}
		}
		if src == nil {
			src = genericIcon
		}
		p.icons[name] = src
	}
	if svg, ok := src.(*ui.SVG); ok && !strings.HasSuffix(name, "-color") && !strings.HasPrefix(name, "file:") {
		ui.Icon(svg).Style(s.Size(size), s.TextColor(fg), s.NoShrink(true))
	} else {
		ui.Image(func() ui.ImageSource { return src }).Style(s.Size(size), s.NoShrink(true))
	}
}

func button(label string, click func()) ui.Element {
	return ui.Row().Style(center, hover, s.Radius(6)).Role(ui.RoleButton).Focusable().Label(label).OnClick(click)
}

func link(key string, click func()) {
	label := word(key)
	button(label, click).Style(s.Height(23), s.PaddingX(7)).Children(func() { ui.Text(label).Style(s.FontSize(12), s.TextColor(muted), one) })
}

func iconButton(key string, icon *ui.SVG, click func()) {
	label := word(key)
	button(label, click).Tooltip(label).Style(s.Size(26)).Children(func() { ui.Icon(icon).Style(s.Size(14), s.TextColor(muted)) })
}

type refreshState struct {
	busy, failed  bool
	card, message string
}

func refreshing(card string) refreshState {
	return refreshState{busy: true, card: card, message: word("Refreshing…")}
}

func (p *panel) refreshButton(label, card string, click func(), show func() bool) {
	state := func() refreshState {
		if card != "" {
			return p.refresh[allowancesTab].Get()
		}
		return p.refresh[p.tab.Get()].Get()
	}
	busy := func() bool { return state().busy }
	active := func() bool { return card == "" || state().card == card }
	btn := button(label, click).Tooltip(label).Disabled(busy).DimDisabled(false).Busy(func() bool { return busy() && active() })
	size := 14
	if show == nil {
		btn.KeyShortcuts(ui.Cmd, ui.KeyR).Tooltip(label + "  " + ui.ShortcutText(ui.Cmd, ui.KeyR)).Style(s.Size(26))
	} else {
		size = 12
		btn.Style(s.Size(18), s.NoShrink(true), s.Opacity(func() float32 {
			if show() || active() {
				return 1
			}
			return 0
		}), s.FocusVisible(s.Opacity(1)))
	}
	btn.Children(func() {
		ui.Dynamic(func() {
			r := state()
			switch {
			case active() && r.busy:
				ui.Spinner().Label(word("Refreshing…")).Style(s.Size(size+2), s.TextColor(accent))
			case active() && r.failed:
				ui.Icon(refreshIcon).Style(s.Size(size), s.TextColor(warn))
			case active() && r.message != "":
				ui.Icon(checkIcon).Style(s.Size(size), s.TextColor(good))
			default:
				ui.Icon(refreshIcon).Style(s.Size(size), s.TextColor(muted))
			}
		})
	})
}

func (p *panel) refreshNote() {
	tab := p.tab.Get()
	r := p.refresh[tab].Get()
	text, color := r.message, muted
	switch {
	case r.busy:
		color = accent
	case r.failed:
		color = warn
	case text != "":
		color = good
	case tab == allowancesTab:
		text = p.age.Get()
	}
	if text != "" {
		ui.Text(text).Style(s.FontSize(12), s.TextColor(color), one).Tooltip(text)
	}
}

func (p *panel) tabs() {
	tabs := ui.TabsBase(p.tab)
	tabs.List.Style(s.Height(26), s.MarginX(11.5)).Children(func() {
		thumb := ui.Box().PassThrough(true).Style(s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(s.Percent(100.0/tabCount)), s.Height(s.Fill), s.PaddingX(1), s.Dynamic(func() s.Attr {
			return s.TranslatePercent(float32(p.tab.Get())*100, 0)
		}))
		if !p.still {
			thumb.Style(ui.Animate(&ui.Transition{Pose: true, Animation: ui.Animation{Duration: 170 * time.Millisecond}}))
		}
		thumb.Children(func() { ui.Box().Style(active, s.Background(face), s.Radius(7), s.Grow(1)) })
		for i, key := range [...]string{"Routing", "Allowances", "Usage"} {
			label := word(key)
			shortcut := ui.Key1 + ui.Key(i)
			tab := tabs.Tab().Label(label).KeyShortcuts(ui.Cmd, shortcut).Style(stretch, center, s.Height(s.Fill), s.Radius(7), s.Cursor(s.CursorPointer), s.TextColor(muted),
				s.Hover(s.Background(rail)), s.Checked(s.Background(s.Transparent), s.FontWeight(s.Semibold), s.TextColor(fg)))
			tab.Children(func() { ui.Text(label).Style(one, s.FontSize(12)) })
			ui.Shortcut(ui.Cmd, shortcut, func() {
				p.tab.Set(i)
				tab.Focus()
			})
		}
	})
}

func segments(choice *ui.Signal[int], height int, labels ...string) {
	parts := ui.SegmentedBase(choice)
	fs, pad := float32(11), 8
	if height == 25 {
		fs, pad = 11.5, 9
	}
	parts.Group.Style(s.Height(height), s.Padding(2), s.Radius(8), s.Background(ink("#ffffff", "#2e2f36"))).Children(func() {
		for _, key := range labels {
			label := word(key)
			parts.Segment().Label(label).Style(center, s.Height(s.Fill), s.PaddingX(pad), s.Radius(5), s.Cursor(s.CursorPointer), s.TextColor(muted),
				s.Hover(s.Background(rail)), s.Checked(active, s.TextColor(fg))).Children(func() {
				ui.Text(label).Style(one, s.FontSize(fs))
			})
		}
	})
}

func (h *host) panelView(card, theme string, zoom int) {
	c := ui.Current()
	c.SetZoom(float32(zoom) / 100)
	switch theme {
	case "dark":
		c.SetTheme(ui.DarkTheme())
	case "light":
		c.SetTheme(ui.LightTheme())
	}
	c.Root().Style(s.Background(paper))
	p := &panel{
		host: h, tab: ui.NewSignal(h.tab), period: ui.NewSignal(h.period),
		metric: ui.NewSignal(h.metric), split: ui.NewSignal(h.split),
		age: ui.NewSignal(""), icons: make(map[string]ui.ImageSource),
	}
	for tab := range p.refresh {
		state := ui.NewSignal(refreshState{})
		p.refresh[tab] = state
		ui.Watch(state.Get, func(r, _ refreshState) {
			if !r.busy && !r.failed && r.message != "" {
				ui.OnCleanup(c.After(2*time.Second, func() { state.Set(refreshState{}) }))
			}
		})
	}
	prefsNow := settings.Ref()
	p.still = prefsNow.ReduceMotion
	p.code = "monospace"
	if f := prefsNow.CodeFont; f != nil {
		p.code = f.Family
	}
	ui.Effect(func() {
		h.tab, h.period, h.metric, h.split = p.tab.Get(), p.period.Get(), p.metric.Get(), p.split.Get()
	})
	open := func() { h.ShowMain("") }
	prefs := func() { h.ShowMain("settings") }
	quit := func() { go h.AskQuit() }
	ui.Shortcut(ui.Cmd, ui.KeyComma, prefs)
	ui.Shortcut(ui.Cmd, ui.KeyQ, quit)
	height := ui.NewSignal(float32(0))
	root := ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(height), s.FontSize(12), s.FontWeight(s.Regular), s.TextColor(fg))
	if f := prefsNow.UIFont; f != nil {
		root.Style(s.Font(f.Family))
	}
	root.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Height(46), s.NoShrink(true), s.Padding(0, 10, 0, 14), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Cursor(s.CursorPointer)).OnClick(open).Children(func() {
				p.icon("magpie", 18)
				ui.Text("MegaPie").Style(s.FontSize(13), s.FontWeight(s.Semibold))
			})
			ui.Spacer()
			ui.Show(func() bool { return p.tab.Get() != routingTab }, func() {
				refresh := func() {
					tab := p.tab.Peek()
					if reload := p.reload[tab]; reload != nil && !p.refresh[tab].Peek().busy {
						reload()
					}
				}
				ui.Shortcut(ui.Cmd, ui.KeyR, refresh)
				p.refreshButton(word("Refresh"), "", refresh, nil)
			})
			iconButton("Open MegaPie", openIcon, open)
			iconButton("Settings", settingsIcon, prefs)
		})
		p.tabs()
		visited := ui.NewSignal([tabCount]bool{})
		ui.Watch(p.tab.Get, func(tab, _ int) {
			height.Set(root.LayoutBounds().H)
			seen := visited.Peek()
			seen[tab] = true
			visited.Set(seen)
		})
		for tab, draw := range [...]func(){p.routing, func() { p.allowances(card) }, p.stats} {
			ui.Show(func() bool { return visited.Get()[tab] }, func() {
				ui.ScrollView().Role(ui.RoleTabPanel).Hidden(func() bool { return p.tab.Get() != tab }).
					Style(s.Grow(1), s.MinHeight(0), s.Padding(11, 12, 12), s.Gap(8)).Children(draw)
			})
		}
		ui.Row().Style(s.Height(36), s.Padding(0, 8, 2, 14), s.BorderWidth(1, 0, 0, 0), s.BorderColor(rule), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			ui.Dynamic(p.refreshNote)
			ui.Spacer()
			link("Quit", quit)
		})
	})
}

func (p *panel) onTab(tab int, run func()) {
	ui.Watch(p.tab.Get, func(active, _ int) {
		if active == tab {
			run()
		}
	})
}

func whileVisible(every time.Duration, refresh func()) {
	c := ui.Current()
	var tick, stop func()
	tick = func() {
		stop = c.After(every, tick)
		refresh()
	}
	stop = c.After(every, tick)
	ui.OnCleanup(func() { stop() })
}

func placeholder(width int) {
	ui.Box().Style(s.Background(rail), s.Width(width), s.Height(8), s.Radius(4))
}

func panelBody(draw func()) {
	ui.Errored(func(err error, retry func()) {
		ui.Text(err.Error()).Style(s.TextColor(bad), s.FontSize(12))
		link("Retry", retry)
	}, func() {
		ui.Loading(func() {
			ui.Text(word("Loading…")).Style(s.TextColor(muted), s.Height(21), s.MarginLeft(4))
			for i := range 4 {
				ui.Column().Style(tile, s.Padding(20, 12), s.Gap(15)).Children(func() {
					placeholder(112 + i%2*42)
					placeholder(278)
					placeholder(220)
				})
			}
		}, func() { ui.Dynamic(draw) })
	})
}

func emptyPanel(title, reason string) {
	ui.Column().Style(s.Padding(22, 20), center, s.Gap(6)).Children(func() {
		ui.Text(word(title)).Style(s.FontSize(13), s.FontWeight(s.Semibold))
		ui.Text(word(reason)).Style(s.FontSize(12), s.TextColor(muted), s.TextAlign(s.Center))
	})
}

func compact(n int) string { return gui.PanelCount(n) }
