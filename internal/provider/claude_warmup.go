package provider

import (
	"context"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/settings"
)

func claudeWarmPath() string { return filepath.Join(filepath.Dir(Path()), "claude-warmup.json") }

// claudeWarmUsage is each Claude account's windows, the cached reads the
// Usage page shares; an account whose sign-in lapsed is left out.
func claudeWarmUsage(ctx context.Context) map[string]SubscriptionQuota {
	u := LoginUsage(ctx, "claude")
	for _, l := range Logins("claude") {
		if l.Lapsed != "" {
			delete(u, l.User)
		}
	}
	return u
}

// warmClaudeLogin is a warm-up's send for the Claude accounts: send asks
// Claude Code, with configDir the config directory of a saved account
// (claude_dirs.go), "" for the one Claude Code is signed in to.
func warmClaudeLogin(send func(ctx context.Context, configDir string) error) func(context.Context, string) error {
	return func(ctx context.Context, user string) error {
		if !claudeWarmEnabled() || !claudeWarmAvailable(someLoginUsage(ctx, "claude", user)[user], time.Now()) {
			return fmt.Errorf("Claude warm-up requires an available 5-hour allowance")
		}
		// the account's own proxy, which send's Claude Code runs with too
		ctx = ViaLogin(ctx, "claude", user)
		ctx, heard := withWarmHeard(ctx)
		ls := Logins("claude")
		i := slices.IndexFunc(ls, func(l Login) bool { return strings.EqualFold(l.User, user) })
		if i < 0 {
			return fmt.Errorf("no Claude account %q", user)
		}
		var err error
		if !ls[i].Active {
			err = inSavedClaudeDir(ls[i].User, func(dir string) error { return send(ctx, dir) })
		} else {
			err = send(ctx, "")
		}
		// "You've hit your weekly limit · resets Nov 24 at 5am": out till
		// then, for the switch too (claude_said_out.go)
		if err != nil {
			noteClaudeSaid(ls[i].User, err.Error(), time.Now())
		} else if ws := heard.told(); len(ws) > 0 {
			// what the run's rate_limit_event said the account has left:
			// a setup-token account's usage is never read, so this is all
			// the Usage page and routing know of it
			NoteClaudeLimits(ls[i].User, ws)
		}
		return err
	}
}

// warmHeard is what a warm-up's Claude Code run said of the account's
// allowance in its rate_limit_event (ClaudeWarmTold): the windows it told
// a share used of, and when each window it named renews. A reset told is
// the window started: Anthropic gives one only to a window that runs.
// Before, a warm-up read nothing of its run but the result, so whether a
// window started was known only from the next usage read, which a
// setup-token account never has (DD on Discord), and each warm-up of such
// an account was taken as one that left its window not started.
type warmHeard struct {
	mu     sync.Mutex
	limits []ClaudeLimit
	resets map[string]time.Time // by window name (claudeKinds)
}

type warmHeardKey struct{}

// withWarmHeard is ctx with somewhere for ClaudeWarmTold to put what a
// run said, the one ctx has already when it has one.
func withWarmHeard(ctx context.Context) (context.Context, *warmHeard) {
	if h, ok := ctx.Value(warmHeardKey{}).(*warmHeard); ok {
		return ctx, h
	}
	h := &warmHeard{}
	return context.WithValue(ctx, warmHeardKey{}, h), h
}

// ClaudeWarmTold tells the warm-up whose run ctx is what the run's
// rate_limit_event said: ls, the windows it told a share used of
// (gateway's claudeLimits), and resets, when each window it named renews,
// by Claude Code's kind (five_hour) in Unix seconds. Nothing outside a
// warm-up.
func ClaudeWarmTold(ctx context.Context, ls []ClaudeLimit, resets map[string]int64) {
	h, ok := ctx.Value(warmHeardKey{}).(*warmHeard)
	if !ok {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.limits = append(h.limits, ls...)
	for kind, at := range resets {
		i := slices.IndexFunc(claudeKinds, func(k struct {
			kind, name, model string
			span              time.Duration
		}) bool {
			return k.kind == kind
		})
		if i < 0 || at <= 0 {
			continue
		}
		if h.resets == nil {
			h.resets = map[string]time.Time{}
		}
		h.resets[claudeKinds[i].name] = time.Unix(at, 0)
	}
}

// told is the windows the run told a share used of.
func (h *warmHeard) told() []ClaudeLimit {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.limits)
}

// resetOf is when the run said window name renews, if it said and that
// is after now: the window runs.
func (h *warmHeard) resetOf(name string, now time.Time) (time.Time, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	t, ok := h.resets[name]
	return t, ok && t.After(now)
}

// claudeWarmedNow has what the Claude account user has left read again,
// not taken from the last few minutes' read: the window a warm-up started
// has its reset known, and routing ranks the account by it at once. The
// next read is due as for an account never read (claudeWindows), and what
// is kept keeps its own time until then: cleared, the card stamped the
// windows read before the warm-up as read just now, and no read was due
// (koohoko5924).
func claudeWarmedNow(user string) {
	key := strings.ToLower(user)
	c := &claudeUsage
	c.Lock()
	if e, ok := c.m[key]; ok {
		e.tried = time.Time{}
		c.m[key] = e
	}
	c.Unlock()
	allowanceHeard(user)
}

// ClaudeWarmed is when magpie last started a window of each Claude account,
// by user as kept (lower-cased).
func ClaudeWarmed() map[string]time.Time { return warmedIn(claudeWarmPath()) }

// KeepClaudeWindowsWarm starts the Claude accounts' windows as they reset,
// while settings say to, each with one request send makes.
func KeepClaudeWindowsWarm(ctx context.Context, send func(ctx context.Context, configDir string) error) {
	for {
		claudeLoop.Lock()
		enabled, change := claudeLoop.enabled, claudeLoop.change
		claudeLoop.Unlock()
		if !enabled {
			select {
			case <-ctx.Done():
				return
			case <-change:
				continue
			}
		}
		run, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			keepWarm(run, "claude", claudeWarmer(send), func() (string, []string) { s := settings.Load(); return s.ClaudeWarmup, s.ClaudeWarmAts })
		}()
		select {
		case <-ctx.Done():
		case <-change:
		}
		stop()
		<-done
		if ctx.Err() != nil {
			return
		}
	}
}

var claudeLoop = struct {
	sync.Mutex
	enabled bool
	change  chan struct{}
}{change: make(chan struct{})}

func EnableClaudeWarmup(on bool) {
	claudeLoop.Lock()
	defer claudeLoop.Unlock()
	if claudeLoop.enabled != on {
		claudeLoop.enabled = on
		close(claudeLoop.change)
		claudeLoop.change = make(chan struct{})
	}
}

func claudeWarmEnabled() bool {
	claudeLoop.Lock()
	defer claudeLoop.Unlock()
	return claudeLoop.enabled
}

// claudeWarmUnread says q doesn't tell what the account's 5-hour window has
// now: by q it isn't running, and q was read before it started over
// (NotReadSince) or is one kept from before (AsOf).
func claudeWarmUnread(q SubscriptionQuota) bool {
	return slices.ContainsFunc(q.Windows, func(w QuotaWindow) bool {
		return w.Name == "5 hours" && w.ResetsAt == nil && (w.NotReadSince != nil || q.AsOf != nil)
	})
}

type warmReadKey struct{}

// readToWarm is the Claude account user's reading for a warm-up, its /usage
// run now when claudeWindows allows (warmRead).
func readToWarm(ctx context.Context, user string) SubscriptionQuota {
	forgetLoginReading(Login{Agent: "claude", User: user})
	return someLoginUsage(context.WithValue(ctx, warmReadKey{}, true), "claude", user)[user]
}

// warmRead says ctx is readToWarm's.
func warmRead(ctx context.Context) bool {
	b, _ := ctx.Value(warmReadKey{}).(bool)
	return b
}

func claudeWarmAvailable(q SubscriptionQuota, now time.Time) bool {
	if q.Error != "" || q.ReadError != "" || q.ReadDeferred || q.AsOf != nil {
		return false
	}
	found := false
	for _, w := range q.Windows {
		if w.Aside || w.Model != "" || w.Lane != "" || w.Text {
			continue
		}
		if w.Span > 0 && w.Used >= 100 {
			return false
		}
		if w.Span != 5*time.Hour || w.Name != "5 hours" || w.inferred || w.Unlimited || w.noShare || w.NotReadSince != nil {
			continue
		}
		if w.Used >= 0 && w.Used < 100 && (w.ResetsAt == nil || w.ResetsAt.After(now)) {
			found = true
		}
	}
	return found
}

// claudeWarmer is the scheduled Claude warm-up, each account at its own
// time of day where it has one (claudeWarmAtOf), read in the zone it was
// set in.
func claudeWarmer(send func(ctx context.Context, configDir string) error) windowWarmer {
	return windowWarmer{path: claudeWarmPath(), now: time.Now, usage: claudeWarmUsage, again: readToWarm, send: warmClaudeLogin(send),
		claude: true, warmed: claudeWarmedNow, unread: claudeReadsHeld, held: claudeHeldFull, ownAt: claudeWarmAtOf,
		zone: warmZone(settings.ClockClaudeWarm, settings.ClockClaudeWarmOf), pause: warmSpacing}
}

// claudeReadsHeld is whether no reading follows a warm-up by itself:
// Claude's allowance, or every one, read only when the user asks.
func claudeReadsHeld() bool { return ClaudeReadsAsked() || readsAsked() }

// claudeWarmAtOf is the Claude accounts' own times of day (settings'
// ClaudeWarmAtOf), "" for one that has none.
func claudeWarmAtOf() map[string]string {
	return ownWarmAts(settings.Load().ClaudeWarmAtOf)
}

// ClaudeWarmAtOf is the Claude account user's own time of day to start
// its 5-hour window at, "off" for none; false when it follows settings'
// ClaudeWarmAts.
func ClaudeWarmAtOf(user string) (string, bool) {
	at, ok := settings.Ref().ClaudeWarmAtOf[strings.ToLower(strings.TrimSpace(user))]
	return at, ok
}

// SetClaudeWarmAt gives the Claude account user a time of day of its own
// ("06:00"), set in zone (the browser's, "" for this computer's), none
// ("off"), or, "", has it follow settings' ClaudeWarmAts again (DD on
// Discord: several accounts, each to start as the last runs out).
func SetClaudeWarmAt(user, at, zone string) error {
	user = strings.ToLower(strings.TrimSpace(user))
	if user == "" {
		return fmt.Errorf("which Claude account?")
	}
	s := settings.Load()
	s.ClaudeWarmAtOf = withOwnWarmAt(s.ClaudeWarmAtOf, user, at)
	s.SetClockZone(settings.ClockClaudeWarmOf(user), zone)
	return settings.Save(s)
}

// forgetClaudeAccountSettings drops the removed Claude account user's own
// daily warm-up time (ClaudeWarmAtOf, its zone with it), or it is listed
// under Warm up for good, as Codex's was (visamzh on X). A settings file
// that can't be read is unknown: nothing is written then (settings.Edit).
func forgetClaudeAccountSettings(user string) error {
	user = strings.ToLower(strings.TrimSpace(user))
	if s := settings.Shared(); user == "" || s.ClaudeWarmAtOf[user] == "" {
		return nil // nothing set for it: no write
	}
	return settings.Edit(func(s *settings.Settings) error {
		of := maps.Clone(s.ClaudeWarmAtOf)
		delete(of, user)
		s.ClaudeWarmAtOf = of
		return nil // its zone goes as the time does (normalClockZones)
	})
}

// claudeHeldFull says whether the Claude account user, read as q, is held at 100% of
// a used-up window rather than spending extra usage: set so for every
// account (ClaudeExtraUsage), or its extra usage at the cap set on its
// Usage credits (Allowance.extraCapped).
func claudeHeldFull(user string, q SubscriptionQuota, now time.Time) bool {
	return ClaudeExtraHeld(user, allowanceOf(q.Windows, now), now)
}
