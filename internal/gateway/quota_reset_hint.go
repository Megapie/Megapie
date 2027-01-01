package gateway

import (
	"strings"
	"time"
)

// cappedQuotaResetBack is the first known renewal when the plan left
// every eligible candidate out at a usage cap. An unread window or a
// money cap is not an allowance reset.
func cappedQuotaResetBack(ws []Weighed, now time.Time) time.Time {
	var back time.Time
	for _, w := range ws {
		if w.Barred || w.Held || w.StandIn {
			continue
		}
		if w.Capped == 0 || w.Unread != "" || w.SpendCap > 0 || w.Budget || w.CapBack == nil || !w.CapBack.After(now) {
			return time.Time{}
		}
		if back.IsZero() || w.CapBack.Before(back) {
			back = *w.CapBack
		}
	}
	return back
}

// Claude Code using a gateway token exposes the API error's text to its
// callers, but does not expose subscription reset headers as native
// rate_limit_info. Tell those callers the countdown in the error itself
// (#7405), on magpie's own line. Retry-After has a separate client wait
// policy; it can be capped without changing this actual pool deadline.
func quotaResetHint(msg string, back time.Time) string {
	wait := time.Until(back)
	if msg == "" || wait <= 0 || strings.Contains(msg, "(reset after ") {
		return msg
	}
	return msg + magpieSays + "(reset after " + ((wait + time.Second - 1).Truncate(time.Second)).String() + ")"
}
