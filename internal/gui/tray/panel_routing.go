//go:build !nogui

package tray

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/gui"
	"github.com/yetone/magpie/internal/usage"
)

const (
	routeRows         = 6
	routeStage        = 104
	routeHeaderHeight = 25
)

type routeHead struct {
	calls, tokens int
	live, offline bool
}

type routeRow struct {
	retried                  bool
	id                       int64
	name, icon, model, clock string
	place, tag, meta         string
	state                    routeState
}

func (p *panel) routing() {
	c := ui.Current()
	head := ui.NewSignal(routeHead{})
	layout := ui.NewSignal(routeLayout{})
	rows := ui.NewSignalFunc([]routeRow(nil), slices.Equal[[]routeRow])
	ready := ui.NewSignal(false)
	retry := ui.NewSignal(0)
	var scene routeScene
	ui.Effect(func() {
		if p.tab.Get() != routingTab {
			return
		}
		retry.Get()
		ctx, cancel := context.WithCancel(context.Background())
		ui.OnCleanup(cancel)
		scene.flights = nil
		go watchRoutes(ctx, func(recent []*routeView, summary routeHead, first bool) {
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				head.Set(summary)
				layout.Set(scene.update(recent, layout.Peek(), first, c.Now()))
				list := make([]routeRow, min(routeRows, len(recent)))
				for i := range list {
					list[i] = recent[i].routeRow
				}
				rows.Set(list)
				ready.Set(true)
			})
		})
	})
	ui.Show(ready, func() {
		ui.Dynamic(func() { p.routeHeader(head.Get()) })
		ui.Show(func() bool { return len(rows.Get()) > 0 }, func() {
			ui.Dynamic(func() { p.diagram(layout.Get(), &scene) })
			ui.Column().Style(tile, s.Padding(4)).Children(func() {
				ui.For(rows, func(row routeRow) int64 { return row.id }, p.request)
			})
		}, func() {
			ui.Dynamic(func() {
				if head.Get().offline {
					ui.Row().Style(center, s.Gap(8), s.Padding(22, 8)).Children(func() {
						ui.Text(word("Routing unavailable")).Style(s.TextColor(muted))
						link("Retry", func() {
							ready.Set(false)
							retry.Set(retry.Peek() + 1)
						})
					})
					return
				}
				emptyPanel("No request yet", "Every request an agent sends to MegaPie shows up here, routed for real.")
			})
		})
	}, p.routeLoading)
}

func (p *panel) routeLoading() {
	ui.Row().Style(s.Height(routeHeaderHeight), s.Align(s.Center), s.PaddingX(4)).Children(func() {
		placeholder(124)
		ui.Spacer()
		placeholder(62)
	})
	ui.Row().Style(tile, s.Height(routeStage), center, s.Gap(7), s.TextColor(muted)).Children(func() {
		p.icon("magpie", 18)
		ui.Text(word("Loading…"))
	})
	ui.Column().Style(tile, s.Padding(4)).Children(func() {
		for i := range routeRows {
			ui.Column().Style(s.Height(46), s.Justify(s.Center), s.PaddingX(8), s.Gap(10)).Children(func() {
				placeholder(132 + i%3*24)
				placeholder(90 + i%2*36)
			})
		}
	})
}

func watchRoutes(ctx context.Context, show func([]*routeView, routeHead, bool)) {
	agents := map[string]*agent.Agent{}
	for _, a := range agent.All() {
		agents[a.ID] = a
	}
	kept := map[int64]*routeView{}
	var after int64
	var owner int
	var wait time.Duration
	var head routeHead
	for ctx.Err() == nil {
		state, ok := gui.LiveTrace(ctx, after, wait)
		if ctx.Err() != nil {
			return
		}
		if !ok {
			head.offline, head.live = true, false
			show(nil, head, true)
			return
		}
		pid := 0
		if state.By != nil {
			pid = state.By.Pid
		}
		if wait != 0 && owner != pid {
			wait, after = 0, 0
			continue
		}
		first := wait == 0 || state.Seq < after
		if !first && state.Seq == after {
			continue
		}
		owner, after, wait = pid, state.Seq, 25*time.Second
		changed, completed := first, false
		for id := range kept {
			if first || !slices.Contains(state.IDs, id) {
				delete(kept, id)
				changed = true
			}
		}
		for i := range state.Routes {
			r := describeRoute(&state.Routes[i], agents)
			if prev := kept[r.id]; prev != nil && prev.routeRow == r.routeRow && prev.from == r.from && slices.Equal(prev.tries, r.tries) {
				continue
			}
			kept[r.id] = r
			changed = true
			completed = completed || r.state != answering
		}
		if !changed {
			continue
		}
		if first || completed {
			today := gui.PanelToday()
			head.calls, head.tokens = today.Calls, today.Tokens()
		}
		recent := slices.SortedFunc(maps.Values(kept), func(a, b *routeView) int {
			if (a.state == answering) != (b.state == answering) {
				if a.state == answering {
					return -1
				}
				return 1
			}
			return cmp.Compare(b.id, a.id)
		})
		head.live = len(recent) != 0 && recent[0].state == answering
		show(recent, head, first)
	}
}

type routeState uint8

const (
	answered routeState = iota
	answering
	rejected
	stopped
)

func (state routeState) color() s.Color {
	switch state {
	case rejected:
		return bad
	case answered:
		return good
	}
	return muted
}

type endpoint struct {
	id, name, info, icon string
	state                routeState
}

type routeView struct {
	routeRow
	from  endpoint
	tries []endpoint
}

func caller(r *gateway.Route, agents map[string]*agent.Agent) endpoint {
	id := usage.AgentOf(r.Agent)
	e := endpoint{id: id, name: id, icon: "generic", info: cmp.Or(r.ClientFwd, r.ClientName, r.Client)}
	if a := agents[id]; a != nil {
		e.name, e.icon = a.Name, cmp.Or(a.Icon, "generic")
	}
	if r.AgentHost != "" {
		host := r.AgentHost
		if a := agents[host]; a != nil {
			host = a.Name
		}
		e.name = host + " · " + e.name
		e.id += "\x04" + r.AgentHost
	}
	if r.CallerKey != "" {
		e.id += "\x01" + r.CallerKey
		if r.CallerKeyName != "" && e.name != r.CallerKeyName {
			if agents[id] == nil && r.AgentHost == "" {
				e.name = r.CallerKeyName
			} else {
				e.name += " · " + r.CallerKeyName
			}
		}
	}
	if e.info != "" {
		e.id += "\x02" + cmp.Or(r.ClientFwd, r.Client, r.ClientName)
	}
	return e
}

func destination(r *gateway.Route, tr gateway.Try) (endpoint, gateway.Try) {
	var w gateway.Weighed
	for _, option := range r.Order {
		if option.ID != tr.ID {
			continue
		}
		if w.ID == "" || w.Model != tr.Model && option.Model == tr.Model {
			w = option
		}
		if option.Model == tr.Model && option.Fixed == tr.Fixed {
			w = option
			break
		}
	}
	id := cmp.Or(w.Provider, r.Provider, tr.ID, "?")
	e := endpoint{id: id, name: cmp.Or(w.Name, id)}
	if w.Kind != "provider" {
		e.info = cmp.Or(w.Who, w.User)
		if e.info == e.name {
			e.info = ""
		}
	}
	tr.Model = cmp.Or(tr.Model, w.Model)
	switch {
	case !tr.Done && !r.Done:
		e.state = answering
	case tr.Status >= 400 || tr.Fail != "" || tr.Error != "":
		e.state = rejected
	}
	return e, tr
}

func describeRoute(r *gateway.Route, agents map[string]*agent.Agent) *routeView {
	v := &routeView{from: caller(r, agents), tries: make([]endpoint, len(r.Tries))}
	to, tr := endpoint{name: r.Provider}, gateway.Try{}
	for i, t := range r.Tries {
		e, attempt := destination(r, t)
		if i == len(r.Tries)-1 {
			switch {
			case r.Canceled:
				e.state = stopped
			case r.Done && (r.Status >= 400 || r.Error != "" || r.Fail != ""):
				e.state = rejected
			}
		}
		v.tries[i] = e
		if !r.Done || to.id == "" || to.state != answered {
			to, tr = e, attempt
		}
	}
	v.routeRow = requestRow(r, v.from, to, tr)
	return v
}

type routeSide [3]endpoint
type routeLayout struct{ left, right routeSide }

func (layout *routeLayout) add(r *routeView) {
	layout.left.add(r.from)
	for i := len(r.tries) - 1; i >= 0; i-- {
		layout.right.add(r.tries[i])
	}
}

func (side *routeSide) add(e endpoint) {
	if e.id == "" {
		return
	}
	for i, old := range side {
		if e.id == old.id {
			return
		}
		if old.id == "" {
			side[i] = e
			return
		}
	}
}

func (side routeSide) place(old routeSide) routeSide {
	var placed routeSide
	for i, e := range old {
		if e.id == "" {
			continue
		}
		for j, want := range side {
			if e.id == want.id {
				placed[i], side[j] = want, endpoint{}
				break
			}
		}
	}
	for _, e := range side {
		placed.add(e)
	}
	return placed
}

type routeScene struct {
	flights []*flight
	newest  int64
	started time.Time
	canvas  ui.Element
}

func (scene *routeScene) update(recent []*routeView, old routeLayout, first bool, now time.Time) routeLayout {
	scene.flights = slices.DeleteFunc(scene.flights, func(f *flight) bool {
		return first || f.over(now) || !slices.ContainsFunc(recent, func(r *routeView) bool { return r.id == f.id })
	})
	if len(scene.flights) == 0 {
		scene.started = now
	}
	var want routeLayout
	var newest int64
	for _, r := range recent {
		newest = max(newest, r.id)
		i := slices.IndexFunc(scene.flights, func(f *flight) bool { return f.id == r.id })
		if i < 0 {
			play := first && r.state == answering || !first && r.id > scene.newest
			if !play || len(scene.flights) >= 4 {
				continue
			}
			i = len(scene.flights)
			scene.flights = append(scene.flights, &flight{id: r.id, from: r.from.id, tint: scene.tint(r.from.id)})
		}
		scene.flights[i].see(r, now)
		want.add(r)
	}
	scene.newest = newest
	for _, r := range recent {
		want.add(r)
		if want.left[2].id != "" && want.right[2].id != "" {
			break
		}
	}
	scene.canvas.Repaint()
	return routeLayout{want.left.place(old.left), want.right.place(old.right)}
}

func (p *panel) routeHeader(head routeHead) {
	ui.Row().Style(s.Height(routeHeaderHeight), s.Align(s.Center), s.PaddingLeft(4), s.Gap(4)).Children(func() {
		if head.offline {
			p.routeMark(muted, false)
		} else {
			p.routeMark(good, head.live)
		}
		calls := word("calls")
		if head.calls == 1 {
			calls = word("call")
		}
		for i, t := range []string{word("today"), strconv.Itoa(head.calls), calls + " ·", compact(head.tokens), word("tokens")} {
			el := ui.Text(t).Style(s.FontSize(12), s.TextColor(muted), one)
			if i == 0 {
				el.Style(s.MarginLeft(4))
			}
			if i == 1 || i == 3 {
				el.Style(s.FontWeight(s.Semibold), s.TextColor(fg))
			}
		}
		ui.Spacer()
		link("Open Routing", func() { p.ShowMain("routing") })
	})
}

func routeRing(pen *ui.Painter, b ui.Rect, col s.Color, grow, opacity float32, since time.Time) {
	if pen.ReduceMotion() {
		return
	}
	t := float32(pen.Now().Sub(since).Milliseconds()%1800) / 1260
	if t < 1 {
		t = 1 - (1-t)*(1-t)
		r := t * grow
		pen.Shadow(b, b.W/2, 0, 0, 0, r, pen.Theme().Resolve(col).Alpha((1-t)*opacity))
	}
}

func (p *panel) routeMark(col s.Color, live bool) {
	mark := ui.Box().Style(s.Size(6), s.NoShrink(true))
	if col == bad {
		mark.Draw(func(pen *ui.Painter, b ui.Rect) {
			var cross ui.Path
			cross.MoveTo(b.X, b.Y).LineTo(b.X+b.W, b.Y+b.H).MoveTo(b.X, b.Y+b.H).LineTo(b.X+b.W, b.Y)
			pen.StrokePath(&cross, 2, pen.Theme().Resolve(bad))
		})
		return
	}
	mark.Style(s.Radius(3), s.Background(col))
	if live && !p.still {
		since := ui.Current().Now()
		mark.Draw(func(pen *ui.Painter, b ui.Rect) {
			if !pen.ReduceMotion() {
				routeRing(pen, b, col, 6, .4, since)
				pen.AnimationFrameRate(24)
			}
		})
	}
}

func (p *panel) diagram(layout routeLayout, scene *routeScene) {
	var hub ui.Element
	var wires []routeWire
	scene.canvas = ui.Row().Style(tile, s.Height(routeStage), s.PaddingX(10), s.Align(s.Center), s.Gap(38))
	scene.canvas.Children(func() {
		column := func(items routeSide, src bool) {
			col := ui.Column().Style(s.Gap(6), s.Align(s.Start), s.MaxWidth(140), s.MinWidth(0))
			if !src {
				col.Style(stretch, s.MaxWidth(230))
			}
			col.Children(func() {
				for _, e := range items {
					if e.id == "" {
						continue
					}
					badge := ui.Row().Style(s.Align(s.Center), s.Gap(5), s.PaddingX(7), s.Height(22), s.MaxWidth(s.Percent(100)), s.Background(soft), s.Radius(7), s.BorderWidth(1), s.BorderColor(rule)).Tooltip(strings.TrimSpace(e.name + " " + e.info))
					wires = append(wires, routeWire{node: e.id, source: src, badge: badge})
					badge.Children(func() {
						if src {
							p.icon(e.icon, 13)
						} else {
							p.routeMark(e.state.color(), e.state == answering)
						}
						name := ui.Text(e.name).Style(s.FontSize(11.5), s.FontWeight(550), one)
						if e.info != "" {
							name.Style(s.NoShrink(true), s.MaxWidth(94))
							ui.Text(e.info).Style(s.FontSize(10.5), s.TextColor(muted), one, s.Shrink(5))
						}
					})
				}
			})
		}
		column(layout.left, true)
		hub = ui.Box().Style(s.Size(40), center, s.NoShrink(true), s.Background(face), s.Radius(20), s.BorderWidth(1), s.BorderColor(rail), s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .06)}))
		hub.Children(func() { p.icon("magpie", 24) })
		column(layout.right, false)
	})
	scene.canvas.DrawOver(func(pen *ui.Painter, _ ui.Rect) {
		h := hub.Bounds()
		moving := !p.still && !pen.ReduceMotion() && slices.ContainsFunc(scene.flights, func(f *flight) bool { return !f.over(pen.Now()) })
		if moving {
			routeRing(pen, h, fg, 7, .09, scene.started)
			pen.Fill(h, pen.Theme().Resolve(face).Alpha(.45), h.W/2)
		}
		for i := range wires {
			wires[i].connect(pen, h)
		}
		if moving {
			for _, f := range scene.flights {
				if !f.over(pen.Now()) {
					f.draw(pen, wires)
				}
			}
		}
	})
}

func routeMeta(r *gateway.Route, ok bool) string {
	var parts []string
	if n := len(r.Tries); n > 1 {
		parts = append(parts, word("%d tries", n))
	}
	if r.Tokens > 0 {
		n := strconv.Itoa(r.Tokens)
		if r.Tokens >= 1000 {
			n = fmt.Sprintf("%.1fk", float64(r.Tokens)/1e3)
		}
		parts = append(parts, n+" "+word("tokens"))
	}
	if r.Done && r.Millis > 0 {
		if r.Millis < 1000 {
			parts = append(parts, word("%d ms", r.Millis))
		} else {
			parts = append(parts, word("%.1f s", float64(r.Millis)/1e3))
		}
		if n, ms := usage.DecodeOf(r.Output, r.Reasoning, r.Millis, r.TTFT, r.FirstText, r.Flow, r.FirstReasoning); ok && n > 0 && ms > 0 && !(r.ReasoningHidden && r.FirstText <= 0 && r.FirstReasoning <= 0) {
			parts = append(parts, word("%d tok/s", int(math.Round(float64(n)*1000/float64(ms)))))
		}
	}
	return strings.Join(parts, " · ")
}

func requestRow(r *gateway.Route, from, to endpoint, tr gateway.Try) routeRow {
	name := from.name
	if r.ClientFwd != "" && r.Client != "" {
		name += " · " + word("%s via %s", r.ClientFwd, r.Client)
	} else if from.info != "" {
		name += " · " + from.info
	}
	row := routeRow{id: r.ID, name: name, icon: from.icon, model: r.Model, clock: r.Time.Local().Format("15:04:05")}
	place := to.name
	if to.info != "" {
		place += " · " + to.info
	}
	switch {
	case !r.Done:
		row.state = answering
		switch {
		case r.Phase == "queue":
			place = word("queued…")
		case to.id == "" || to.state == rejected:
			place = word("routing…")
		default:
			place = word("%s is answering…", place)
		}
	case r.Canceled:
		row.state, place = stopped, word("Canceled")
	case to.state == rejected || r.Status >= 400 || r.Error != "" || r.Fail != "":
		row.state = rejected
		place = cmp.Or(word(gateway.FailWords(cmp.Or(tr.Fail, r.Fail))), tr.Error, r.Error, word("Failed"))
		if r.Status > 0 {
			place = strconv.Itoa(r.Status) + " · " + place
		}
	default:
		if tr.Model != "" && tr.Model != place {
			place += " · " + tr.Model
		}
		row.retried = len(r.Tries) > 1
		if tr.Swapped {
			row.tag = word("served %s", tr.Served)
		} else if tr.Routed {
			row.tag = word("routed %s", tr.Served)
		}
		if tr.Upstream != "" {
			if row.tag != "" {
				row.tag += " · "
			}
			row.tag += word("Upstream: %s", tr.Upstream)
		}
	}
	row.place, row.meta = place, routeMeta(r, row.state == answered)
	return row
}

func (p *panel) request(row routeRow) {
	place, tag, meta := row.place, row.tag, row.meta
	col := detail
	if row.state == rejected {
		col = bad
	}
	title := row.name + " " + row.model
	label := title + " → " + place + " " + tag + " " + meta
	open := func() { p.ShowMain("routing&req=" + strconv.FormatInt(row.id, 10)) }
	ui.Column().Style(s.Padding(5, 8), s.Radius(7), s.Gap(2), hover).Role(ui.RoleButton).Focusable().Label(label).Tooltip(label).OnClick(open).Children(func() {
		ui.Row().Style(s.Gap(6), s.Height(17), s.Align(s.Center)).Children(func() {
			p.icon(row.icon, 14)
			ui.Text(row.name).Style(s.FontWeight(s.Semibold), s.FontSize(12), one, s.Shrink(3))
			if row.model != "" {
				ui.Text(row.model).Style(s.Font(p.code), s.FontSize(11), s.TextColor(detail), s.Background(soft), s.Radius(4), s.Padding(1, 5), one)
			}
			ui.Spacer()
			ui.Text(row.clock).Style(s.TextColor(muted), s.FontSize(11), s.NoShrink(true))
		})
		ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
			ui.Row().Style(stretch, s.Height(17), s.Align(s.Center), s.Gap(6)).Children(func() {
				if row.state == answering && !p.still {
					since := ui.Current().Now()
					arrow := ui.ShapeText("→", s.FontSize(11), 0)
					ui.Box().Style(s.Size(14), s.NoShrink(true)).Draw(func(pen *ui.Painter, b ui.Rect) {
						ink := pen.Theme().Resolve(detail)
						if !pen.ReduceMotion() {
							ink = ink.Alpha(routePulse(pen.Now().Sub(since)))
							pen.AnimationFrameRate(24)
						}
						pen.Text(arrow, b.X+(b.W-arrow.Width)/2, b.Y+(b.H-arrow.Height)/2, ink)
					})
				} else {
					arrow := muted
					if row.retried {
						arrow = accent
					} else if row.state == rejected {
						arrow = bad
					}
					ui.Text("→").Style(s.Width(14), s.NoShrink(true), s.TextAlign(s.Center), s.TextColor(arrow), s.FontSize(11))
				}
				where := ui.Text(place).Style(s.TextColor(col), s.FontSize(12), one)
				if row.state == answering {
					where.Style(s.Ellipsis(word("%s is answering…", "…")))
				}
				if tag != "" {
					ui.Text(tag).Style(s.FontSize(10.5), s.MaxWidth(s.Percent(45)), one, s.TextColor(warn), s.Background(ink("#fbf0df", "#3f3220")), s.Padding(1, 5), s.Radius(5))
				}
			})
			if meta != "" {
				ui.Text(meta).Style(s.Height(15), s.TextColor(muted), s.FontSize(11), one, s.NoShrink(true), s.MaxWidth(s.Percent(52)), s.TextAlign(s.End))
			}
		})
	})
}
