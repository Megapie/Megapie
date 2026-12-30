package provider

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/plugin/compat/agy"
)

var (
	// resetsWords: Claude Code's "usage limit reached|<when it resets>".
	resetsWords = lazyre.New(`(?i)limit reached\|(\d{10})\b`)
	// resetsWhen: a 429 that says in words when the account is back, as
	// WorkBuddy's do in both its builds (#1669): "将在 2026-10-11 20:16:02
	// UTC+8重置", "your usage will reset at 2026-10-11 12:37:53 UTC+8, ...".
	// Volcengine Ark's monthly one writes its time as Go prints one, the
	// offset as four digits and the zone's name after it (#3251 CNife,
	// #3276 wyx1818): "It will reset at 2026-10-25 23:59:59 +0800 CST.";
	// the offset is read, the name (CST is more than one zone) isn't.
	// Only the reset phrasing right beside a whole date and time with its
	// offset is read, and the offset must be followed by what follows it
	// there (重置, or a comma or full stop), so a refusal cut short after
	// "UTC", "UTC+" or Ark's "+0800" isn't read as UTC: another vendor's
	// date in passing ("deprecated on …"), or one with no offset, is not a
	// reset time. The offset may sit in brackets, as WorkBuddy's China
	// build writes it since November (taoxiaoxin on Discord: "将在
	// 2026-11-06 17:13:04 (UTC+8) 重置"): unread, the refusal rested the
	// whole account a quarter of an hour as out of quota.
	resetsWhen = lazyre.New(`(?i)(?:\bresets? at|将在|将于)\s*(\d{4})-(\d{1,2})-(\d{1,2})[ T](\d{1,2}):(\d{2}):(\d{2})\s*[(（]?\s*(?:(?:UTC|GMT)([+-])(\d{1,2})(?::?(\d{2}))?|([+-])(\d{2})(\d{2}) (?-i:[A-Z]{2,5}))\s*[)）]?(?:\s*(?:重置|[,.;，。；]))`)
	// resetsDated: a refusal that writes when it is back as a date and a
	// time of day in UTC, the date in words or as digits: Token Harbor's
	// "Your next rolling 7-day period starts on 8 Dec 2026 at 12:56 UTC"
	// (Boss_Xiaoyin on X), "resets on December 8, 2026 at 12:56 UTC",
	// "renews on 2026-12-08 12:56 UTC". Only beside a word for coming
	// back (resets, renews, refreshes, or a period, window, allowance,
	// quota, limit or cycle that starts or begins), and only with UTC,
	// GMT or Z after the time, with or without an offset after it: a date
	// in passing, or a time with no zone, is no reset (resetsWhen). Like
	// resetsWhen, the zone must be followed by something (a full stop, a
	// quote), so a refusal cut short after "UTC" or in "UTC+8" is not read
	// as UTC.
	resetsDated = lazyre.New(`(?i)\b(?:resets?|renews?|refresh(?:es)?|(?:period|window|allowance|quota|limit|cycle)\s+(?:starts?|begins?))\s+(?:on|at)\s+(?:(?:mon|tue|wed|thu|fri|sat|sun)[a-z]*\.?,?\s+)?(?:(\d{1,2})\s+([a-z]{3,9})\.?,?\s+(\d{4})|([a-z]{3,9})\.?\s+(\d{1,2})(?:st|nd|rd|th)?,?\s+(\d{4})|(\d{4})-(\d{1,2})-(\d{1,2}))(?:\s*,?\s*at\s+|\s*,\s*|\s+|T)(\d{1,2}):(\d{2})(?::(\d{2}))?\s*(?:UTC|GMT|Z)\b(?:\s*([+-])(\d{1,2})(?::?(\d{2}))?)?[^\w+\-:]`)
	// monthlyWords: a refusal that says the allowance it used up is a
	// month's, as Ark's does ("You have exceeded the monthly usage quota")
	// and Zhipu's 1310 ("Weekly/Monthly Limit Exhausted"): the reset time
	// it writes can honestly be weeks off (longestSaid).
	monthlyWords = lazyre.New(`(?i)\bmonthly\b|月度|每月|本月`)
	// clineFreeLimit: Cline's refusal of a free model whose day's allowance
	// is used up, 429 "Daily free limit reached on model deepseek/deepseek-
	// v4-flash. Try again in 23h 59m", as its own clients read it (cline/
	// cline sdk/packages/llms/src/providers/errors.ts,
	// isClineFreeModelLimitMessage, which tells the user to pick another
	// model): the limit is that model's, and the model alone rests
	// (#1398, wuasakura)
	clineFreeLimit = lazyre.New(`(?i)free limit reached on model`)
	// tryAgainIn: how long Cline's free-model refusal says until it is
	// back ("Try again in 23h 59m"), in the units resetsInWords reads
	tryAgainIn = lazyre.New(`(?i)\btry again in (?:(\d+)\s*d(?:ays?)?\b\s*)?(?:(\d+)\s*h(?:ours?|rs?)?\b\s*)?(?:(\d+)\s*m(?:in(?:utes?|s)?)?\b)?`)
)

func HasResetTime(words []byte) bool {
	return resetsWhen.Match(words) || zhipuResetTime.Match(words) || resetsDated.Match(words)
}

func MonthlyLimit(words []byte) bool {
	return monthlyWords.Match(words)
}

// ResetFields is how long until a used-up ChatGPT account is back, as its
// refusal says: {"error":{"type":"usage_limit_reached","resets_at":<unix>,
// "resets_in_seconds":<n>}}. A stream's error frame is kept as its error
// object alone (holdWriter.errBody), so the same members on the body
// itself count too: doubao-work ends a stream begun with reasoning with
// {"error":{"status":429,"resets_at":<the 1st of next month>}}, and read
// only under "error" that rest was the 15 minutes guessed for no word of
// a reset (aaron0x10 on X). Zero when it doesn't say.
func ResetFields(body []byte, now time.Time) time.Duration {
	type said struct {
		At int64 `json:"resets_at"`
		In int64 `json:"resets_in_seconds"`
	}
	var e struct {
		Error said `json:"error"`
		said
	}
	if json.Unmarshal(body, &e) != nil {
		return 0
	}
	for _, s := range []said{e.Error, e.said} {
		if t := time.Unix(s.At, 0); s.At > 0 && t.After(now) {
			return t.Sub(now)
		}
		if s.In > 0 {
			return time.Duration(s.In) * time.Second
		}
	}
	return 0
}

// ResetDelay reads the structured response and the normalized words from
// the same failed request, including errors carried in a stream.
func ResetDelay(body, words []byte, now time.Time) time.Duration {
	if m := resetsWords.FindSubmatch(body); m != nil {
		if n, _ := strconv.ParseInt(string(m[1]), 10, 64); time.Unix(n, 0).After(now) {
			return time.Unix(n, 0).Sub(now)
		}
	}
	if d := ResetFields(body, now); d > 0 {
		return d
	}
	if d := WrittenReset(words, now); d > 0 {
		return d
	}
	if d := ZhipuReset(words, now); d > 0 {
		return d
	}
	return ResetInterval(words)
}

// zhipuResetTime: Zhipu's 1308 and 1310 (Z.ai and bigmodel.cn, GLM Coding
// Plan), as its error code pages give them: "Usage limit reached for 5
// hour. Your limit will reset at 2026-09-22 01:18:11", "Weekly/Monthly
// Limit Exhausted. Your limit will reset at …", "已达到 5 小时的使用上限。
// 您的限额将在 … 重置". The time has no zone; it is Beijing's (a 1308
// received at 2026-09-21T17:17:32Z said 01:18:11, 39 seconds later read as
// UTC+8, 8 hours later as UTC). Read with resetsWhen's offset alone, it was
// not read at all, and the key rested a quarter of an hour, not until the
// time Z.ai named (Player on Discord: "reset at 2026-10-15 20:12", "not
// asked again before 17:12"). Only these words, then a whole date and a
// time to the minute at least, with no digit, colon or zone after it.
var zhipuResetTime = lazyre.New(`(?:\bYour limit will reset at|您的限额将在)\s*(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2}))?(\s*\S{0,3})`)

// zhipuZone is the zone Zhipu writes its reset times in.
var zhipuZone = time.FixedZone("UTC+8", 8*3600)

// ZhipuReset is how long until the time a Zhipu 1308 or 1310 names
// (zhipuResetTime), read in Beijing's time. Zero when there is none, it isn't
// a real date, it is written with a zone of its own (WrittenReset reads
// those), it has passed, or it is further off than longestSaid.
func ZhipuReset(words []byte, now time.Time) time.Duration {
	m := zhipuResetTime.FindSubmatch(words)
	if m == nil {
		return 0
	}
	// cut in its seconds ("20:12:1"), or a zone after it: not this form
	if after := bytes.TrimLeft(m[7], " "); len(after) > 0 && (after[0] >= '0' && after[0] <= '9' || after[0] == ':' || after[0] == '+' || after[0] == '-' || bytes.HasPrefix(bytes.ToUpper(after), []byte("UTC")) || bytes.HasPrefix(bytes.ToUpper(after), []byte("GMT")) || after[0] == 'Z') {
		return 0
	}
	n := make([]int, 6)
	for i, g := range m[1:7] {
		if len(g) > 0 {
			n[i], _ = strconv.Atoi(string(g))
		}
	}
	y, mo, d, h, mi, sec := n[0], n[1], n[2], n[3], n[4], n[5]
	return resetDate(words, now, y, mo, d, h, mi, sec, zhipuZone)
}

// resetsInWords: a refusal that says how long until it is back in days,
// hours and minutes, as Factory's 402 does: "You've reached your weekly
// standard usage limit (resets in 0h 19min)" (#1979). At least one of
// them, each a number and its unit, and nothing else between.
var resetsInWords = lazyre.New(`(?i)\bresets? in (?:(\d+)\s*d(?:ays?)?\b\s*)?(?:(\d+)\s*h(?:ours?|rs?)?\b\s*)?(?:(\d+)\s*m(?:in(?:utes?|s)?)?\b)?`)

func ResetInterval(words []byte) time.Duration {
	if d := spanWritten(resetsInWords.FindSubmatch(words)); d > 0 {
		return d
	}
	if d := agy.ResetAfter(words); d > 0 && d <= longestWritten {
		return d
	}
	return soonWritten(words)
}

// soonWords: a refusal that says in seconds, or in Chinese minutes, how
// long until it is back: "try again in 30 seconds", "retry after 20s",
// "resets in 45 secs", "请 1 分钟后重试", "30秒后再试". The English minutes,
// hours and days are resetsInWords' and tryAgainIn's.
var soonWords = lazyre.New(`(?i)\b(?:resets? (?:in|after)|try again in|retry (?:in|after))\s*(\d+(?:\.\d+)?)\s*(?:s|secs?|seconds?)\b|(\d+)\s*(秒|分钟)钟?\s*(?:之?后)`)

// soonWritten is the seconds, or Chinese minutes, a refusal says until it
// is back (soonWords). Zero when it doesn't say.
func soonWritten(body []byte) time.Duration {
	m := soonWords.FindSubmatch(body)
	switch {
	case m == nil:
		return 0
	case len(m[1]) > 0:
		n, _ := strconv.ParseFloat(string(m[1]), 64)
		return time.Duration(n * float64(time.Second))
	}
	n, _ := strconv.Atoi(string(m[2]))
	if string(m[3]) == "分钟" {
		return time.Duration(n) * time.Minute
	}
	return time.Duration(n) * time.Second
}

// BackIn is how long a refusal says in words until it is back: ResetInterval,
// or a "try again in" (tryAgainIn). Zero when it doesn't say.
func BackIn(words []byte) time.Duration {
	if d := ResetInterval(words); d > 0 {
		return d
	}
	return spanWritten(tryAgainIn.FindSubmatch(words))
}

// dailyModelLimit says p, a provider whose requests reach Cline's API,
// was refused for one free model's own daily limit (clineFreeLimit).
func (p *Provider) dailyModelLimit(words []byte) bool {
	return p.ClinePinnable() && clineFreeLimit.Match(words)
}

// ModelResetDelay is how long Cline's free-model refusal says until the model
// is back (tryAgainIn), held to longestWritten. Zero for another refusal,
// or one that doesn't say.
func (p *Provider) ModelResetDelay(words []byte) time.Duration {
	if !p.dailyModelLimit(words) {
		return 0
	}
	return spanWritten(tryAgainIn.FindSubmatch(words))
}

// spanWritten is the days, hours and minutes a match of resetsInWords or
// tryAgainIn names, held to longestWritten. Zero when it names none.
func spanWritten(m [][]byte) time.Duration {
	if m == nil || len(m[1])+len(m[2])+len(m[3]) == 0 {
		return 0
	}
	var d time.Duration
	for i, unit := range []time.Duration{24 * time.Hour, time.Hour, time.Minute} {
		if n, err := strconv.Atoi(string(m[i+1])); err == nil {
			d += time.Duration(n) * unit
		}
	}
	if d > longestWritten {
		return 0
	}
	return d
}

// longestWritten is the furthest off a reset time written in words is
// believed: WorkBuddy's frequency limits come back within the day, and a
// time further off than a week is more likely a misreading than a reset.
const longestWritten = 7 * 24 * time.Hour

// MaxMonthlyReset is the furthest off a written reset of a month's
// allowance is believed, and the longest an account or key out of one
// sits out: a month, and days over. Ark's monthly quota used up on the
// 22nd resets on the 31st, 9 days off; held to the week, it was read as
// no reset and asked again every quotaRest till the month turned (#3276).
const MaxMonthlyReset = 35 * 24 * time.Hour

// longestSaid is the furthest off a reset time a refusal writes is
// believed: MaxMonthlyReset when it says its allowance is a month's
// (monthlyWords), else longestWritten.
func longestSaid(words []byte) time.Duration {
	if MonthlyLimit(words) {
		return MaxMonthlyReset
	}
	return longestWritten
}

// WrittenReset is how long until the time a refusal names in words
// (resetsWhen), read in the offset it is written with. Zero when there is
// none, it isn't a real date, it has passed, or it is further off than
// longestSaid.
func WrittenReset(words []byte, now time.Time) time.Duration {
	m := resetsWhen.FindSubmatch(words)
	if m == nil {
		return resetsOnDate(words, now)
	}
	// the offset after UTC or GMT, else as Go prints it (Ark's +0800 CST)
	sign, oh, om := m[7], m[8], m[9]
	if len(sign) == 0 {
		sign, oh, om = m[10], m[11], m[12]
	}
	n := make([]int, 8)
	for i, g := range [][]byte{m[1], m[2], m[3], m[4], m[5], m[6], oh, om} {
		if len(g) > 0 {
			n[i], _ = strconv.Atoi(string(g))
		}
	}
	y, mo, d, h, mi, sec, offH, offM := n[0], n[1], n[2], n[3], n[4], n[5], n[6], n[7]
	if offH > 14 || offM > 59 {
		return 0
	}
	off := offH*3600 + offM*60
	if string(sign) == "-" {
		off = -off
	}
	return resetDate(words, now, y, mo, d, h, mi, sec, time.FixedZone("", off))
}

// resetsOnDate is how long until the date and time a refusal writes
// (resetsDated), in UTC and the offset after it, if any. Zero when there is
// none, its month isn't one, it isn't a real date, it has passed, or it is
// further off than longestSaid: the rest is then what it would have been
// without it, never "forever".
func resetsOnDate(words []byte, now time.Time) time.Duration {
	m := resetsDated.FindSubmatch(words)
	if m == nil {
		return 0
	}
	num := func(g []byte) int {
		n, _ := strconv.Atoi(string(g))
		return n
	}
	var y, mo, d int
	switch {
	case len(m[3]) > 0: // 8 Dec 2026
		y, mo, d = num(m[3]), monthNamed(m[2]), num(m[1])
	case len(m[6]) > 0: // Dec 8, 2026
		y, mo, d = num(m[6]), monthNamed(m[4]), num(m[5])
	default: // 2026-12-08
		y, mo, d = num(m[7]), num(m[8]), num(m[9])
	}
	h, mi, sec := num(m[10]), num(m[11]), num(m[12])
	offH, offM := num(m[14]), num(m[15])
	if mo == 0 || offH > 14 || offM > 59 {
		return 0
	}
	off := offH*3600 + offM*60
	if string(m[13]) == "-" {
		off = -off
	}
	return resetDate(words, now, y, mo, d, h, mi, sec, time.FixedZone("", off))
}

// monthNamed is the month an English name or its abbreviation of three
// letters or more names ("Dec", "Sept", "December"), else 0.
func monthNamed(w []byte) int {
	name := strings.ToLower(strings.TrimSuffix(string(w), "."))
	if len(name) < 3 {
		return 0
	}
	if name == "sept" {
		return 9
	}
	for mo := time.January; mo <= time.December; mo++ {
		if strings.HasPrefix(strings.ToLower(mo.String()), name) {
			return int(mo)
		}
	}
	return 0
}

// time.Date normalizes impossible dates. A malformed reset must leave
// the remaining allowance unknown.
func resetDate(words []byte, now time.Time, y, mo, d, h, mi, sec int, zone *time.Location) time.Duration {
	t := time.Date(y, time.Month(mo), d, h, mi, sec, 0, zone)
	if t.Year() != y || int(t.Month()) != mo || t.Day() != d || t.Hour() != h || t.Minute() != mi || t.Second() != sec {
		return 0
	}
	if w := t.Sub(now); w > 0 && w <= longestSaid(words) {
		return w
	}
	return 0
}
