//go:build !nogui

package tray

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/magpie/internal/gui"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func (p *panel) allowances(focus string) {
	c := ui.Current()
	ctx, cancel := context.WithCancel(context.Background())
	ui.OnCleanup(cancel)
	cards, source := ui.NewAsyncSource[[]provider.SubscriptionQuota]()
	state := p.refresh[allowancesTab]
	read := func(q provider.SubscriptionQuota, manual bool) {
		if state.Peek().busy {
			return
		}
		id := provider.QuotaCardID(q)
		if manual {
			state.Set(refreshing(id))
		} else {
			state.Set(refreshState{busy: true})
		}
		go func() {
			if !manual {
				if previous := gui.CachedPanelAllowances(focus); len(previous) > 0 {
					c.Post(func() {
						source.Resolve(previous)
						state.Set(refreshing(""))
					})
				}
			}
			if ctx.Err() != nil {
				return
			}
			next, err := gui.PanelAllowances(ctx, focus, manual, q.Provider, q.User)
			c.Post(func() {
				if ctx.Err() != nil {
					return
				}
				r := allowanceResult(next, id, manual, err)
				if err != nil && len(next) == 0 {
					source.Stale(errors.New(r.message))
				} else {
					source.Resolve(next)
				}
				state.Set(r)
			})
		}()
	}
	reload := func(q provider.SubscriptionQuota) { read(q, true) }
	p.reload[allowancesTab] = func() { reload(provider.SubscriptionQuota{}) }
	source.OnRetry(p.reload[allowancesTab])
	read(provider.SubscriptionQuota{}, false)
	panelBody(func() { p.quotaList(cards.Get(), reload) })
}

func allowanceResult(cards []provider.SubscriptionQuota, id string, manual bool, err error) refreshState {
	if errors.Is(err, context.DeadlineExceeded) {
		return refreshState{failed: true, card: id, message: word("Refresh timed out")}
	}
	if err != nil {
		return refreshState{failed: true, card: id, message: word("Refresh failed")}
	}
	if !manual {
		return refreshState{}
	}
	r := refreshState{card: id, message: word("Allowances refreshed")}
	for _, q := range cards {
		if id != "" && provider.QuotaCardID(q) != id {
			continue
		}
		if q.Error == "" && q.ReadError == "" {
			continue
		}
		if id != "" {
			return refreshState{failed: true, card: id, message: word("Refresh failed")}
		}
		name := cmp.Or(q.Name, q.Provider)
		if gui.TrayRenewal(q) || q.ReadWhenAsked && q.ReadError == "" {
			r = refreshState{failed: true, card: provider.QuotaCardID(q), message: word("Refresh %s separately", name)}
			continue
		}
		if !q.ReadDeferred || q.ReadError != "" {
			return refreshState{failed: true, card: provider.QuotaCardID(q), message: word("Refresh failed") + " · " + name}
		}
	}
	return r
}

func (p *panel) quotaClock(qs []provider.SubscriptionQuota, read time.Time) *ui.Signal[time.Time] {
	c := ui.Current()
	clock := ui.NewSignal(read)
	next := read
	p.onTab(allowancesTab, func() {
		if now := c.Now(); !now.Before(next) {
			clock.Set(now)
		}
		ui.Watch(clock.Get, func(now, _ time.Time) {
			minutes := int(now.Sub(read) / time.Minute)
			if minutes > 0 {
				p.age.Set(word("Checked %d min ago", minutes))
			} else {
				p.age.Set(word("Checked just now"))
			}
			next = read.Add(time.Duration(minutes+1) * time.Minute)
			for _, q := range qs {
				for _, w := range q.Windows {
					if at := w.ResetsAt; at != nil && at.After(now) && at.Before(next) {
						next = *at
					}
				}
			}
			ui.OnCleanup(c.After(next.Sub(c.Now()), func() { clock.Set(c.Now()) }))
		})
	})
	return clock
}

func (p *panel) quotaList(qs []provider.SubscriptionQuota, reload func(provider.SubscriptionQuota)) {
	if len(qs) == 0 {
		p.age.Set("")
		emptyPanel("No allowances to show", "No allowance reported")
		link("View providers", func() { p.ShowMain("providers") })
		return
	}
	read := ui.Current().Now()
	clock := p.quotaClock(qs, read)
	lang := gui.TrayLanguage(settings.Ref().Lang)
	for i, q := range qs {
		if i == 0 || qs[i-1].Provider != q.Provider || qs[i-1].From != q.From || qs[i-1].Plan != q.Plan {
			top := 0
			if i > 0 {
				top = 5
			}
			ui.Row().Style(s.Height(17), s.MarginTop(top), s.Align(s.Center), s.Gap(8), s.TextColor(muted)).Children(func() {
				p.icon(q.Icon, 14)
				name := cmp.Or(q.Name, q.Provider)
				if q.From != "" && q.From != name && !strings.HasSuffix(name, " · "+q.From) {
					name += " · " + q.From
				}
				ui.Text(strings.ToUpper(name)).Style(stretch, one, s.FontSize(10.5), s.FontWeight(s.Medium), s.LetterSpacing(.735)).Tooltip(name)
				if q.Plan != "" {
					ui.Text(q.Plan).Style(s.FontSize(12), one, s.MaxWidth(160), s.MarginRight(17))
				}
			})
		}
		show := ui.NewSignal(false)
		renew := gui.TrayRenewal(q)
		retry := func() { reload(q) }
		who := cmp.Or(q.Alias, q.User, q.Name, q.Provider)
		gotoQuota := func() { p.ShowMain(gui.QuotaView(provider.QuotaCardID(q))) }
		ui.Column().Style(tile, s.Padding(10, 12), s.Gap(6)).OnHover(show.Set).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Height(18)).Children(func() {
				ui.Text(who).Style(one, s.FontSize(12.5), s.Cursor(s.CursorPointer), s.Hover(s.TextColor(accent))).Tooltip(cmp.Or(q.User, who)).Role(ui.RoleButton).Focusable().OnClick(gotoQuota)
				if !strings.HasPrefix(q.Provider, "spend:") {
					label := word("Refresh") + " " + who
					p.refreshButton(label, provider.QuotaCardID(q), retry, func() bool {
						return q.Error != "" || q.ReadError != "" || show.Get()
					})
				}
			})
			if q.Error != "" && !renew {
				msg := word("Allowance unavailable — hover for why")
				if q.ReadWhenAsked {
					msg = q.Error
				}
				ui.Text(msg).Style(s.TextColor(muted), s.FontSize(11), s.MinHeight(15)).Tooltip(q.Error)
				return
			}
			if !renew && len(q.Windows) == 0 && q.Balance == "" {
				ui.Text(word("No allowance reported")).Style(s.TextColor(muted), s.FontSize(11))
			}
			if slices.ContainsFunc(q.Windows, func(w provider.QuotaWindow) bool { return w.ResetsAt != nil }) {
				q.ReadAt = cmp.Or(q.ReadAt, q.AsOf, &read)
				ui.Dynamic(func() { quotaMeters(q, clock.Get()) })
			} else {
				quotaMeters(q, read)
			}
			if q.Balance != "" {
				ui.Text(word("Balance")+" · "+q.Balance).Style(s.FontSize(11), s.TextColor(detail))
			}
			if q.AsOf != nil {
				ui.Text(gui.TrayReadingTime(lang, q)).Style(s.TextColor(muted), s.FontSize(11)).Tooltip(q.ReadError)
			}
			if renew {
				label := word("Refresh to have agy renew its sign-in and read this allowance")
				button(label, retry).Disabled(func() bool { return p.refresh[allowancesTab].Get().busy }).Style(s.Justify(s.Start), s.MinHeight(19)).Children(func() {
					ui.Text(label).Style(s.FontSize(11.5), s.TextColor(accent))
				})
			} else if q.ReadError != "" && q.AsOf == nil {
				ui.Text(word("Refresh failed")).Style(s.FontSize(11), s.TextColor(warn)).Tooltip(q.ReadError)
			}
		})
	}
}

func windowName(w provider.QuotaWindow) string {
	if w.Group {
		return w.Name
	}
	span := ""
	var words []string
	for _, part := range strings.Split(w.Name, " · ") {
		switch strings.ToLower(part) {
		case "day", "daily", "today":
			span = "1d"
		case "week", "weekly", "this week":
			span = "7d"
		case "month", "monthly", "this month":
			span = "1mo"
		default:
			u := strings.ToLower(strings.ReplaceAll(part, " ", ""))
			n := strings.TrimLeft(u, "0123456789")
			unit := map[string]string{"m": "m", "min": "m", "minute": "m", "h": "h", "hr": "h", "hour": "h", "d": "d", "day": "d", "w": "w", "wk": "w", "week": "w", "mo": "mo", "month": "mo"}[strings.TrimSuffix(n, "s")]
			if unit != "" && n != u {
				span = strings.TrimSuffix(u, n) + unit
			} else {
				words = append(words, word(part))
			}
		}
	}
	if w.Period > 0 && span == "" {
		if w.Period < 3600 {
			span = fmt.Sprintf("%dm", w.Period/60)
		} else if w.Period < 86400 {
			span = fmt.Sprintf("%dh", w.Period/3600)
		} else {
			span = fmt.Sprintf("%dd", w.Period/86400)
		}
	}
	if span != "" {
		words = append(words, span)
	}
	return strings.Join(words, " · ")
}

func resetLabel(at, now time.Time) string {
	if !at.After(now) {
		return word("Reset time passed")
	}
	clock := provider.ResetClock(at, now)
	if strings.Count(clock, " ") == 2 {
		clock = at.Local().Format(word("Jan 2 15:04"))
	} else if prefix, t, ok := strings.Cut(clock, " "); ok {
		clock = word(prefix) + " " + t
	}
	minutes := max(1, int(at.Sub(now).Round(time.Minute)/time.Minute))
	if minutes < 60 {
		return clock + " · " + word("in %dm", minutes)
	}
	hours := (minutes + 30) / 60
	if hours < 48 {
		return clock + " · " + word("in %dh", hours)
	}
	return clock + " · " + word("in %dd", (hours+12)/24)
}

func quotaMeters(q provider.SubscriptionQuota, now time.Time) {
	type row struct {
		w                  provider.QuotaWindow
		name, value, reset string
	}
	var rows []row
	var names, resets, pcts float32
	style := s.FontSize(11)
	pct := s.Of(style, s.FontWeight(s.Semibold))
	width := func(t string, font s.Attr) float32 {
		return float32(math.Ceil(float64(ui.Current().ShapeText(t, font, 0).Width)))
	}
	for _, w := range q.Windows {
		if w.ModelsOff {
			continue
		}
		item := row{w: w, name: windowName(w)}
		switch {
		case w.Unlimited:
			item.value = word("Unlimited")
		case w.NotReadSince != nil:
			item.value = word("reset at %s, not read since", provider.ResetClock(*w.NotReadSince, now))
		case w.Balance != nil:
			item.value = provider.WalletText(*w.Balance, w.Unit, w.BalanceText)
		case w.Text || (w.Display != "" && w.Used == 0 && w.Limit == 0):
			item.value = word(cmp.Or(w.Display, "No allowance reported"))
		case w.ResetsAt != nil:
			start := now
			if q.ReadAt != nil {
				start = *q.ReadAt
			}
			if w.ResetsAt.After(start) && !now.Before(*w.ResetsAt) {
				item.value = word("reset at %s, not read since", provider.ResetClock(*w.ResetsAt, now))
			} else if w.Used > 0 || w.Period == 0 || (w.ResetsAt.Sub(start)-time.Duration(w.Period)*time.Second).Abs() >= 10*time.Minute {
				item.reset = resetLabel(*w.ResetsAt, now)
			}
		case w.Period > 0:
			item.reset = word("Not started")
			if w.Used > 0 {
				item.reset = word("Reset time not known")
			}
		}
		rows = append(rows, item)
		names = max(names, width(item.name, style))
		resets = max(resets, width(item.reset, style))
		if item.value == "" {
			pcts = max(pcts, width(percent(w.Used), pct)+1)
		}
	}
	for _, item := range rows {
		w := item.w
		tip := w.Name + " · " + cmp.Or(item.value, word("%s used", percent(w.Used)))
		if w.ResetsAt != nil {
			tip += "\n" + w.ResetsAt.Local().Format(time.DateTime)
		}
		if w.Limit > 0 {
			tip += " · " + w.Count(false)
		}
		ui.Row().Style(s.Height(15), s.Gap(8), s.Align(s.Center), style, s.TextColor(detail)).Tooltip(tip).Children(func() {
			ui.Text(item.name).Style(s.Width(min(names+1, 144)), one)
			if item.value != "" {
				ui.Text(item.value).Style(stretch, one)
				return
			}
			col := accent
			if w.Used >= 90 {
				col = warn
			}
			meter(w.Used, col, func(pen *ui.Painter, r ui.Rect) {
				mark := func(f float64, col s.Color) {
					x := r.X + r.W*float32(max(0, min(f, 1)))
					pen.Line(x, r.Y-2, x, r.Y+6, 1, pen.Theme().Resolve(col))
				}
				if w.StartsAt != nil && w.ResetsAt != nil && w.ResetsAt.After(*w.StartsAt) {
					mark(float64(now.Sub(*w.StartsAt))/float64(w.ResetsAt.Sub(*w.StartsAt)), muted)
				}
				if w.Marker != nil {
					mark(*w.Marker/100, fg)
				}
			})
			ui.Text(percent(w.Used)).Style(pct, one, s.MinWidth(pcts), s.TextAlign(s.End), s.NoShrink(true))
			if resets > 0 {
				ui.Text(item.reset).Style(s.Width(min(resets, 152)), s.TextAlign(s.End), s.TextColor(muted), one)
			}
		})
	}
}

func percent(v float64) string { return strconv.Itoa(int(math.Round(min(100, max(0, v))))) + "%" }

func meter(value float64, col s.Color, marks func(*ui.Painter, ui.Rect)) {
	bar := ui.Box().Style(stretch, s.Height(4), s.Radius(2), s.Background(rail))
	bar.Children(func() {
		ui.Box().Style(s.Height(4), s.Width(s.Percent(float32(min(100, max(0, value))))), s.Background(col), s.Radius(2))
	})
	if marks != nil {
		bar.DrawOver(marks)
	}
}
