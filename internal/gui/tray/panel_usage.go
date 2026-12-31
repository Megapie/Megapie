//go:build !nogui

package tray

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"net/url"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/gui"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
	"github.com/yetone/magpie/internal/usageapi"
)

type reportQuery struct {
	period                  usage.Period
	provider, computer, day string
}

func (q reportQuery) filter() usage.Filter {
	return usage.Filter{Provider: q.provider, Computer: q.computer, Day: q.day}
}

func (q reportQuery) view() string {
	values := url.Values{"tab": {"requests"}, "period": {string(q.period)}}
	if q.provider != "" {
		values.Set("provider", q.provider)
	}
	if q.computer != "" {
		values.Set("computer", q.computer)
	}
	if q.day != "" {
		values.Set("day", q.day)
	}
	return "usage&" + values.Encode()
}

func (p *panel) stats() {
	provider, computer := ui.NewSignal(""), ui.NewSignal("")
	day := ui.NewSignal("")
	query := func() reportQuery {
		return reportQuery{periods[p.period.Get()], provider.Get(), computer.Get(), day.Get()}
	}
	refresh := ui.NewSignal(0)
	data := ui.NewAsyncFunc(func() reportQuery {
		refresh.Get()
		return query()
	}, func(ctx context.Context, q reportQuery) (usageapi.Ledger, error) {
		return usageapi.LedgerPageContext(ctx, q.period, q.filter(), 0, 1)
	}, nil)
	heat := ui.NewAsyncFunc(func() [2]string {
		refresh.Get()
		return [2]string{provider.Get(), computer.Get()}
	}, func(ctx context.Context, ids [2]string) (usage.Heatmap, error) {
		return usage.HeatmapOfContext(ctx, usage.Filter{Provider: ids[0], Computer: ids[1]})
	}, nil)
	state := p.refresh[usageTab]
	state.Set(refreshState{busy: true})
	manual := false
	p.reload[usageTab] = func() {
		manual = true
		state.Set(refreshing(""))
		refresh.Set(refresh.Peek() + 1)
	}
	ui.WatchFunc(func() refreshState {
		if data.Err() != nil || heat.Err() != nil {
			return refreshState{failed: true, message: word("Refresh failed")}
		}
		if ui.IsPending(func() { data.Get(); heat.Get() }) {
			return refreshing("")
		}
		return refreshState{}
	}, func(r, _ refreshState) {
		if !r.busy {
			if manual && !r.failed {
				r.message = word("Usage refreshed")
			}
			manual = false
		}
		state.Set(r)
	}, nil)
	p.onTab(usageTab, func() {
		whileVisible(10*time.Second, func() {
			if !state.Peek().busy {
				ui.RefreshCoalesced(data)
			}
		})
	})
	ui.Effect(func() { p.period.Get(); day.Set("") })
	ui.Row().Style(s.Align(s.Center), s.Gap(8), s.Wrap(true)).Children(func() {
		segments(p.period, 25, "Today", "7 days", "30 days", "All")
		ui.Row().Style(s.Align(s.Center), s.Gap(6), s.Grow(1)).Children(func() {
			ui.Dynamic(func() {
				if data.Err() != nil {
					return
				}
				l := data.Get()
				if len(l.Computers) > 0 {
					var opts []usageapi.Named
					for _, x := range l.Computers {
						opts = append(opts, usageapi.Named{ID: x.ID, Name: x.Name})
					}
					pick("All computers", computer, opts)
				}
				pick("All providers", provider, l.Providers)
			})
			ui.Spacer()
			link("Open Usage", func() { p.ShowMain(query().view()) })
		})
	})
	ui.Text(word("Calls through MegaPie or not; local rejections excluded from totals.")).Style(s.FontSize(11), s.TextColor(muted), s.Margin(11, 4, 4))
	panelBody(func() {
		l := data.Get()
		if l.Unread != "" {
			ui.Text(l.Unread).Style(s.TextColor(warn), s.FontSize(11))
		}
		if l.Total == 0 && l.Day == "" {
			key := "No requests today"
			if l.Period != usage.Today || l.Provider != "" {
				key = "No requests here"
			}
			emptyPanel(key, "Every request an agent sends to MegaPie, and every call the agents' own session files record, is counted here.")
			return
		}
		totals(l.Totals)
		ui.Column().Style(tile, s.Gap(4), s.Padding(8, 10, 6)).Children(func() {
			ui.Row().Style(s.Align(s.Center)).Children(func() {
				segments(p.metric, 24, "Tokens", "Cost", "Requests")
				if provider.Get() == "" {
					ui.Spacer()
					segments(p.split, 24, "Provider", "Model")
				}
			})
			ui.Dynamic(func() {
				by := "provider"
				if p.split.Get() == 1 || provider.Get() != "" {
					by = "model"
				}
				p.chart(l, p.metric.Get(), by, provider, day)
			})
		})
	})
	ui.Dynamic(func() {
		if heat.Err() == nil {
			heatmap(heat.Get(), p.metric.Get())
		}
	})
}

func pick(title string, choice *ui.Signal[string], opts []usageapi.Named) {
	title = word(title)
	name := cmp.Or(choice.Get(), title)
	for _, opt := range opts {
		if opt.ID == choice.Get() {
			name = cmp.Or(opt.Name, name)
		}
	}
	ui.Row().Style(s.Background(face), s.Height(26), s.MaxWidth(135), s.MinWidth(0), s.PaddingX(9), s.Align(s.Center), s.Radius(7), s.Gap(5), s.BorderWidth(1), s.BorderColor(rule), hover).Label(name).PopoverMenuButton(func(m *ui.Menu) {
		m.Item(title).Checked(choice.Peek() == "").OnClick(func() { choice.Set("") })
		for _, opt := range opts {
			m.Item(cmp.Or(opt.Name, opt.ID)).Checked(choice.Peek() == opt.ID).OnClick(func() { choice.Set(opt.ID) })
		}
	}).Children(func() {
		ui.Text(name).Style(s.FontSize(12), s.TextColor(muted), one)
		ui.Icon(downIcon).Style(s.Size(10), s.TextColor(muted), s.NoShrink(true))
	})
}

func totals(t usage.Totals) {
	more := word("%s in", compact(t.Input)) + " · " + word("%s out", compact(t.Output))
	if n := t.CacheRead + t.CacheWrite; n > 0 {
		more += " · " + word("%s cached", compact(n))
	}
	failed, tone := word("none failed"), muted
	if t.Errors > 0 {
		failed, tone = word("%s failed", compact(t.Errors)), bad
	}
	if t.Retried > 0 {
		failed += " · " + word("%d answered on a retry", t.Retried)
	}
	cost, prices := "—", word("effective prices")
	if t.Calls > t.Unpriced {
		cost = gui.PanelCost(t.Cost)
	}
	if t.Unpriced > 0 {
		prices = word("%d calls unpriced", t.Unpriced)
	}
	hit := "—"
	if rate, ok := t.HitRate(); ok {
		hit = fmt.Sprintf("%.2f%%", rate*100)
	}
	prompt := word("of the prompt")
	if t.CacheUnknownCalls > 0 {
		prompt = word("%d excluded", t.CacheUnknownCalls)
	}
	ui.Row().Style(tile, s.Align(s.Stretch)).Children(func() {
		for i, k := range []struct {
			label, value, sub    string
			valueColor, subColor s.Color
		}{
			{"Tokens", compact(t.Tokens()), more, fg, muted}, {"Requests", compact(t.Calls), failed, fg, tone},
			{"Cost", cost, prices, good, muted}, {"Cache hit rate", hit, prompt, fg, muted},
		} {
			block := ui.Column().Style(stretch, s.Padding(8, 8, 8, 10), s.Gap(1))
			if i > 0 {
				block.Style(s.BorderWidth(0, 0, 0, 1), s.BorderColor(rail))
			}
			block.Tooltip(word(k.label) + " · " + k.value + "\n" + k.sub).Children(func() {
				ui.Text(word(k.label)).Style(s.FontSize(10.5), s.TextColor(muted), s.FixedLineHeight(15))
				ui.Text(k.value).Style(s.FontSize(16), s.FontWeight(s.Medium), s.TextColor(k.valueColor), s.FixedLineHeight(22))
				ui.Text(k.sub).Style(s.FontSize(10.5), s.TextColor(k.subColor), s.FixedLineHeight(14.5), s.FontWeight(s.Regular))
			})
		}
	})
}

var palette = []s.Color{
	ink("#2563eb", "#60a5fa"), ink("#d97706", "#fbbf24"), ink("#059669", "#34d399"),
	ink("#db2777", "#f472b6"), ink("#0891b2", "#22d3ee"), ink("#7c3aed", "#a78bfa"), ink("#64748b", "#94a3b8"),
}

func colorsFor(rows []usageapi.Share) map[string]s.Color {
	scale := palette
	if settings.Shared().Colorblind {
		scale = []s.Color{ink("#0072b2", "#56b4e9"), ink("#e69f00", "#fbbf24"), ink("#009e73", "#2dd4bf"), ink("#d55e00", "#fb7185"), ink("#cc79a7", "#e879f9"), ink("#56b4e9", "#f0e442"), palette[6]}
	}
	var keys []string
	for _, r := range rows[:min(len(rows), len(palette))] {
		keys = append(keys, r.ID)
	}
	slices.Sort(keys)
	out := map[string]s.Color{}
	used := make([]bool, len(palette))
	for _, id := range keys {
		var h uint32
		for _, v := range id {
			h = h*31 + uint32(v)
		}
		i := int(h % uint32(len(palette)))
		for used[i] {
			i = (i + 1) % len(palette)
		}
		used[i] = true
		out[id] = scale[i]
	}
	return out
}

func metricValue(metric int, t usage.Totals) float64 {
	switch metric {
	case 1:
		return t.Cost
	case 2:
		return float64(t.Calls)
	}
	return float64(t.Tokens())
}

func metricText(metric int, v float64) string {
	if metric == 1 {
		return gui.PanelCost(v)
	}
	return compact(int(math.Round(v)))
}

func (p *panel) chart(l usageapi.Ledger, metric int, by string, provider, day *ui.Signal[string]) {
	ranked := func(src []usageapi.Share) []usageapi.Share {
		rows := slices.Clone(src)
		slices.SortStableFunc(rows, func(a, b usageapi.Share) int {
			return cmp.Compare(metricValue(metric, b.Totals), metricValue(metric, a.Totals))
		})
		return rows
	}
	rows := ranked(l.By[by])
	series := rows
	if len(l.ChartBy[by]) > 0 {
		series = ranked(l.ChartBy[by])
	}
	colors := colorsFor(series)
	columns(l, metric, by, series[:min(len(series), len(palette))], colors, day)
	if len(rows) == 0 {
		return
	}
	var sum float64
	for _, row := range rows {
		sum += metricValue(metric, row.Totals)
	}
	top := metricValue(metric, rows[0].Totals)
	ui.Column().Children(func() {
		for _, r := range rows {
			val, col := metricValue(metric, r.Totals), colors[r.ID]
			if !col.IsSet() {
				col = muted
			}
			name := cmp.Or(r.Name, r.ID, "—")
			item := ui.Column().Style(s.Padding(7, 8), s.Radius(6), s.Gap(4.5)).Tooltip(name)
			if by == "provider" && r.ID != "" {
				item.Style(hover).Role(ui.RoleButton).Focusable().Label(name).OnClick(func() { provider.Set(r.ID) })
			}
			item.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Height(17), s.Gap(7), s.FontSize(12)).Children(func() {
					ui.Box().Style(s.Size(8), s.Background(col), s.Radius(2))
					if by == "provider" {
						p.icon(cmp.Or(r.Icon, "generic"), 13)
					}
					ui.Text(name).Style(one, stretch, s.FontWeight(s.Medium))
					ui.Text(metricText(metric, val)).Style(s.FontWeight(s.Semibold))
				})
				ui.Row().Style(s.MarginLeft(15), s.Height(4)).Children(func() { meter(100*val/max(top, 1e-12), col, nil) })
				ui.Row().Style(s.MarginLeft(15), s.MinHeight(15), s.FontSize(10.5), s.TextColor(muted), s.Wrap(true)).Children(func() {
					text := []string{word("%d requests", r.Calls)}
					if metric == 1 {
						text = append(text, compact(r.Tokens())+" "+word("tokens"))
					} else if r.Calls > r.Unpriced {
						text = append(text, gui.PanelCost(r.Cost))
					}
					if sum > 0 {
						text = append(text, percent(100*val/sum))
					}
					ui.Text(strings.Join(text, " · "))
					if r.Errors > 0 {
						ui.Text(" · " + word("%s failed", compact(r.Errors))).Style(s.TextColor(bad))
					}
				})
			})
		}
	})
}

func columns(l usageapi.Ledger, metric int, by string, series []usageapi.Share, colors map[string]s.Color, day *ui.Signal[string]) {
	var peak float64
	for _, pt := range l.Series {
		peak = max(peak, metricValue(metric, pt.Totals))
	}
	if peak <= 0 {
		msg := "Nothing in this period"
		if metric == 1 {
			msg = "No known price for these requests"
		}
		ui.Box().Style(center, s.Height(124)).Children(func() { ui.Text(word(msg)).Style(s.FontSize(11), s.TextColor(muted)) })
		return
	}
	step := math.Pow(10, math.Floor(math.Log10(peak/3)))
	if peak > 12*step {
		step *= 5
	} else if peak > 6*step {
		step *= 2
	}
	if metric != 1 {
		step = math.Ceil(step)
	}
	steps := int(math.Ceil(peak/step - 1e-9))
	full := step * float64(steps)
	ticks := make([]*ui.TextLayout, steps+1)
	axis := s.Of(s.FontSize(10.5), s.TextColor(muted))
	left := float32(0)
	for i := range ticks {
		ticks[i] = ui.ShapeText(metricText(metric, step*float64(steps-i)), axis, 0)
		left = max(left, ticks[i].Width+6)
	}
	ui.Row().Style(s.Height(124), s.Padding(8, 6, 22, left)).Label(word("Usage trend")).Draw(func(pen *ui.Painter, r ui.Rect) {
		for i, t := range ticks {
			y := r.Y + 8 + 94*float32(i)/float32(steps)
			pen.Text(t, r.X+left-6-t.Width, y-t.Height/2, pen.Theme().Resolve(muted))
			var line ui.Path
			line.MoveTo(r.X+left, y).LineTo(r.X+r.W-6, y).Dash(0, 2, 3)
			pen.StrokePath(&line, 1, pen.Theme().Resolve(rail))
		}
	}).Children(func() {
		for i, pt := range l.Series {
			date := pt.Time.In(usage.Zone("")).Format(time.DateOnly)
			stamp := pt.Time.In(usage.Zone("")).Format("01/02")
			if l.Bucket == "hour" {
				stamp = fmt.Sprintf("%02s:00", pt.Label)
			}
			v := metricValue(metric, pt.Totals)
			label := stamp + " · " + metricText(metric, v)
			type segment struct {
				value float64
				color s.Color
			}
			var stack []segment
			rest := v
			for _, row := range series {
				part := pt.By[by][row.ID]
				n := []float64{float64(part.Tokens), part.Cost, float64(part.Calls)}[metric]
				if n > 0 {
					label += "\n" + cmp.Or(row.Name, row.ID) + " · " + metricText(metric, n)
					stack = append(stack, segment{n, colors[row.ID]})
					rest -= n
				}
			}
			if rest > 1e-9 {
				stack = append(stack, segment{rest, muted})
			}
			bar := ui.Box().Style(stretch, s.Height(s.Fill), s.Radius(3), s.Hover(s.Background(soft))).Tooltip(label)
			if l.Bucket == "day" && v > 0 {
				if date == l.Day {
					bar.Style(s.Background(rail))
				}
				bar.Role(ui.RoleButton).Focusable().Label(label).Style(s.Cursor(s.CursorPointer)).OnClick(func() {
					if day.Peek() == date {
						day.Set("")
					} else {
						day.Set(date)
					}
				})
			}
			var tick *ui.TextLayout
			if i%max(1, (len(l.Series)+5)/6) == 0 {
				tick = ui.ShapeText(stamp, axis, 0)
			}
			bar.Draw(func(pen *ui.Painter, r ui.Rect) {
				w := max(1, min(14, r.W*.68))
				x, y := r.X+r.W/2, r.Y+r.H
				for _, part := range stack {
					h := r.H * float32(part.value/full)
					y -= h
					pen.Fill(ui.Rect{X: x - w/2, Y: y, W: w, H: h}, pen.Theme().Resolve(part.color), 1)
				}
				if tick != nil {
					pen.Text(tick, x-tick.Width/2, r.Y+r.H+5, pen.Theme().Resolve(muted))
				}
			})
		}
	})
}

func heatmap(h usage.Heatmap, metric int) {
	end, err := time.Parse(time.DateOnly, h.To)
	if err != nil || len(h.Days) == 0 {
		return
	}
	const weeks = 26
	start := end.AddDate(0, 0, -(weeks-1)*7-(int(end.Weekday())+6)%7)
	since := start.Format(time.DateOnly)
	days := map[string]usage.Day{}
	var values []float64
	value := func(d usage.Day) float64 { return [...]float64{float64(d.Tokens), d.Cost, float64(d.Calls)}[metric] }
	for _, d := range h.Days {
		if v := value(d); v > 0 {
			values = append(values, v)
		}
		if d.Date >= since && d.Calls > 0 {
			days[d.Date] = d
		}
	}
	if len(days) == 0 {
		return
	}
	defer filememo.Hold()()
	slices.Sort(values)
	level := func(v float64) int {
		if v <= 0 || len(values) == 0 {
			return 0
		}
		high := values[len(values)-1]
		if len(values) < 8 {
			return max(1, int(math.Ceil(4*v/high-1e-9)))
		}
		for i := 1; i <= 3; i++ {
			if v < high && v <= values[i*len(values)/4] {
				return i
			}
		}
		return 4
	}
	shades := []s.Color{rail, ink("#dcd9fc", "#41445c"), ink("#b2abfa", "#626997"), ink("#8377ee", "#838fcb"), accent}
	ui.Column().Style(tile, s.Padding(10), s.Gap(8)).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(3)).Children(func() {
			ui.Text(word("Usage heatmap")).Style(s.FontSize(12), s.FontWeight(s.Semibold))
			ui.Spacer()
			ui.Text(word("Less")).Style(s.FontSize(10), s.TextColor(muted))
			for _, c := range shades {
				ui.Box().Style(s.Size(10), s.Radius(2), s.Background(c))
			}
			ui.Text(word("More")).Style(s.FontSize(10), s.TextColor(muted))
		})
		ui.Row().Style(s.Gap(3), s.Align(s.Start)).Children(func() {
			ui.Column().Style(s.Width(28), s.PaddingTop(16), s.Gap(3)).Children(func() {
				for i, key := range []string{"Mon", "", "Wed", "", "Fri", "", "Sun"} {
					if i%2 == 0 {
						ui.Text(word(key)).Style(s.FontSize(10), s.Height(11), s.TextColor(muted))
					} else {
						ui.Box().Style(s.Height(11))
					}
				}
			})
			for week := range weeks {
				mon := start.AddDate(0, 0, week*7)
				ui.Column().Style(stretch, s.Gap(3)).Children(func() {
					label := ""
					if mon.Day() <= 7 && week < weeks-1 {
						label = mon.Format(word("Jan"))
					}
					ui.Box().Style(s.Height(13)).Children(func() {
						if label != "" {
							ui.Text(label).Style(s.FontSize(10), s.Width(30), s.TextColor(muted))
						}
					})
					for n := range 7 {
						d := mon.AddDate(0, 0, n)
						if d.After(end) {
							break
						}
						key := d.Format(time.DateOnly)
						day := days[key]
						ui.Box().Style(s.Height(11), s.Radius(3), s.Background(shades[level(value(day))]), s.Hover(s.BorderWidth(1), s.BorderColor(fg))).Tooltip(key + " · " + word("%d requests", day.Calls) + "\n" + compact(day.Tokens) + " " + word("tokens") + " · " + gui.PanelCost(day.Cost))
					}
				})
			}
		})
	})
}
