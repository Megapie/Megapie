package gateway

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// Drawing errors put the host and status before the vendor's words.
func drawingQueued(p provider.Provider, status int, err error) bool {
	if err == nil {
		return false
	}
	said := err.Error()
	if _, words, ok := strings.Cut(said, ": "+strconv.Itoa(status)+" "+http.StatusText(status)+": "); ok {
		said = words
	}
	return p.ModelQueued(status, []byte(said))
}

// sameQueue says b waits in the queue a was told of: the same model on the
// same subscription. An account known to be on another plan may not: the
// error WorkBuddy's own client reads the queue from names the account's
// type beside its place, so one of each plan is asked before the pool is
// given up on. That a plan has a queue of its own isn't proven.
func sameQueue(a, b *candidate) bool {
	if a.p.ID != b.p.ID || a.model != b.model {
		return false
	}
	x, y := planOf(a), planOf(b)
	return x == y || x == "" || y == ""
}

// planOf is the plan c's account was last read to be on, "" for one not
// known.
func planOf(c *candidate) string {
	if c.p.Account == nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(c.p.Account.Plan))
}

// queueNotice says n was written for the model's queue by a magpie that
// read it as the account's rate limit: it names no time and stood for days
// over accounts that answer.
func queueNotice(key string, n LimitNotice) bool {
	id, _, _ := strings.Cut(key, "#")
	return n.Why == failRate && n.Status == http.StatusTooManyRequests && provider.QueueNotice(id, n.Error)
}
