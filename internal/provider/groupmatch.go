package provider

// A provider's models may be picked by pattern as well as by id (#766):
// "openrouter/*:free" is every free model OpenRouter lists, today's and
// next week's, where a list of ids goes stale as the vendor's catalog
// changes and a model left out is lost unsaid.

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/dlclark/regexp2"

	"github.com/yetone/magpie/internal/ident"
)

// RegexpPrefix starts a pattern that is a regular expression over the whole
// "provider/model" id, in any case as a glob is: "re:openrouter/.*:(free|beta)".
// "(?-i)" in it makes case matter from there on: "re:(?-i)openrouter/.*:FREE".
const RegexpPrefix = "re:"

// FreePrefix starts a pattern that takes, of the models the
// rest of it matches, only those their catalog marks free (Entry.Free,
// catalog.Model's: the vendor's or its plugin's own word, as the catalog
// was last read): "free:workbuddy/*" is WorkBuddy's free models, today's
// and those its next list marks so (#5903). The flag alone decides: a
// model listed at $0, at a rate of 0, on an account named Free or with
// "free" in its id is not taken for one, and the rule is no promise that
// a request costs nothing — the flag is the catalog's, not the bill's.
// The rest is a glob, a "re:" pattern or an id, matched as on its own.
const FreePrefix = "free:"

// IsPattern reports whether an id as typed is a pattern rather than a
// model's id: a regular expression ("re:…"), a free rule ("free:…") or a
// glob with "*" in it. No vendor's model id has a "*" in it or starts
// with either prefix, so none can be taken for one.
func IsPattern(s string) bool {
	s = strings.TrimSpace(s)
	return strings.HasPrefix(s, FreePrefix) || isIDPattern(s)
}

// isIDPattern is IsPattern for a rule over ids alone: a regular
// expression or a glob.
func isIDPattern(s string) bool {
	return strings.HasPrefix(s, RegexpPrefix) || strings.Contains(s, "*")
}

// matcher is a compiled pattern.
type matcher interface{ MatchString(string) bool }

// patternTimeout bounds one backtracking match over one id: a pattern that
// takes longer matches nothing rather than holding the catalog's read.
const patternTimeout = 100 * time.Millisecond

// backtracking is a pattern Go's regexp can't read, read by regexp2 (match).
// tail is what its cost is kept under (patternTail).
type backtracking struct {
	match func(string) (bool, error)
	tail  string
}

func (b backtracking) MatchString(s string) bool {
	if patternGivenUp(b.tail, time.Now()) {
		return false
	}
	ok, took := b.timed(s)
	if took < patternSlow {
		return ok
	}
	// a computer that is busy or was asleep makes any match look slow: only
	// one slow twice over is the pattern's doing
	if ok, took = b.timed(s); took >= patternSlow {
		patternTook(b.tail, took, time.Now())
	}
	return ok
}

func (b backtracking) timed(s string) (bool, time.Duration) {
	at := time.Now()
	ok, err := b.match(s)
	return err == nil && ok, time.Since(at)
}

// asciiStarMatcher matches an ASCII glob pattern ("*" only, never crossing
// '\n') case-insensitively without compiling a regexp. Any non-ASCII target
// falls back to RE2 so Unicode simple case folding (e.g. 'k' <-> U+212A,
// 's' <-> U+017F) stays identical to regexp "(?i)^...$".
type asciiStarMatcher string

func (m asciiStarMatcher) MatchString(s string) bool {
	if isASCIIString(s) {
		return asciiStarMatchFold(string(m), s)
	}
	return compileGlobRegexp(string(m)).MatchString(s)
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

func asciiFoldEq(a, b byte) bool {
	if a == b {
		return true
	}
	if a >= 'A' && a <= 'Z' {
		a += 'a' - 'A'
	}
	if b >= 'A' && b <= 'Z' {
		b += 'a' - 'A'
	}
	return a == b
}

func asciiStarMatchFold(pat, s string) bool {
	pi, si := 0, 0
	star, match := -1, 0
	for si < len(s) {
		if pi < len(pat) && pat[pi] == '*' {
			star = pi
			match = si
			pi++
		} else if pi < len(pat) && asciiFoldEq(pat[pi], s[si]) {
			pi++
			si++
		} else if star >= 0 && s[match] != '\n' {
			match++
			si = match
			pi = star + 1
		} else {
			return false
		}
	}
	for pi < len(pat) && pat[pi] == '*' {
		pi++
	}
	return pi == len(pat)
}

func compileGlobRegexp(p string) *regexp.Regexp {
	parts := strings.Split(p, "*")
	for i, s := range parts {
		parts[i] = regexp.QuoteMeta(s)
	}
	return regexp.MustCompile("(?i)^" + strings.Join(parts, ".*") + "$")
}

// compilePattern is a pattern as the regexp it means. A glob's "*" is any
// run of characters, "/" too, and the rest is the id as spelt, in any case
// ("openrouter/*:free", "*-free"); a regexp must match the whole id, in any
// case as a glob does unless it says "(?-i)" (usrname1833 on Discord).
func compilePattern(p string) (matcher, error) {
	if re, ok := strings.CutPrefix(p, RegexpPrefix); ok {
		if strings.TrimSpace(re) == "" {
			return nil, fmt.Errorf("%q has no regular expression after %s", p, RegexpPrefix)
		}
		x, err := regexp.Compile("(?i)^(?:" + re + ")$")
		if err == nil {
			return x, nil
		}
		// What Go's regexp can't read, a lookahead most often (maer8824 on
		// Discord: "re:(?!.*flash).*glm.*", glm but not flash), is read as
		// the GUI's preview reads it, with backtracking: a pattern Go reads
		// is never read this way, so its matches stay what they were.
		y, err2 := regexp2.Compile("(?i)^(?:"+re+")\\z", regexp2.None)
		if err2 != nil {
			return nil, fmt.Errorf("%q is not a regular expression MegaPie can read: %v", p, err)
		}
		y.MatchTimeout = patternTimeout
		return backtracking{match: y.MatchString, tail: patternTail(re)}, nil
	}
	if isASCIIString(p) {
		return asciiStarMatcher(p), nil
	}
	return compileGlobRegexp(p), nil
}

// rule is a pattern compiled: the ids it matches, and with free
// set only the models among them their catalog marks free (FreePrefix).
type rule struct {
	ids  matcher
	free bool
}

// compileRule is a pattern as the rule it means: a "free:" one's
// scope is compiled as a pattern of its own, and each model it matches
// must be marked free besides.
func compileRule(p string) (rule, error) {
	scope, free := strings.CutPrefix(p, FreePrefix)
	if !free {
		x, err := compilePattern(p)
		return rule{ids: x}, err
	}
	scope = strings.TrimSpace(scope)
	switch {
	case scope == "":
		return rule{}, fmt.Errorf("%q names no models after %s: free:workbuddy/* is WorkBuddy's models its catalog marks free", p, FreePrefix)
	case strings.HasPrefix(scope, FreePrefix):
		return rule{}, fmt.Errorf("%q says %s twice", p, FreePrefix)
	}
	x, err := compilePattern(scope)
	return rule{ids: x, free: true}, err
}

// NotPatternError is CleanPattern's error for a model's id typed where a
// pattern goes.
type NotPatternError struct{ ID string }

func (e NotPatternError) Error() string {
	return fmt.Sprintf("%q is a model's id, not a pattern: a pattern has a * in it, or starts with %s or %s", e.ID, RegexpPrefix, FreePrefix)
}

// CleanPattern is one pattern as it is kept: trimmed, a "magpie/"
// before the id taken off, as an agent lists magpie's models; "" for
// none. Its error is a NotPatternError for a model's id, else why
// magpie can't read it. The group editor asks it of what is typed
// (groups/patterns), so it reads a pattern as the gateway will.
func CleanPattern(p string) (string, error) {
	p = ident.Trim(strings.TrimSpace(p))
	if scope, ok := strings.CutPrefix(p, FreePrefix); ok {
		p = FreePrefix + ident.Trim(strings.TrimSpace(scope))
	}
	if p == "" {
		return "", nil
	}
	if !IsPattern(p) {
		return "", NotPatternError{p}
	}
	if _, err := compileRule(p); err != nil {
		return "", err
	}
	return p, nil
}

// meantForms are the readings PatternMeant tries of a pattern's scope,
// the nearest first: a glob over a model's name, then a regular
// expression matched anywhere in the id but where it says ^ or $ (a ^
// before a name with no "/" in it is its start).
func meantForms(scope string) []string {
	var out []string
	re, isRe := strings.CutPrefix(scope, RegexpPrefix)
	if !isRe {
		if !strings.Contains(scope, "/") {
			out = append(out, "*/"+scope)
		}
		if !strings.ContainsAny(scope, `.^$\()[]|+?{}`) {
			return out
		}
		re = scope // a regular expression typed without its re:
	}
	re = strings.TrimSpace(re)
	start := strings.HasPrefix(re, "^")
	re = strings.TrimPrefix(re, "^")
	end := strings.HasSuffix(re, "$") && !strings.HasSuffix(re, `\$`)
	if end {
		re = strings.TrimSuffix(re, "$")
	}
	if re == "" {
		return out
	}
	if strings.Contains(re, "|") {
		re = "(?:" + re + ")"
	}
	tail := ".*"
	if end || strings.HasSuffix(re, ".*") {
		tail = ""
	}
	if start && !strings.Contains(re, "/") {
		out = append(out, RegexpPrefix+".*/"+re+tail)
	}
	lead := ".*"
	if start || strings.HasPrefix(re, ".*") {
		lead = ""
	}
	if !isRe || lead+tail != "" {
		out = append(out, RegexpPrefix+lead+re+tail)
	}
	return out
}
