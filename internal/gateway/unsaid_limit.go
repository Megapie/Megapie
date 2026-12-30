package gateway

// A 429 that doesn't say whose limit it is, from a provider magpie knows
// nothing of (provider.LimitsUntold: a custom one, a relay's key). It used
// to rest the whole key, so one model at its limit upstream took the key's
// others down with it, though they still answered (rgb_cn on X: a custom
// provider, one model limited, "整个上游都无法使用了"). It rests the model
// it was for. When another model of the key is refused so too while that
// one still rests, the limit is the key's, and it rests whole: a limit of
// the key costs one more request, not one for each of its models.
//
// What says whose limit it is keeps its scope: a refusal that names the
// model (modelNamed), or says this model, is the model's however many are
// refused, and one that speaks of the key, its user or their account
// (wholeKeyWords), or that comes with a window of the key read full
// (candidate.full), is the key's from the first. So is one that speaks of
// money, but not OpenAI's code insufficient_quota alone, which a relay
// passes on from the upstream of one model. A key refused, a subscription
// and a vendor's own API aren't read here: they rest as they did.

import (
	"net/http"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// restScope is what a limit rests when nothing but unsaidLimit tells.
type restScope int

const (
	scopeKey    restScope = iota // the key or account, or what the refusal says
	scopeModel                   // the model asked: the refusal says this model
	scopeUnsaid                  // the model asked, as the refusal says nothing
)

// unsaidLimit is what c's refusal for want of rate, quota or credit (why)
// rests, where magpie knows nothing of how its provider counts its limits.
func unsaidLimit(c *candidate, why string, status int, header http.Header, words []byte, now time.Time) restScope {
	if why != failRate && why != failQuota && why != failCredit || c.model == "" || !c.p.LimitsUntold() {
		return scopeKey
	}
	if header.Get(remoteKeyLimitHeader) != "" || header.Get(keyLimitThereHeader) != "" {
		return scopeKey // the gateway key's own, at a magpie added by hand
	}
	if why == failCredit && (status == http.StatusPaymentRequired || creditWords.Match(words)) {
		return scopeKey // a balance every model draws on
	}
	if provider.ModelLimitSaid(words) {
		return scopeModel
	}
	if provider.KeyLimitSaid(words) || !c.full(now).IsZero() || limitOnKey(c, now) {
		return scopeKey
	}
	return scopeUnsaid
}

// limitOnKey says c's key is known to be the one limited: it rests for a
// limit already, asked all the same as the last one left or as its rest
// has it asked again, or another of its models was refused as c's is now
// and still rests for it (Rest.unsaid).
func limitOnKey(c *candidate, now time.Time) bool {
	key := c.restKey()
	restingUntil.Lock()
	defer restingUntil.Unlock()
	if now.Before(restingUntil.m[key]) {
		switch restingUntil.note[key].Why {
		case failRate, failQuota, failCredit:
			return true
		}
	}
	for id, r := range restingUntil.note {
		if r.unsaid && r.Model != c.model && id == key+"/"+r.Model && now.Before(restingUntil.m[id]) {
			return true
		}
	}
	return false
}
