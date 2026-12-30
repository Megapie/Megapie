package provider

import (
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/ident"
)

// What a pattern may cost. A group's patterns are matched against every
// model there is each time the catalog changes, and a shared group brings
// patterns somebody else wrote: one written to backtrack without end
// ("re:(?!x)(.*)*(.*)*!") took its time-out on each of a thousand models,
// so a look at the gallery that listed it, an import of it and each read of
// the groups after hung for minutes.

const (
	// patternSlow is more than a pattern that is right takes over one id:
	// that is microseconds
	patternSlow = time.Millisecond
	// patternBudget is what the slow matches of one pattern may take in all
	// before it is given up on, and patternAgain how long it is then: it
	// matches nothing meanwhile
	patternBudget = 300 * time.Millisecond
	patternAgain  = 10 * time.Minute
)

// slowPatterns are the patterns that were slow of late, by their tails
// (patternTail), with what they took.
var slowPatterns = struct {
	sync.Mutex
	of map[string]slowPattern
}{of: map[string]slowPattern{}}

type slowPattern struct {
	took time.Duration
	last time.Time
}

// patternTail is what of a backtracking pattern its cost is kept under: the
// expression after its provider, which is the same work whichever provider
// a shared group's pattern is tried as (WithPatterns).
func patternTail(re string) string {
	if _, tail, ok := strings.Cut(re, "/"); ok {
		return tail
	}
	return re
}

// patternGivenUp is whether the pattern of tail took more than it may.
func patternGivenUp(tail string, now time.Time) bool {
	slowPatterns.Lock()
	defer slowPatterns.Unlock()
	s, ok := slowPatterns.of[tail]
	return ok && s.took > patternBudget && now.Sub(s.last) < patternAgain
}

// patternTook adds a slow match of the pattern of tail to what it took, and
// forgets those not slow for a while.
func patternTook(tail string, took time.Duration, now time.Time) {
	slowPatterns.Lock()
	defer slowPatterns.Unlock()
	for t, s := range slowPatterns.of {
		if now.Sub(s.last) >= patternAgain {
			delete(slowPatterns.of, t)
		}
	}
	s := slowPatterns.of[tail]
	slowPatterns.of[tail] = slowPattern{took: s.took + took, last: now}
}

// PatternTooSlow is whether magpie gave up on pattern p, which matches
// nothing for now: it took far longer over a model's id than a pattern
// does.
func PatternTooSlow(p string) bool {
	re, ok := strings.CutPrefix(patternScopeOf(p), RegexpPrefix)
	return ok && patternGivenUp(patternTail(re), time.Now())
}

// patternScopeOf is pattern p without its "free:" and "magpie/", as
// CleanPattern reads it.
func patternScopeOf(p string) string {
	p = ident.Trim(strings.TrimSpace(p))
	if scope, ok := strings.CutPrefix(p, FreePrefix); ok {
		p = ident.Trim(strings.TrimSpace(scope))
	}
	return p
}
