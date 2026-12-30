//go:build !nogui

package tray

import (
	"cmp"
	"context"
	"fmt"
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

type routeFeed struct {
	routes []gateway.Route
	agents map[string]*agent.Agent
	today  usage.Totals
}

func (p *panel) routing() {
	c := ui.Current()
	data, source := ui.NewAsyncSource[routeFeed]()
	p.onTab(routingTab, func() {
		ctx, cancel := context.WithCancel(context.Background())
		ui.OnCleanup(cancel)
		go func() {
			agents := map[string]*agent.Agent{}
			for _, a := range agent.All() {
				agents[a.ID] = a
			}
			for ctx.Err() == nil {
				state, ok := gui.LiveTrace(ctx, 0, 0)
				if ctx.Err() != nil {
					return
				}
				feed := routeFeed{state.Routes, agents, gui.PanelToday()}
				c.Post(func() {
					if ctx.Err() == nil {
						source.Resolve(feed)
					}
				})
				if !ok {
					return
				}
				if _, live := gui.LiveTrace(ctx, state.Seq, 25*time.Second); !live {
					return
				}
			}
		}()
	})
	panelBody(func() { p.routeList(data.Get()) })
}

type endpoint struct {
	id, name, info, icon string
	status               s.Color
	live                 bool
}

func (f routeFeed) ends(r *gateway.Route) (from, to endpoint, last gateway.Try) {
	id := usage.AgentOf(r.Agent)
	from = endpoint{id: id, name: cmp.Or(r.ClientName, id, r.Kind, "—"), icon: "generic", live: !r.Done}
	if a := f.agents[id]; a != nil && r.ClientName == "" {
		from.name = a.Name
		from.icon = cmp.Or(a.Icon, "generic")
	}
	if r.ClientName != "" {
		from.id = r.ClientName
	}
	if r.AgentHost != "" {
		from.info = r.AgentHost
	}
	if len(r.Tries) > 0 {
		last = r.Tries[len(r.Tries)-1]
	}
	to = endpoint{id: cmp.Or(last.ID, r.Provider), name: r.Provider, live: !r.Done, status: good}
	for _, w := range r.Order {
		if w.ID == last.ID {
			to.name = cmp.Or(w.Name, w.Provider, r.Provider)
			to.info = cmp.Or(w.Who, w.User)
			if last.Model == "" {
				last.Model = w.Model
			}
			break
		}
	}
	if !r.Done {
		to.status = accent
	} else if r.Status >= 400 || r.Error != "" || last.Fail != "" {
		to.status = bad
	}
	return
}

func (p *panel) routeList(f routeFeed) {
	ui.Row().Style(s.Height(23), s.Align(s.Center), s.PaddingLeft(4), s.Gap(4)).Children(func() {
		ui.Box().Style(s.Size(6), s.Radius(3), s.Background(good), s.MarginRight(4))
		calls := word("calls")
		if f.today.Calls == 1 {
			calls = word("call")
		}
		for i, t := range []string{word("today"), strconv.Itoa(f.today.Calls), calls + " ·", compact(f.today.Tokens()), word("tokens")} {
			el := ui.Text(t).Style(s.FontSize(12), s.TextColor(muted), one)
			if i == 1 || i == 3 {
				el.Style(s.FontWeight(s.Semibold), s.TextColor(fg))
			}
		}
		ui.Spacer()
		link("Open Routing", func() { p.ShowMain("routing") })
	})
	if len(f.routes) == 0 {
		emptyPanel("No request yet", "Every request an agent sends to MegaPie shows up here, routed for real.")
		return
	}
	recent := make([]*gateway.Route, len(f.routes))
	for i := range f.routes {
		recent[i] = &f.routes[i]
	}
	slices.SortFunc(recent, func(a, b *gateway.Route) int { return cmp.Compare(b.ID, a.ID) })
	var left, right []endpoint
	add := func(side *[]endpoint, e endpoint) {
		if e.id != "" && len(*side) < 3 && !slices.ContainsFunc(*side, func(old endpoint) bool { return old.id == e.id }) {
			*side = append(*side, e)
		}
	}
	for i := range recent {
		a, b, _ := f.ends(recent[i])
		add(&left, a)
		add(&right, b)
		if len(left) == 3 && len(right) == 3 {
			break
		}
	}
	p.diagram(left, right)
	ui.Column().Style(tile, s.Padding(4)).Children(func() {
		for i := range min(len(recent), 6) {
			r := recent[i]
			a, b, tr := f.ends(r)
			p.request(r, a, b, tr)
		}
	})
}

func (p *panel) diagram(left, right []endpoint) {
	const gap = 38
	ui.Row().Style(tile, s.Height(104), s.PaddingX(10), s.Align(s.Center), s.Gap(gap)).Children(func() {
		var hub ui.Element
		column := func(items []endpoint, src bool) {
			col := ui.Column().Style(s.Gap(6), s.Align(s.Start), s.MaxWidth(140), s.MinWidth(0))
			if !src {
				col.Style(stretch, s.MaxWidth(230))
			}
			col.Children(func() {
				for _, e := range items {
					badge := ui.Row().Style(s.Align(s.Center), s.Gap(5), s.PaddingX(7), s.Height(22), s.MaxWidth(s.Percent(100)), s.Background(soft), s.Radius(7), s.BorderWidth(1), s.BorderColor(rule)).Tooltip(strings.TrimSpace(e.name + " " + e.info))
					badge.Draw(func(pen *ui.Painter, b ui.Rect) {
						h := hub.Bounds()
						x, end := b.X, h.X+h.W+2
						if src {
							x, end = b.X+b.W, h.X-2
						}
						y, to := b.Y+b.H/2, h.Y+h.H/2
						mid := (x + end) / 2
						var path ui.Path
						path.MoveTo(x, y).CubeTo(mid, y, mid, to, end, to)
						pen.StrokePath(&path, 1.3, pen.Theme().Resolve(rail))
						if e.live {
							pos := float32(pen.Now().UnixMilli()%950) / 950
							if !src {
								pos = 1 - pos
							}
							if pen.ReduceMotion() {
								pos = .5
							} else {
								pen.AnimationFrameRate(30)
							}
							pen.StrokePath(path.Trim(max(0, pos-.13), pos), 2.6, pen.Theme().Resolve(accent))
						}
					})
					badge.Children(func() {
						if src {
							p.icon(e.icon, 13)
						} else {
							ui.Box().Style(s.Size(6), s.NoShrink(true), s.Radius(3), s.Background(e.status))
						}
						ui.Text(e.name).Style(s.FontSize(11.5), s.FontWeight(s.Semibold), one)
						if e.info != "" {
							ui.Text(e.info).Style(s.FontSize(10.5), s.TextColor(muted), one, s.Shrink(5))
						}
					})
				}
			})
		}
		column(left, true)
		hub = ui.Box().Style(s.Size(40), center, s.NoShrink(true), s.Background(face), s.Radius(20), s.BorderWidth(1), s.BorderColor(rail), s.Shadow(s.BoxShadow{Y: 1, Blur: 3, Color: s.RGBA(0, 0, 0, .06)}))
		hub.Children(func() { p.icon("magpie", 24) })
		column(right, false)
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

func (p *panel) request(r *gateway.Route, from, to endpoint, tr gateway.Try) {
	place := to.name
	if to.info != "" {
		place += " · " + to.info
	}
	col, tag := detail, ""
	switch {
	case !r.Done:
		if place == "" {
			place = word("In progress")
		} else {
			place = word("%s is answering…", place)
		}
	case r.Canceled:
		place = word("Canceled")
	case to.status == bad:
		col = bad
		place = cmp.Or(word(gateway.FailWords(cmp.Or(tr.Fail, r.Fail))), tr.Error, r.Error, word("Failed"))
		if r.Status > 0 {
			place = strconv.Itoa(r.Status) + " · " + place
		}
	default:
		if tr.Model != "" {
			place += " · " + tr.Model
		}
		if tr.Swapped {
			tag = word("served %s", tr.Served)
		} else if tr.Routed {
			tag = word("routed %s", tr.Served)
		}
	}
	meta := routeMeta(r, col != bad && !r.Canceled)
	title := from.name + " " + r.Model
	label := title + " → " + place + " " + tag + " " + meta
	open := func() { p.ShowMain("routing&req=" + strconv.FormatInt(r.ID, 10)) }
	ui.Column().Style(s.Padding(6, 8), s.Radius(7), s.Gap(2), hover).Role(ui.RoleButton).Focusable().Label(label).Tooltip(label).OnClick(open).Children(func() {
		ui.Row().Style(s.Gap(6), s.Height(17), s.Align(s.Center)).Children(func() {
			p.icon(from.icon, 14)
			ui.Text(from.name).Style(s.FontWeight(s.Semibold), s.FontSize(12), one)
			if r.Model != "" {
				ui.Text(r.Model).Style(s.Font(p.code), s.FontSize(11), s.TextColor(detail), s.Background(soft), s.Radius(4), s.Padding(1, 5), one, s.Shrink(3))
			}
			ui.Spacer()
			ui.Text(r.Time.Local().Format("15:04:05")).Style(s.TextColor(muted), s.FontSize(11), s.NoShrink(true))
		})
		ui.Row().Style(s.Wrap(true), s.Align(s.Center), s.GapX(6), s.GapY(2)).Children(func() {
			ui.Row().Style(s.Height(17), s.Align(s.Center), s.Gap(6), s.MaxWidth(s.Percent(100))).Children(func() {
				ui.Text("→").Style(s.Width(14), s.TextAlign(s.Center), s.TextColor(col), s.FontSize(12))
				ui.Text(place).Style(s.TextColor(col), s.FontSize(12), one)
				if tag != "" {
					ui.Text(tag).Style(s.FontSize(10.5), s.TextColor(warn), s.Background(ink("#fbf0df", "#3f3220")), s.Padding(1, 5), s.Radius(5), one)
				}
			})
			ui.Text(meta).Style(s.Height(15), s.TextColor(muted), s.FontSize(11), s.Grow(1), s.MinWidth(ui.ShapeText(meta, s.FontSize(11), 0).Width+2), s.TextAlign(s.End), s.MaxLines(1))
		})
	})
}
