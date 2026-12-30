package catalog

import "time"

// Peak names the hours a list price is the off-peak price of: a call made
// in them is billed at PeakFactor times it. DeepSeek bills its models at
// half price off-peak, and models.dev lists that half as the price, with a
// multiplier for the peak hours its api.json leaves out
// (providers/deepseek/models/deepseek-flash.toml: "Base prices below are
// off-peak; the multiplier doubles them at peak"). Empty: the price holds
// at every hour.
type Peak string

const (
	// PeakDeepSeek is DeepSeek's own: 01:00 to 04:00 and 06:00 to 10:00
	// UTC, Monday to Friday, never on a Chinese public holiday
	// (https://api-docs.deepseek.com/quick_start/pricing)
	PeakDeepSeek Peak = "deepseek"
	// PeakWeekdays is the same hours on every weekday, holidays too: what
	// Command Code (https://commandcode.ai/docs/resources/pricing-limits)
	// and OpenCode Go (https://opencode.ai/docs/go) bill DeepSeek's models
	// at, neither of which names a holiday
	PeakWeekdays Peak = "weekdays"
	// PeakOllama is Ollama Cloud's: 12:00 to 18:00 UTC, Monday to Friday
	// (https://ollama.com/pricing: off-peak outside 12:00 and 18:00 UTC on
	// weekdays, and all of Saturday and Sunday), where its
	// off-peak rows are half its peak ones and models.dev lists the
	// off-peak row as the price. It names no holiday.
	PeakOllama Peak = "ollama"
)

// Peaks are every Peak a price can carry, but none.
var Peaks = []Peak{PeakDeepSeek, PeakWeekdays, PeakOllama}

// PeakFactor is what a call in the peak hours costs, times the off-peak
// list price: DeepSeek's off-peak rates are half its peak rates, and so
// are Ollama Cloud's.
const PeakFactor = 2

// At is whether a call made at t is in the peak hours. A zero time, a
// call whose time isn't known, is not.
func (k Peak) At(t time.Time) bool {
	if k == "" || t.IsZero() {
		return false
	}
	u := t.UTC()
	if wd := u.Weekday(); wd == time.Saturday || wd == time.Sunday {
		return false
	}
	in := false
	for _, w := range k.Hours() {
		in = in || u.Hour() >= w[0] && u.Hour() < w[1]
	}
	if !in {
		return false
	}
	// the peak hours are 09:00 to 18:00 in China, so a holiday's date is
	// the same in UTC
	return k != PeakDeepSeek || !cnHoliday(u)
}

// Hours are the peak hours of a weekday, in UTC: each from its first hour
// to the hour it ends at. Saturday and Sunday have none, and DeepSeek's
// own (PeakDeepSeek) none on a Chinese public holiday either.
func (k Peak) Hours() [][2]int {
	switch k {
	case "":
		return nil
	case PeakOllama:
		return [][2]int{{12, 18}}
	}
	return [][2]int{{1, 4}, {6, 10}}
}

// Changes are the next n times after t that At changes, from peak to
// off-peak or back, holidays counted: each on the hour. None for no peak
// hours, and fewer than n if the next 40 days have fewer.
func (k Peak) Changes(t time.Time, n int) []time.Time {
	if k == "" || t.IsZero() {
		return nil
	}
	var out []time.Time
	was := k.At(t)
	for h, end := t.Truncate(time.Hour).Add(time.Hour), t.Add(40*24*time.Hour); len(out) < n && !h.After(end); h = h.Add(time.Hour) {
		if now := k.At(h); now != was {
			out, was = append(out, h), now
		}
	}
	return out
}

// In is the price a call made at t is billed at: PeakFactor times this one
// in its peak hours, else this one. The price it gives holds at every hour.
func (p Price) In(t time.Time) Price {
	if !p.Peak.At(t) {
		p.Peak = ""
		return p
	}
	return p.AtPeak()
}

// AtPeak is the price a call made in p's peak hours is billed at:
// PeakFactor times p, holding at every hour. A price with no peak hours is
// itself. In gives it for a call whose time is known; a sum of calls of
// which some were made in the peak hours (the Sessions page's) prices
// those at it.
func (p Price) AtPeak() Price {
	if p.Peak == "" {
		return p
	}
	p = p.Times(PeakFactor)
	p.Peak = ""
	return p
}

// cnHolidays are the days off of China's public holidays, as the State
// Council's notice for each year lists them (a weekend day inside a break
// is a day off already, and a weekend day worked in exchange stays a
// weekend day for DeepSeek, whose peak is Monday to Friday). It needs a
// year added each November, when the notice for the next year comes out.
// Dates are inclusive. Split a break that spans two months at month end.
var cnHolidays = map[int][]struct {
	month       time.Month
	first, last int
}{
	// 国务院办公厅关于2026年部分节假日安排的通知, 2025-11-04
	// (https://www.news.cn/politics/20251104/88bcffd88ae249e58c699b8772548e3d/c.html)
	2026: {
		{time.January, 1, 3},
		{time.February, 15, 23},
		{time.April, 4, 6},
		{time.May, 1, 5},
		{time.June, 19, 21},
		{time.September, 25, 27},
		{time.October, 1, 7},
	},
	// 国务院办公厅关于2027年部分节假日安排的通知, 2026-11-05
	// (https://www.forestry.gov.cn/lyj/1/szxx/20261105/695102.html)
	2027: {
		{time.January, 1, 3},
		{time.February, 5, 13},
		{time.April, 3, 5},
		{time.May, 1, 5},
		{time.June, 9, 9},
		{time.September, 15, 15},
		{time.October, 1, 7},
	},
}

func cnHoliday(t time.Time) bool {
	y, m, d := t.In(chinaTime).Date()
	for _, h := range cnHolidays[y] {
		if m == h.month && d >= h.first && d <= h.last {
			return true
		}
	}
	return false
}

// chinaTime is China's time, UTC+8 all year: a fixed zone, so it doesn't
// depend on the system's zone database (Windows has none Go can read).
var chinaTime = time.FixedZone("CST", 8*60*60)
