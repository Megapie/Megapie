package provider

import (
	"fmt"
	"strconv"
	"strings"
)

// Concurrency is how many requests the gateway lets be out at the vendor
// at once on each of the provider's keys or accounts, 0 for no limit: the
// user's MaxConcurrency when they set one, else what the plugin giving the
// provider says it takes (its auth hook's maxConcurrency, or its
// package.json's magpie.maxConcurrency), else none.
func (p *Provider) Concurrency() int {
	if p.MaxConcurrency != nil {
		return max(*p.MaxConcurrency, 0)
	}
	return p.PluginConcurrency()
}

// PluginConcurrency is what the plugin giving the provider says it takes
// at once, as it lists it now; 0 for none, or for a provider no plugin
// gives.
func (p *Provider) PluginConcurrency() int {
	if !p.IsPlugin() {
		return 0
	}
	if cur, ok := PluginOf(p.ID); ok {
		return max(cur.MaxConcurrency, 0)
	}
	return max(p.Account.plugin.MaxConcurrency, 0)
}

// AtOnce is how many of the provider's accounts or keys take requests at
// the same time, 0 for no limit: the user's MaxAccounts when they set one,
// else what the plugin giving the provider says (its auth hook's
// maxAccounts, or its package.json's magpie.maxAccounts), else none. An
// account not had from All or AlsoOn carries none of the provider's
// settings: they are read from providers.json then.
func (p *Provider) AtOnce() int {
	n := p.MaxAccounts
	if n == nil && p.Account != nil {
		if s, ok := storedPicks(p.ID); ok {
			n = s.MaxAccounts
		}
	}
	if n != nil {
		return min(max(*n, 0), MaxLimit)
	}
	return p.PluginAtOnce()
}

// PluginAtOnce is how many of its accounts the plugin giving the provider
// says may take requests at the same time, as it lists it now; 0 for none,
// or for a provider no plugin gives.
func (p *Provider) PluginAtOnce() int {
	if !p.IsPlugin() {
		return 0
	}
	if cur, ok := PluginOf(p.ID); ok {
		return min(max(cur.MaxAccounts, 0), MaxLimit)
	}
	return min(max(p.Account.plugin.MaxAccounts, 0), MaxLimit)
}

// SetAtOnce sets how many of the provider's accounts or keys take requests
// at the same time: 0 for no limit, nil for what its plugin says.
func SetAtOnce(id string, n *int) error {
	if n != nil && (*n < 0 || *n > MaxLimit) {
		return fmt.Errorf("accounts at once is from 0 (no limit) to %d, not %d", MaxLimit, *n)
	}
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.MaxAccounts = n
	return Save(*p)
}

// One account's or key's own limit (#892: a Claude account kept to two
// at once while the provider's others take more), the queue's bound and
// how long a request waits in it. The limit is the lane's — the account
// or key itself — so whatever asks for it, a model, a routing group or an
// agent, counts against the one number (gateway/concurrency.go).

// MaxLimit bounds a limit on requests at once; MaxQueueLimit how many
// may wait, MaxQueueWait how long one waits, in seconds.
const (
	MaxLimit      = 1000
	MaxQueueLimit = 10000
	MaxQueueWait  = 3600
)

// LaneLimit is how many requests may be out at once on p's key or
// account, 0 for no limit: its own (AccountConcurrency), else the
// provider's (Concurrency). An account not had from All or AlsoOn (made
// afresh by its sign-in) carries none of the provider's settings: they are
// read from providers.json then.
func (p *Provider) LaneLimit() int {
	ref := ""
	switch {
	case p.Account != nil:
		ref = p.Account.User
	case p.Key != "":
		ref = KeyID(p.Key)
	}
	if ref == "" {
		return p.Concurrency()
	}
	m := p.AccountConcurrency
	if m == nil && p.Account != nil {
		if s, ok := storedPicks(p.ID); ok {
			m = s.AccountConcurrency
		}
	}
	if n, ok := m[accountKey(ref)]; ok {
		return max(n, 0)
	}
	return p.Concurrency()
}

// AccountConcurrencyOf is the account's or key's own limit, and whether it
// has one (else it takes the provider's).
func (p *Provider) AccountConcurrencyOf(ref string) (int, bool) {
	n, ok := p.AccountConcurrency[accountKey(ref)]
	return n, ok
}

// AccountRefOf is the account or key of p that ref names, as its limit is
// kept: an account's name, a key's KeyID (by its id or name).
func (p *Provider) AccountRefOf(ref string) (string, bool) {
	return p.accountRef(ref)
}

// SetAccountConcurrency gives the account or key ref of the provider id
// its own limit on requests at once, 0 for none; nil gives it the
// provider's again.
func SetAccountConcurrency(id, ref string, limit *int) error {
	if limit != nil && (*limit < 0 || *limit > MaxLimit) {
		return fmt.Errorf("a limit on requests at once is from 0 (none) to %d, not %d", MaxLimit, *limit)
	}
	p, err := Find(id)
	if err != nil {
		return err
	}
	r, ok := p.accountRef(ref)
	if !ok {
		if p.Account == nil {
			return fmt.Errorf("%s has no key %q", p.Name, ref)
		}
		return fmt.Errorf("%s has no account %q", p.Name, ref)
	}
	m := map[string]int{}
	for k, v := range p.AccountConcurrency {
		m[k] = v
	}
	if limit == nil {
		if _, had := m[accountKey(r)]; !had {
			return nil
		}
		delete(m, accountKey(r))
	} else {
		m[accountKey(r)] = *limit
	}
	p.AccountConcurrency = m
	return Save(*p)
}

// CheckQueue says what is wrong with a queue's bound or wait, nil when
// nothing is.
func CheckQueue(limit, wait int) error {
	if limit < 0 || limit > MaxQueueLimit {
		return fmt.Errorf("a queue holds from 0 (no bound) to %d requests, not %d", MaxQueueLimit, limit)
	}
	if wait < 0 || wait > MaxQueueWait {
		return fmt.Errorf("a request waits from 0 (as long as it takes) to %d seconds, not %d", MaxQueueWait, wait)
	}
	return nil
}

// SetQueue sets how many requests may wait for each of the provider's keys
// or accounts, and how long one waits, in seconds; 0 is no bound. A queue
// set is one requests wait in again: NoQueue goes off.
func SetQueue(id string, limit, wait int) error {
	if err := CheckQueue(limit, wait); err != nil {
		return err
	}
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.QueueLimit, p.QueueWait, p.NoQueue = limit, wait, false
	return Save(*p)
}

// SetNoQueue has a request that finds every slot of the provider's key
// or account taken turned away at once, to the next one or with a 429,
// instead of waiting (on), or wait again as its queue says (off). The
// queue's length and wait are kept.
func SetNoQueue(id string, on bool) error {
	p, err := Find(id)
	if err != nil {
		return err
	}
	if p.NoQueue == on {
		return nil
	}
	p.NoQueue = on
	return Save(*p)
}

// ParseLimit reads a limit as the CLI takes it: a whole number, 0 or off
// for no limit, default for the provider's (nil).
func ParseLimit(s string) (*int, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	switch s {
	case "default", "provider", "inherit":
		return nil, nil
	case "off", "none", "no", "-", "unlimited":
		return new(int), nil
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > MaxLimit {
		return nil, fmt.Errorf("a limit is a whole number from 0 (none) to %d, off, or default, not %q", MaxLimit, s)
	}
	return &n, nil
}

// normalAccountConcurrency is m as it is kept: keys in lower case, limits
// within 0–MaxLimit; nil for none.
func normalAccountConcurrency(m map[string]int) map[string]int {
	var out map[string]int
	for u, n := range m {
		u = accountKey(u)
		if u == "" {
			continue
		}
		if out == nil {
			out = map[string]int{}
		}
		out[u] = min(max(n, 0), MaxLimit)
	}
	return out
}

// MaxRPMLimit bounds a limit on requests a minute.
const MaxRPMLimit = 10000

// MaxImagesLimit bounds a limit on the images one request may carry. No
// vendor lists more than a few hundred, and a number past this is a typo
// rather than a cap.
const MaxImagesLimit = 1000

// normalMaxImages is a MaxImages as saved: model ids trimmed, each cap held
// to 1..MaxImagesLimit, a cap of 0 or less (none) and an empty id dropped.
func normalMaxImages(m map[string]int) map[string]int {
	var out map[string]int
	for id, n := range m {
		id = strings.TrimSpace(id)
		if id == "" || n <= 0 {
			continue
		}
		if out == nil {
			out = map[string]int{}
		}
		out[id] = min(n, MaxImagesLimit)
	}
	return out
}

// ImageSideLeast and ImageSideMost bound Provider.ImageSide: under the
// least an image says nothing a model can read, and past the most no
// vendor reads it larger.
const (
	ImageSideLeast = 256
	ImageSideMost  = 8192
)

// NormalImageSide is an ImageSide as saved: 0 or less is none, the rest
// held to ImageSideLeast..ImageSideMost.
func NormalImageSide(n int) int {
	if n <= 0 {
		return 0
	}
	return min(max(n, ImageSideLeast), ImageSideMost)
}

// ImageCapOf is the most images one request to model may carry, as the
// user set it on p: the model's own, else the one for all its models, 0
// for none.
func (p *Provider) ImageCapOf(model string) int {
	if n := p.MaxImages[model]; n > 0 {
		return n
	}
	return p.MaxImages["*"]
}

// RPMLimit is how many requests a minute each of p's keys or accounts may
// send the vendor, 0 for no limit: the provider's MaxRPM. An account not
// had from All or AlsoOn (made afresh by its sign-in) carries none of the
// provider's settings: it is read from providers.json then.
func (p *Provider) RPMLimit() int {
	n := p.MaxRPM
	if n == 0 && p.Account != nil {
		if s, ok := storedPicks(p.ID); ok {
			n = s.MaxRPM
		}
	}
	return min(max(n, 0), MaxRPMLimit)
}

// MaxSessionsLimit bounds a limit on conversations at once.
const MaxSessionsLimit = 1000

// SessionLimit is how many conversations each of its keys or accounts
// serves at once, 0 for no limit: the provider's MaxSessions, read from
// providers.json for an account made afresh, as RPMLimit reads its.
func (p *Provider) SessionLimit() int {
	n := p.MaxSessions
	if n == 0 && p.Account != nil {
		if s, ok := storedPicks(p.ID); ok {
			n = s.MaxSessions
		}
	}
	return min(max(n, 0), MaxSessionsLimit)
}

// AccountLimited says whether p's account is held to a limit by magpie
// before its vendor holds it: on its requests at once, a minute, its
// conversations at once, or a share of its allowance (HoldCaps). Routing
// alone keeps a request to one.
func (p *Provider) AccountLimited() bool {
	a := p.Account
	return a != nil && (p.LaneLimit() > 0 || p.RPMLimit() > 0 || p.SessionLimit() > 0 || HoldCaps(*p, a.Agent, a.User).Holds())
}

// CheckSessions says what is wrong with a limit on conversations at once,
// nil when nothing is.
func CheckSessions(n int) error {
	if n < 0 || n > MaxSessionsLimit {
		return fmt.Errorf("a limit on conversations at once is from 0 (none) to %d, not %d", MaxSessionsLimit, n)
	}
	return nil
}

// CheckRPM says what is wrong with a limit on requests a minute, nil when
// nothing is.
func CheckRPM(n int) error {
	if n < 0 || n > MaxRPMLimit {
		return fmt.Errorf("a limit on requests a minute is from 0 (none) to %d, not %d", MaxRPMLimit, n)
	}
	return nil
}

// MaxQuotaRest bounds LimitRestCap, in minutes: eight days, a week's window
// and a day over, the longest the gateway rests anyone out of quota.
const MaxQuotaRest = 8 * 24 * 60

// SetRPM sets how many requests a minute each of the provider's keys or
// accounts may send, 0 for no limit.
func SetRPM(id string, n int) error {
	if err := CheckRPM(n); err != nil {
		return err
	}
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.MaxRPM = n
	return Save(*p)
}

// SetSessions sets how many conversations each of the provider's keys or
// accounts may serve at once, 0 for no limit.
func SetSessions(id string, n int) error {
	if err := CheckSessions(n); err != nil {
		return err
	}
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.MaxSessions = n
	return Save(*p)
}

// SetFirstToken sets how many seconds each of a provider's streamed
// replies may take to begin before its next key or account is asked, 0
// for none of its own (GoForceX on X).
func SetFirstToken(id string, n int) error {
	if n < 0 || n > FirstTokenLongest {
		return fmt.Errorf("a first token's wait is from 0 (none of its own) to %d seconds, not %d", FirstTokenLongest, n)
	}
	p, err := Find(id)
	if err != nil {
		return err
	}
	p.FirstToken = n
	return Save(*p)
}
