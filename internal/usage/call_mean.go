package usage

import (
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// CallsLike tells calls that come to about the same: the ones a provider's
// model answered, or with no Provider the ones that asked for Model, which
// may be a routing group.
type CallsLike struct{ Provider, Model string }

// CallMean is what calls came to on average: their tokens, and their cost
// in USD as a cap counts it (lateCoster).
type CallMean struct {
	Input, Output, CacheRead, CacheWrite, USD float64

	calls int
}

// latestCalls is how many calls a mean is of. Past them each new one moves
// it as one of so many, for it to follow what is asked now.
const latestCalls = 20

func (m *CallMean) add(r Record, usd float64) {
	m.calls = min(m.calls+1, latestCalls)
	toward := func(mean *float64, v float64) { *mean += (v - *mean) / float64(m.calls) }
	toward(&m.Input, float64(r.Input))
	toward(&m.Output, float64(r.Output))
	toward(&m.CacheRead, float64(r.CacheRead))
	toward(&m.CacheWrite, float64(r.CacheWrite))
	toward(&m.USD, usd)
}

// Tokens is what a cap of tokens counts of m (ProviderUse.Tokens).
func (m CallMean) Tokens(cacheReads bool) float64 {
	n := m.Input + m.Output + m.CacheWrite
	if cacheReads {
		n += m.CacheRead
	}
	return n
}

// callMeanDays is how far back the log is read for the latest calls.
const callMeanDays = 30

// callMeans keeps the mean of the calls alike that each gateway key made,
// and under no key of those anyone made: read from the log when the first
// is asked for, and counted up by Append after. A call written while the log
// is read may be in a mean twice, one of twenty.
var callMeans struct {
	sync.Mutex
	path string // the log they are of
	of   map[callsOf]*CallMean
}

type callsOf struct {
	key string
	CallsLike
}

// MeanCall is what the latest calls like like came to, the first of them
// that has any: the gateway key keyID's own calls, or while it has made
// none, anyone's. ok is false when there are none of late, and when the log
// can't be read.
func MeanCall(keyID string, like []CallsLike, now time.Time) (m CallMean, ok bool) {
	callMeans.Lock()
	defer callMeans.Unlock()
	if path := Path(); callMeans.of == nil || callMeans.path != path {
		of, cost, renamed := map[callsOf]*CallMean{}, lateCoster(), provider.UsageRenames()
		if VisitWhole(now.AddDate(0, 0, -callMeanDays), func(r Record) {
			r.renameBy(renamed)
			addMean(of, r, cost)
		}) != nil {
			return CallMean{}, false
		}
		callMeans.path, callMeans.of = path, of
	}
	for _, key := range []string{keyID, ""} {
		for _, l := range like {
			if m := callMeans.of[callsOf{key, l}]; m != nil {
				return *m, true
			}
		}
	}
	return CallMean{}, false
}

// callMeanNew counts a call Append wrote in the means kept.
func callMeanNew(r Record) {
	callMeans.Lock()
	defer callMeans.Unlock()
	if callMeans.of != nil && callMeans.path == Path() {
		addMean(callMeans.of, r, lateCoster())
	}
}

// addMean counts r in the means of the calls like it, when it was answered:
// one that failed, or whose client left, came to less than it would have.
func addMean(of map[callsOf]*CallMean, r Record, cost func(Record) (float64, bool)) {
	if !providerSpendCounts(r) || !r.Answered() {
		return
	}
	usd, _ := cost(r)
	r = r.WithEstimates()
	for _, key := range slices.Compact([]string{"", r.CallerKeyID}) {
		for _, like := range []CallsLike{
			{r.Provider, r.Model},
			// Claude Code's mark for a 1M window is no other model
			{"", strings.TrimSuffix(r.Requested, "[1m]")},
		} {
			m := of[callsOf{key, like}]
			if m == nil {
				m = &CallMean{}
				of[callsOf{strings.Clone(key), CallsLike{strings.Clone(like.Provider), strings.Clone(like.Model)}}] = m
			}
			m.add(r, usd)
		}
	}
}
