package gateway

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
)

// magpieChoseKey marks, in a request's context, a call magpie makes for a
// model the user picked in its settings rather than the caller (a web
// search's, an image description's, a Codex title's): the key's models
// don't hold it.
type magpieChoseKey struct{}

func magpieChose(ctx context.Context) context.Context {
	return context.WithValue(ctx, magpieChoseKey{}, true)
}

// keyHolds is the calling key's models, when they hold this request: the
// models it lists, and those a limit of some models it has spent counts
// (access.Identity.Spent, zola_xynb on X), which hold magpie's own calls
// for the key too, as their spend counts in it.
func keyHolds(r *http.Request) (access.Identity, bool) {
	who := access.Caller(r.Context())
	if chose, _ := r.Context().Value(magpieChoseKey{}).(bool); chose {
		if len(who.Spent) == 0 {
			return who, false
		}
		who.Models, who.AccountModels = nil, false
		who.KeyID = "" // nor do the keys a group is bound to (BarredFromGroup)
		return who, true
	}
	// the accounts its agent was set to use alone (HeldToAgent) hold which
	// account serves it, as accountHolds says, not what it may ask for
	return who, who.KeyHeld() || len(who.Spent) > 0
}

// An unrestricted provider needs no inspection of additional model fields.
func keyAllows(r *http.Request, p provider.Provider) func(model string) bool {
	who, held := keyHolds(r)
	if !held || who.AllowsAllModelsOf(p.ID) {
		return nil
	}
	on := p // keep a copy only when the request needs a filter
	return func(model string) bool { return who.AllowsModel(&on, model) }
}

// keyListHolds is keyHolds for a list of models shown to the key: a
// spent limit leaves its models listed, as a spent limit of the whole key
// does, and a request for one is told why it is refused.
func keyListHolds(r *http.Request) (access.Identity, bool) {
	// the accounts its agent was set to use hold which account serves it,
	// not the models listed to it (#8635)
	who := access.Caller(r.Context()).BeforeAgent()
	who.Spent = nil
	if !who.Restricted() {
		return who, false
	}
	if chose, _ := r.Context().Value(magpieChoseKey{}).(bool); chose {
		return who, false
	}
	return who, true
}

// Side routes resolve their own members, including non-chat models.
func keyGroupRefusal(w http.ResponseWriter, who access.Identity, ref string, ms []provider.Member) (int, string) {
	if s, ok := who.SpentOnMembers(ms); ok {
		return spentRefusal(w, s)
	}
	return http.StatusForbidden, keyModelError(who, ref)
}

// Charge the resolved model even when only the requested name is public.
func keyModelRefusal(w http.ResponseWriter, who access.Identity, p *provider.Provider, model, ref string) (int, string) {
	if limit, spent := who.SpentFor(p, model); spent {
		return spentRefusal(w, limit)
	}
	return http.StatusForbidden, keyModelError(who, ref)
}

// groupKeysError is what a key is told of a routing group bound to other
// keys (BarredFromGroup).
func groupKeysError(who access.Identity, g provider.Group) string {
	return fmt.Sprintf("The gateway key %q may not use %s: the routing group is bound to other gateway keys. Bind this key to it in the group's editor on MegaPie's Routing page, or use another model.",
		who.KeyName, g.Ref())
}

// spentRefusal is keyModelRefusal's 429 for the spent limit s.
func spentRefusal(w http.ResponseWriter, s access.SpentScope) (int, string) {
	w.Header().Set("Retry-After", strconv.Itoa(max(1, int(s.Reset.Sub(limitClock()).Seconds()+0.999))))
	w.Header().Set("X-Should-Retry", "false")
	return http.StatusTooManyRequests, s.Why
}

// spentAmong is the spent limit of the key's that counts one of cs, the
// one that resets last when several do.
func spentAmong(who access.Identity, cs []candidate) (access.SpentScope, bool) {
	var out access.SpentScope
	found := false
	for i := range cs {
		c := &cs[i]
		if s, ok := who.SpentFor(&c.p, c.model); ok && (!found || s.Reset.After(out.Reset)) {
			out, found = s, true
		}
	}
	return out, found
}

// accountHolds is the calling key's accounts, when they hold this
// request: magpie's own calls for the key — a web search, a picture
// described, a Codex title — are of the models the user picked, so the
// models don't hold them, but their spend lands on an account or key all
// the same, and the accounts hold them too.
func accountHolds(r *http.Request) (access.Identity, bool) {
	who := access.Caller(r.Context())
	return who, len(who.Accounts) > 0
}

// accountHoldsOn is accountHolds for a way to provider pid that goes
// around routing (Codex's own sign-in): held by a key's or a group's
// accounts, on every provider as ever; by those its agent was set to use
// alone (HeldToAgent), only on a provider they name.
func accountHoldsOn(r *http.Request, pid string) bool {
	who, held := accountHolds(r)
	return held && (!who.AgentOnly() || who.NamesProvider(pid))
}

// groupGiven says a request may use the routing group g: held to some
// models (keyHolds' who and held), as AllowsGroup says; else unless g
// is bound to other keys than its (BarredFromGroup). A call magpie makes for
// a model the user picked in its settings (magpieChose) is held by no
// key, as keyHolds says.
func groupGiven(r *http.Request, who access.Identity, held bool, g provider.Group, ms []provider.Member) bool {
	if held {
		return who.AllowsGroup(&g, ms)
	}
	if chose, _ := r.Context().Value(magpieChoseKey{}).(bool); chose {
		return true
	}
	return !access.Caller(r.Context()).BarredFromGroup(&g)
}

// withGatewayKey says r comes with a gateway key that a routing group bound to
// other keys bars (BarredFromGroup): any key, but on a call magpie makes for
// a model the user picked (magpieChose).
func withGatewayKey(r *http.Request) bool {
	if chose, _ := r.Context().Value(magpieChoseKey{}).(bool); chose {
		return false
	}
	return access.Caller(r.Context()).KeyID != ""
}

// keyGroupFor is provider.GroupFor for the request's gateway key: a bare
// name that is a routing group of the user's the key may not use, and a
// model it may use, is that model for the key, as it would be were there
// no such group — the key is held away from the group, not from the model
// (a group the user named gemini-3.8, a key given google/gemini-3.8
// asking for gemini-3.8). Every other name is GroupFor's.
func keyGroupFor(r *http.Request, id string) (string, bool) {
	gid, ok := provider.GroupFor(id)
	if !ok {
		return gid, ok
	}
	who, held := keyHolds(r)
	if !held && !withGatewayKey(r) {
		return gid, true
	}
	if g, ms, found := provider.FindGroup(gid); !found || groupGiven(r, who, held, g, ms) {
		return gid, true
	}
	if p, model, served := provider.Resolve(id); served && !provider.IsGroupRef(id) && (!held || who.AllowsModel(&p, model)) {
		return "", false
	}
	return gid, true
}

func keyAllowed(r *http.Request, es []provider.Entry) []provider.Entry {
	who, held := keyListHolds(r)
	if !held && !withGatewayKey(r) {
		return es
	}
	return who.FilterCatalog(es)
}

// keyListed is keyAllowed for a list given to a caller (shown, from
// CatalogFor or CatalogOf): a model a routing group listing alone keeps
// out of the lists (provider.GroupStandIns) is the group's there only for
// a caller the group is given. A key that may use none of the groups
// standing in for it is listed the model itself, when it may use it, as
// nothing stands in for it for the key (luckymanjc on Discord, 11-05: a
// key held to every Codex model and his three accounts, his Remote
// magpie's, was listed GPT-6-Luna alone, the one Codex model no group of
// his listed alone). So is one its provider leaves to the groups that have it
// (Provider.HideGrouped). agent is whose list it is, "" no agent's; off is
// the list's own picks (ModelOff), nil for none; a model they leave out
// stays out.
func keyListed(r *http.Request, agent string, shown []provider.Entry, off func(string) bool) []provider.Entry {
	shown = notesUntold(r, keyHeldListed(r, agent, shown, off))
	// a list not made for the agent asking (CatalogOf), and what a group
	// stood in for, still have the providers kept from it
	if kept := provider.KeptFrom(heldAs(r)); kept != nil {
		shown = slices.DeleteFunc(slices.Clone(shown), kept)
	}
	return keyLevelsListed(r, shown)
}

// notesUntold is shown without the user's notes on their routing groups
// (provider.Entry.Note, each group's description in the lists) for a
// caller the gateway is shared with (listTrimmed: a gateway key, or
// another computer): the notes are the owner's own words, as the
// provider labels it isn't told are (toldModels). shown is shared and
// read only, so a list with a note is copied first.
func notesUntold(r *http.Request, shown []provider.Entry) []provider.Entry {
	if !listTrimmed(r) || !slices.ContainsFunc(shown, func(e provider.Entry) bool { return e.Note != "" }) {
		return shown
	}
	shown = slices.Clone(shown)
	for i := range shown {
		shown[i].Note = ""
	}
	return shown
}

// keyHeldListed is keyListed with the notes as they are.
func keyHeldListed(r *http.Request, agent string, shown []provider.Entry, off func(string) bool) []provider.Entry {
	who, held := keyListHolds(r)
	if !held && (!withGatewayKey(r) || !provider.GroupsBound()) {
		return shown
	}
	if ins := provider.GroupStandIns(agent); len(ins) > 0 {
		find := provider.KeptGroupFinder()
		given := func(id string) bool {
			g, ms, ok := find(id)
			return ok && (held && who.AllowsGroup(&g, ms) || !held && !who.BarredFromGroup(&g))
		}
		in := make(map[string]bool, len(shown))
		for _, e := range shown {
			in[e.ID] = true
		}
		shown = slices.Clone(shown)
		for _, s := range ins {
			e := s.Entry
			if in[e.ID] || off != nil && off(e.ID) || held && !who.AllowsModel(e.Provider, e.Model) || slices.ContainsFunc(s.Groups, given) {
				continue
			}
			// beside its provider's other models, where it would be
			// listed were no group listing alone
			at := len(shown)
			for i := len(shown) - 1; i >= 0; i-- {
				if shown[i].Group == "" && shown[i].Provider.ID == e.Provider.ID {
					at = i + 1
					break
				}
			}
			shown = slices.Insert(shown, at, e)
			in[e.ID] = true
		}
	}
	return who.FilterCatalog(shown)
}

// allowedCandidates leaves out of a plan the providers' models the key
// may not use — a model's fallbacks are other models — and the accounts
// and keys it may not either, through a named group too: naming a group
// is not naming its accounts. The plan's order keeps step with what is
// left, and an account the key may not use is said on the plan's left,
// held. members are the group's the key may go to through it
// (AllowedMembers), nil for a model. held says every candidate was an
// account or key the key may not use.
func allowedCandidates(who access.Identity, cs []candidate, pl planned, members []provider.Member) ([]candidate, planned, bool) {
	type ref struct{ provider, model string }
	granted := make(map[ref]bool, len(members))
	for i := range members {
		m := &members[i]
		granted[ref{m.Provider.ID, m.Model}] = true
	}
	out := cs[:0:0]
	order := pl.order[:0:0]
	held := false
	modelAllowed := func(c *candidate) bool {
		return granted[ref{c.p.ID, c.model}] || who.AllowsModel(&c.p, c.model)
	}
	for i := range cs {
		c := &cs[i]
		if !modelAllowed(c) {
			continue // a model the key may not use: skipped, as before
		}
		if !accountAllowed(who, &c.p) {
			held = true
			if i < len(pl.order) {
				w := pl.order[i]
				w.Held, w.HeldBy = true, who.Group
				pl.left = append(pl.left, w)
			}
			continue
		}
		out = append(out, *c)
		if i < len(pl.order) {
			order = append(order, pl.order[i])
		}
	}
	pl.order = order
	// nor is one held for its credits there for a reset to bring back, or
	// one past its cap for a conversation kept strictly on it
	gone := func(c *candidate) bool {
		return !modelAllowed(c) || !accountAllowed(who, &c.p)
	}
	pl.held = lessThose(pl.held, gone)
	pl.capped = lessThose(pl.capped, gone)
	// nor one whose own list lacks the model, asked once those that list
	// it refused the model (unlistedNext)
	var unlisted []candidate
	var unlistedW []Weighed
	for i, c := range pl.unlisted {
		if !gone(&c) {
			unlisted, unlistedW = append(unlisted, c), append(unlistedW, pl.unlistedW[i])
		}
	}
	pl.unlisted, pl.unlistedW = unlisted, unlistedW
	return out, pl, held && len(out) == 0
}

// accountAllowed says the key may use a candidate's account or key: a
// signed-in account by its stable id, kept through renames, a key by its
// fingerprint — "<provider>/<ref>", told apart in lower case, as
// accounts are. A key that lists none uses every account, as keys
// always did.
func accountAllowed(who access.Identity, p *provider.Provider) bool {
	if len(who.Accounts) == 0 {
		return true
	}
	// held to some of a Remote magpie's own accounts: it serves only when
	// it holds the request to them (passOnHold), which one from before
	// wouldn't
	if p.IsRemoteMagpie() {
		if _, held := who.RemoteHeld(p.ID); held && !provider.RemoteHolds(context.Background(), *p) {
			return false
		}
	}
	return who.AllowsAccount(p.ID, p.AccountID())
}

// heldByGroup is r with its caller held to the routing group g's own
// accounts too (Group.Accounts, duanckham on X): a request through the
// group is held to them by everything that holds one to its gateway key's
// accounts (accountHolds, accountAllowed, onKeys, allowedKey), on every
// route, as one rule (access.HeldToGroup). A group with none is r.
func heldByGroup(r *http.Request, g provider.Group) *http.Request {
	if len(g.Accounts) == 0 {
		return r
	}
	who := access.Caller(r.Context()).HeldToGroup(cmp.Or(g.Name, g.ID), g.Accounts)
	return r.WithContext(access.WithIdentity(r.Context(), who))
}

// groupHeld is the name of the first of gs, routing groups a candidate is
// reached through, held to accounts (Group.Accounts) that leave its account
// or key out — by AllowsAccount, a gateway key's rule; "" for none.
func groupHeld(c *candidate, gs []provider.Group) string {
	for _, g := range gs {
		if len(g.Accounts) > 0 && !(access.Identity{Accounts: g.Accounts}).AllowsAccount(c.p.ID, c.p.AccountID()) {
			return cmp.Or(g.Name, g.ID)
		}
	}
	return ""
}

// allowedKey is p sent on the first of its keys in use the calling key
// may use (#905), for the paths that send on one key of the provider
// rather than over its candidates — a Grok or Volcengine video, which is
// asked after on the first key again — in place of the first, which may
// be one the key may not: a key held to a later one is sent on it, and
// refused only when it may use none. A provider of an account keeps its
// one account, checked as it is; one with no account and no key (a local
// ollama) has nothing to hold. A key's own list of models (#474) is not
// weighed here; the paths that can go over the keys do (onKeys, a
// drawing's, the decision path's).
func allowedKey(who access.Identity, p provider.Provider) (provider.Provider, bool) {
	if p.Key == "" {
		return p, p.Account == nil && !who.Bars(p.ID) || accountAllowed(who, &p)
	}
	for _, k := range p.KeysOn() {
		if q := p.WithKey(k); accountAllowed(who, &q) {
			return q, true
		}
	}
	return p, false
}

// A direct request uses only the provider's accounts, in routing order.
func (s *Server) onKeys(w http.ResponseWriter, r *http.Request, p provider.Provider, model, asked string, of planned) ([]candidate, planned, int, string) {
	if provider.StaysHere(r.Context(), p) {
		// it works in a folder on this computer, and the agent asking
		// isn't connected here (local_folder.go)
		return nil, planned{}, http.StatusForbidden, provider.LocalFolderError(p, asked)
	}
	if !of.decides && p.Account == nil && p.Key == "" && len(p.BudgetsOn()) == 0 {
		if who := access.Caller(r.Context()); who.Bars(p.ID) {
			return nil, planned{}, http.StatusForbidden, keyAccountsError(who, asked)
		}
		cs := []candidate{{p: p, model: model, rest: p.ID}}
		of.order = withWeighed(nil, &cs[0], &p, &weighing{}, false, provider.Chat)
		return cs, of, 0, ""
	}
	if who, held := accountHolds(r); held {
		of.accounts = &who
	}
	var cs []candidate
	var pl planned
	if of.decides {
		cs, pl = s.decideKeys(p, model, of.accounts)
	} else {
		q := p.Alone()
		cs, pl = planFor(&q, model, provider.Chat, of)
	}
	if len(cs) > 0 {
		return cs, pl, 0, ""
	}
	if code, msg := pl.keysRefused(w, r, asked); code != 0 {
		return nil, pl, code, msg
	}
	return nil, pl, http.StatusServiceUnavailable, fmt.Sprintf("no key or account of %s may be asked %s now", p.Name, model)
}

func (pl *planned) keysRefused(w http.ResponseWriter, r *http.Request, asked string) (int, string) {
	if slices.ContainsFunc(pl.left, func(w Weighed) bool { return w.Capped > 0 }) {
		msg, back := cappedError(asked, toldTo(access.Caller(r.Context()), pl.left), time.Now())
		retryAfterOn(w, time.Until(back))
		return http.StatusTooManyRequests, msg
	}
	if who := pl.accounts; who != nil {
		if who.Group != "" {
			return http.StatusForbidden, keyListsError(*who, asked, *pl)
		}
		return http.StatusForbidden, keyAccountsError(*who, asked)
	}
	if slices.ContainsFunc(pl.left, func(w Weighed) bool { return w.Barred }) && !slices.ContainsFunc(pl.left, func(w Weighed) bool { return !w.Barred && !w.StandIn }) {
		return http.StatusForbidden, barredError(asked, pl.left)
	}
	return 0, ""
}

// keyModelError is what a request for a model its key may not use is told.
func keyModelError(who access.Identity, model string) string {
	return fmt.Sprintf("The gateway key %q may not use %s; it may use %s. Change the key's models in MegaPie's Gateway page, or use a model it has.",
		who.KeyName, model, strings.Join(who.Models, ", "))
}

// keyAccountsError is what a request every candidate of which was an
// account or key its key may not use is told — or its routing group,
// held to some accounts (who.Group).
func keyAccountsError(who access.Identity, model string) string {
	if who.AgentOnly() {
		return agentAccountsError(who, model)
	}
	also := keyAgentAlso(who)
	if who.Group != "" {
		msg := fmt.Sprintf("The routing group %q is held to some accounts, and none of the accounts or keys behind %s is one of them; it may use %s. Change the group's accounts in MegaPie's Routing page",
			who.Group, model, keyAccountNames(who))
		if who.KeyName != "" {
			msg += fmt.Sprintf(" (and the gateway key %q's in its Gateway page)", who.KeyName)
		}
		return msg + ", or use an account it has." + also
	}
	return fmt.Sprintf("The gateway key %q is not allowed to use the accounts behind %s: no account or key behind it is one the key may use; it may use %s. Change the key's accounts in MegaPie's Gateway page, or use an account it has.",
		who.KeyName, model, keyAccountNames(who)) + also
}

// keyAgentAlso is what a key's 403 adds when the request's agent is set
// to use some accounts alone too: the key's accounts and the agent's
// share none. The agent's are not named: none is the key's, and the
// key's holder may be someone the key was shared with, who is told only
// the accounts the key may use (keyAccountNames).
func keyAgentAlso(who access.Identity) string {
	if who.Agent == "" {
		return ""
	}
	if len(agentAccounts(who.Agent)) == 0 {
		return fmt.Sprintf(" %s is kept from some providers, too (the provider's settings in MegaPie, Advanced, Allowed agents).", agentShown(who.Agent))
	}
	return fmt.Sprintf(" %s is set to use other accounts alone (the provider's settings in MegaPie, Advanced, Accounts by agent).",
		agentShown(who.Agent))
}

// keyListsError is keyAccountsError when some of the accounts the key
// (or its routing group, who.Group) may use are behind the model, left
// out only as they don't serve it: the vendor's list for the account's
// plan leaves it out, or the vendor refused it there lately (pl.unlisted
// the hold kept), or the account's own list in magpie does
// (Weighed.Barred). The accounts serving it are outside the key's, so
// the 403 said no account behind the model was one the key may use, and
// "it may use copilot/<account>" read as a contradiction: the account
// was behind the model, its plan was what left the model out (#9749,
// moooyo: a key held to one of two Copilot accounts, a model only the
// other's plan lists). With none so, it is keyAccountsError
// (groupBarredError for a group).
func keyListsError(who access.Identity, model string, pl planned) string {
	if who.AgentOnly() {
		return agentAccountsError(who, model)
	}
	names := refusalNames(who)
	add := func(to []string, w Weighed) []string {
		if name := names.modelAccount(w); !slices.Contains(to, name) {
			to = append(to, name)
		}
		return to
	}
	var unlisted, barred []string
	serving := false
	pid := ""
	for i := range pl.unlisted {
		// the ones allowedCandidates kept: the key's, its group's members
		if i < len(pl.unlistedW) {
			unlisted = add(unlisted, pl.unlistedW[i])
		}
	}
	for _, w := range pl.left {
		switch {
		case w.Held && w.HeldBy == who.Group:
			// held by allowedCandidates: an account the key may not use,
			// so it is never named to the key's holder, who may be a
			// friend the key was shared with; the user's own trace and
			// the Requests page name it
			serving = true
		case w.Barred && who.AllowsAccount(w.barredAccount[0], w.barredAccount[1]):
			barred = add(barred, w)
			pid = cmp.Or(pid, w.Provider)
		}
	}
	if len(unlisted) == 0 {
		if len(barred) == 0 {
			return keyAccountsError(who, model)
		}
		if who.Group != "" {
			return groupBarredError(who, model, barred, pid)
		}
	}
	var why []string
	if len(unlisted) > 0 {
		why = append(why, fmt.Sprintf("%s doesn't serve %s on its plan: its provider's list of models for the account leaves it out, or the provider refused it there lately",
			strings.Join(unlisted, ", "), model))
	}
	if len(barred) > 0 {
		why = append(why, fmt.Sprintf("%s has its own list of models in MegaPie, which leaves out %s (add it in Providers → the account's Models, or with megapie provider account-models %s)",
			strings.Join(barred, ", "), model, pid))
	}
	accounts := keyAccountNames(who)
	held := fmt.Sprintf("The gateway key %q is held to some accounts (%s)", who.KeyName, accounts)
	change := "Change the key's accounts in MegaPie's Gateway page"
	if who.Group != "" {
		held = fmt.Sprintf("The routing group %q is held to some accounts (%s)", who.Group, accounts)
		change = "Change the group's accounts in MegaPie's Routing page"
	}
	msg := held + ". Of those, " + strings.Join(why, "; and ") + "."
	if serving {
		msg += " An account outside them serves it."
	}
	return msg + " " + change + ", or use a model its accounts serve." + keyAgentAlso(who)
}

// The group's own list and each account's model list can disagree (#8603).
func groupBarredError(who access.Identity, model string, barred []string, pid string) string {
	return fmt.Sprintf("The routing group %q is held to some accounts (%s). Of those, %s has its own list of models in MegaPie, which leaves out %s, and the accounts or keys serving it are not the group's. Add it in Providers → the account's Models, or with megapie provider account-models %s; or change the group's accounts in MegaPie's Routing page.",
		who.Group, keyAccountNames(who), strings.Join(barred, ", "), model, pid)
}

// agentAccountsError is keyAccountsError for a request held by the
// accounts its agent was set to use alone (HeldToAgent): the account or
// key set for it is off, resting with no other to take its place, or
// doesn't serve the model. keptError when the model's provider is kept to
// other agents.
func agentAccountsError(who access.Identity, model string) string {
	if msg := keptError(who, model); msg != "" {
		return msg
	}
	set := agentShown(who.Agent) + " is"
	if who.Agent == OwnAgent {
		set = "MegaPie's own requests are"
	}
	return fmt.Sprintf("%s set to use %s alone, and none of the accounts or keys behind %s is one of them. Change it in the provider's settings in MegaPie (Advanced, Accounts by agent), or use a model it serves.",
		set, keyAccountNames(who), model)
}

// keptError is agentAccountsError for a model of a provider kept to other
// agents than who's (Provider.OnlyAgents), "" for any other: its provider
// by its id, as the model's own is, which a caller the gateway is shared
// with may be told (toldModels).
func keptError(who access.Identity, model string) string {
	p, _, ok := resolveServed(model)
	switch {
	case ok && who.Bars(p.ID):
		model = p.ID
	case len(agentAccounts(who.Agent)) > 0 || !slices.ContainsFunc(who.Accounts, access.IsNone):
		return ""
	}
	who1 := agentShown(who.Agent) + " may not use it"
	switch who.Agent {
	case OwnAgent:
		who1 = "MegaPie's own requests may not use it"
	case "", "other": // agentOf's for a request that names none
		who1 = "MegaPie can't tell which agent this request is from, so it may not use it"
	}
	return fmt.Sprintf("%s is kept to other agents: %s. Change it in the provider's settings in MegaPie (Advanced, Allowed agents), or use another provider's model.", model, who1)
}

// groupsHeldError is what a request is told when every account or key
// left was one a routing group it went through — a group in the group, a
// group a fallback reached — is held away from (Weighed.HeldBy). A Barred
// row that passed a group's hold in planLevel (groupMay) is one the group
// may use that leaves the model out of its own list: that list is named,
// as groupBarredError does (#8603).
func groupsHeldError(names *quotaScope, model string, left []Weighed) string {
	var by, barred []string
	pid := ""
	for _, w := range left {
		if w.HeldBy != "" && !slices.Contains(by, w.HeldBy) {
			by = append(by, w.HeldBy)
		}
		if !w.Barred || !w.groupMay {
			continue
		}
		if name := names.modelAccount(w); !slices.Contains(barred, name) {
			barred = append(barred, name)
		}
		pid = cmp.Or(pid, w.Provider)
	}
	if len(barred) > 0 {
		return fmt.Sprintf("The routing group %s holds %s to some accounts. Of those, %s has its own list of models in MegaPie, which leaves out the model. Add it in Providers → the account's Models, or with megapie provider account-models %s; or change the group's accounts in MegaPie's Routing page.",
			strings.Join(by, ", "), model, strings.Join(barred, ", "), pid)
	}
	return fmt.Sprintf("Every account or key behind %s is one the routing group %s is held away from: it is held to other accounts, or names another account for the model. Change the group's accounts in MegaPie's Routing page, or use an account it has.",
		model, strings.Join(by, ", "))
}

// keyAccountNames is the key's accounts as an error message shows them:
// named as the accounts list names them, "<provider>/<user>" where a
// provider has the account now, the id alone otherwise.
func keyAccountNames(who access.Identity) string {
	accounts := who.ShownAccounts()
	if len(accounts) == 0 {
		return "none"
	}
	if names := refusalNames(who); names != nil {
		accounts = slices.DeleteFunc(accounts, func(a string) bool {
			pid, id, _ := strings.Cut(a, "/")
			return !names.names(pid, id)
		})
		if len(accounts) == 0 {
			return "accounts selected by the owner"
		}
	}
	return access.AccountsShown(provider.AccountNames(), accounts)
}

// resolveServed is what serve and count_tokens take id to be:
// provider.Resolve, else a bare claude-* id no list has as the Claude
// subscription's (provider.ClaudeUnlisted). A key's hold is checked
// against the same, so a key held to some models is refused such an id as
// it is "claude/<id>".
func resolveServed(id string) (provider.Provider, string, bool) {
	if p, model, ok := provider.Resolve(id); ok {
		return p, model, true
	}
	return provider.ClaudeUnlisted(id)
}

// Charge model limits against the resolved ID. A caller refused a bare
// name must not learn which provider serves it.
func (m *modelRoute) checkKey(w http.ResponseWriter, r *http.Request, p *provider.Provider, model string, g provider.Group, ms []provider.Member) (access.Identity, bool, *modelRefusal) {
	who, held := keyHolds(r)
	name := m.named
	status := http.StatusForbidden
	var msg string
	if g.ID != "" {
		if groupGiven(r, who, held, g, ms) {
			return who, held, nil
		}
		if m.mapped() {
			name = g.Ref()
		}
		if who.BarredFromGroup(&g) {
			msg = groupKeysError(who, g)
		} else {
			msg = keyModelError(who, name)
		}
	} else {
		if !held || who.AllowsModel(p, model) {
			return who, held, nil
		}
		if m.mapped() {
			name = p.ID + "/" + model
		}
		status, msg = keyModelRefusal(w, who, p, model, name)
	}
	return who, held, &modelRefusal{status, "model not allowed for the gateway key", msg}
}

// keyGiven says the request's key may use the model or group id names.
// Not inlined: a provider by value twice, 5 KB, was on the stack of every
// request that asked for a pick, with one set or not.
//
//go:noinline
func keyGiven(r *http.Request, who access.Identity, held bool, id string) bool {
	if g, ms, isGroup := provider.FindGroup(id); isGroup {
		return groupGiven(r, who, held, g, ms)
	}
	if !held {
		return true
	}
	var p provider.Provider
	model, ok := provider.ResolveTo(&p, id)
	return ok && who.AllowsModel(&p, model)
}
