package gateway

import (
	"net/http"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

const groupSpent = "MegaPie: all accounts in this group have exhausted their quota"

type groupAccount struct{ group, who string }

type responsePathKey struct{}
type responsePath struct {
	prevID        string
	prior, served groupAccount
}

func responsePathOf(r *http.Request) *responsePath {
	path, _ := r.Context().Value(responsePathKey{}).(*responsePath)
	return path
}

func boundRequest(r *http.Request, body []byte) bool {
	if path := responsePathOf(r); path != nil && path.prevID != "" {
		return true
	}
	return r.Header.Get("X-Codex-Turn-State") != "" ||
		topGet(body, "previous_response_id").String() != "" || topGet(body, "conversation").Exists() ||
		unaryCompact(r) || compactionTriggerIn(body) || hasEncryptedInput(body)
}

func hasEncryptedInput(body []byte) bool {
	if !bodyHas(body, `"encrypted_content"`) && !mayEscapeASCII(body) {
		return false
	}
	return anyInputItem(body, func(item []byte) bool {
		return gjsonStr(gjsonMember(item, "encrypted_content")) != ""
	})
}

func (c *candidate) rememberQuota(until time.Time) *Rest {
	if until.IsZero() {
		return nil
	}
	a := c.p.Account
	key := c.restKey()
	r := Rest{Key: key, Why: failQuota, Status: http.StatusTooManyRequests, By: "resets", Until: until, agent: a.UsageAgent(), user: a.User}
	restingUntil.Lock()
	restingUntil.m[key], restingUntil.note[key] = until, r
	restingUntil.Unlock()
	return &r
}

func (c *candidate) quotaUntil(now time.Time) time.Time {
	if r, ok := c.resting(); ok && r.Why == failQuota && r.By == "resets" && r.Until.After(now) {
		return r.Until
	}
	return c.fullAt(100, now)
}

type errGroupSpent struct{ until time.Time }

func (e *errGroupSpent) Error() string      { return groupSpent }
func (e *errGroupSpent) retryAfter() string { return retrySeconds(time.Until(e.until)) }

func readyGroup(cs []candidate, pl planned, now time.Time) ([]candidate, planned, time.Time) {
	var earliest time.Time
	cs, pl = candsWithout(cs, pl, func(c *candidate) bool {
		until := c.quotaUntil(now)
		if !until.After(now) {
			return false
		}
		if earliest.IsZero() || until.Before(earliest) {
			earliest = until
		}
		return true
	})
	return cs, pl, earliest
}

func quotaMate(first *candidate, cs []candidate, now time.Time) *candidate {
	for i := range cs {
		c := &cs[i]
		if c.p.IsRemoteMagpie() || provider.AutoGroupID(first.model) != provider.AutoGroupID(c.model) || !first.p.Account.SeparateAllowance(c.p.Account) || c.quotaUntil(now).After(now) {
			continue
		}
		return c
	}
	return nil
}
