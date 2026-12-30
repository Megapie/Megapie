//go:build !nogui

package tray

import (
	"cmp"
	"context"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/yetone/magpie/internal/gui"
	"github.com/yetone/magpie/internal/provider"
)

func (p *panel) allowances(focus string) {
	type request struct {
		provider, user string
		n              int
	}
	ask := ui.NewSignal(request{})
	cards := ui.NewAsync(ask.Get, func(ctx context.Context, r request) ([]provider.SubscriptionQuota, error) {
		return gui.PanelAllowances(ctx, focus, r.n > 0, r.provider, r.user), nil
	})
	reload := func(q provider.SubscriptionQuota) { ask.Set(request{q.Provider, q.User, ask.Peek().n + 1}) }
	p.reload[allowancesTab] = func() { reload(provider.SubscriptionQuota{}) }
	panelBody(func() { p.quotaList(cards.Get(), time.Now(), reload) })
}

func (p *panel) quotaList(qs []provider.SubscriptionQuota, now time.Time, reload func(provider.SubscriptionQuota)) {
	if len(qs) == 0 {
		p.age.Set("")
		emptyPanel("No allowances to show", "No allowance reported")
		link("View providers", func() { p.ShowMain("providers") })
		return
	}
	c := ui.Current()
	read := c.Now()
	p.onTab(allowancesTab, func() {
		update := func() {
			if minutes := int(c.Now().Sub(read) / time.Minute); minutes > 0 {
				p.age.Set(word("Updated %d min ago", minutes))
			} else {
				p.age.Set(word("Updated just now"))
			}
		}
		update()
		whileVisible(time.Minute, update)
	})
	for i, q := range qs {
		if i == 0 || qs[i-1].Provider != q.Provider || qs[i-1].From != q.From || qs[i-1].Plan != q.Plan {
			top := 0
			if i > 0 {
				top = 5
			}
			ui.Row().Style(s.Height(17), s.MarginTop(top), s.Align(s.Center), s.Gap(8), s.TextColor(muted)).Children(func() {
				p.icon(q.Icon, 14)
				name := cmp.Or(q.Name, q.Provider)
				if q.From != "" {
					name += " · " + q.From
				}
				ui.Text(strings.ToUpper(name)).Style(stretch, one, s.FontSize(10.5), s.FontWeight(s.Medium), s.LetterSpacing(.735)).Tooltip(name)
				if q.Plan != "" {
					ui.Text(q.Plan).Style(s.FontSize(12), one, s.MaxWidth(160), s.MarginRight(17))
				}
			})
		}
		show := ui.NewSignal(false)
		who := cmp.Or(q.Alias, q.User, q.Name, q.Provider)
		gotoQuota := func() { p.ShowMain(gui.QuotaView(provider.QuotaCardID(q))) }
		ui.Column().Style(tile, s.Padding(10, 12), s.Gap(6)).OnHover(show.Set).Children(func() {
			ui.Row().Style(s.Align(s.Center), s.Gap(4), s.Height(18)).Children(func() {
				ui.Text(who).Style(one, s.FontSize(12.5), s.Cursor(s.CursorPointer), s.Hover(s.TextColor(accent))).Tooltip(cmp.Or(q.User, who)).Role(ui.RoleButton).Focusable().OnClick(gotoQuota)
				if !strings.HasPrefix(q.Provider, "spend:") {
					label := word("Refresh") + " " + who
					button(label, func() { reload(q) }).Tooltip(label).Style(s.Size(18), s.NoShrink(true), s.Opacity(func() float32 {
						if show.Get() {
							return 1
						}
						return 0
					}), s.FocusVisible(s.Opacity(1))).Children(func() { ui.Icon(refreshIcon).Style(s.Size(12), s.TextColor(muted)) })
				}
			})
			if q.Error != "" {
				msg := word("Allowance unavailable — hover for why")
				if q.ReadWhenAsked {
					msg = q.Error
				}
				ui.Text(msg).Style(s.TextColor(muted), s.FontSize(11), s.MinHeight(15)).Tooltip(q.Error)
				return
			}
			if len(q.Windows) == 0 && q.Balance == "" {
				ui.Text(word("No allowance reported")).Style(s.TextColor(muted), s.FontSize(11))
			}
			quotaMeters(q, now)
			if q.Balance != "" {
				ui.Text(word("Balance")+" · "+q.Balance).Style(s.FontSize(11), s.TextColor(detail))
			}
			if q.AsOf != nil {
				ui.Text(word("as of %s, couldn't be read just now", q.AsOf.Local().Format(word("Jan 2 15:04")))).Style(s.TextColor(muted), s.FontSize(11)).Tooltip(q.ReadError)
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
	if prefix, t, ok := strings.Cut(clock, " "); ok {
		clock = word(prefix) + " " + t
	}
	d := at.Sub(now)
	left := word("in %d min", max(1, int(d.Round(time.Minute)/time.Minute)))
	if d >= 24*time.Hour {
		left = word("in %d days", int(d.Round(24*time.Hour)/(24*time.Hour)))
	} else if d >= time.Hour {
		left = word("in %d hours", int(d.Round(time.Hour)/time.Hour))
	}
	return clock + " · " + left
}

func quotaMeters(q provider.SubscriptionQuota, now time.Time) {
	type row struct {
		w                  provider.QuotaWindow
		name, value, reset string
	}
	var rows []row
	var names, resets, pcts float32
	style := s.FontSize(11)
	width := func(t string) float32 { return float32(math.Ceil(float64(ui.ShapeText(t, style, 0).Width))) }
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
			if w.Used > 0 || w.Period == 0 || (w.ResetsAt.Sub(start)-time.Duration(w.Period)*time.Second).Abs() >= 10*time.Minute {
				item.reset = resetLabel(*w.ResetsAt, now)
			}
		case w.Period > 0:
			item.reset = word("Not started")
			if w.Used > 0 {
				item.reset = word("Reset time not known")
			}
		}
		rows = append(rows, item)
		names = max(names, width(item.name))
		resets = max(resets, width(item.reset))
		if item.value == "" {
			pcts = max(pcts, width(percent(w.Used))+1)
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
			ui.Text(percent(w.Used)).Style(s.Width(pcts), s.FontWeight(s.Semibold), s.TextAlign(s.End), one, s.NoShrink(true))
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
