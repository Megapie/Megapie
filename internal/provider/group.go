package provider

import (
	"cmp"
	"maps"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/lazyre"
)

// GroupPrefix starts a group's id in the catalog: "group/<id>".
const GroupPrefix = "group/"

// GroupIDOf is the group id a ref names ("group/<id>", or a found group's
// "auto/<model>": CanonicalRef), with spaces and the [1m] mark Claude Code
// puts on a 1M window taken off, as an agent's own settings carry it. ok is
// false for a ref that isn't a group's.
func GroupIDOf(ref string) (string, bool) {
	return strings.CutPrefix(CanonicalRef(strings.TrimSuffix(strings.TrimSpace(ref), "[1m]")), GroupPrefix)
}

// Affinities are how long a conversation stays with the key or account that
// answered it: "" auto, as long as what the vendor cached of it is worth
// keeping; for the whole session; within a turn only, free to move when
// the user speaks again; never; or strictly: for the whole session, never
// moved to another key or account however it answers (#1797).
var Affinities = []string{"", AffinitySession, AffinityTurn, AffinityOff, AffinityStrict}

const (
	AffinitySession = "session"
	AffinityTurn    = "turn"
	AffinityOff     = "off"
	// AffinityStrict keeps a conversation on the key or account that
	// answered it whatever happens: resting, all but used up or past the
	// usage cap set on it, it is still the one asked, and its error goes
	// to the agent rather than the conversation to another. A usage cap
	// still keeps new conversations off it. A refusal by the vendor's
	// safety filter is the exception: it is about the words, which that
	// account refuses every time, so the others are asked after it, and
	// the one that answers keeps the conversation.
	AffinityStrict = "strict"
)

func (g Group) routes() []string {
	return slices.DeleteFunc(slices.Clone(g.Members), g.IsOff)
}

// IsOff is whether the group's member id is switched off.
func (g Group) IsOff(id string) bool { return slices.Contains(g.Off, id) }

// FirstTokenLongest is the most seconds a provider's own FirstToken may
// give a reply to begin: the gateway gives a vendor 10 minutes to send
// its headers (upstreamHeaderWait).
const FirstTokenLongest = 600

// Group is a routing group.
type Group struct {
	Incompatible bool `json:"incompatible,omitempty"`

	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Members []string `json:"members"` // "provider/model[:effort]", in order (see MemberEffort)
	// Former are the ids it had before a rename (RenameGroup), newest
	// last: a request still asking group/<old> is routed to it, until a
	// group takes that id for its own (xinvxueyuan on Discord).
	Former []string `json:"former,omitempty"`
	// ListedAs is the id agents are given for it in place of its own
	// (煮酒 on Discord, as a model's "Listed as" is): group/GLM-5.3-Flash
	// for the group glm-5.3-flash, whose id is lowercase. The catalog,
	// /v1/models and the lists written into agents name it so
	// (Group.Ref); a request for group/<listed>, in any case, is the
	// group's (CanonicalRef), and group/<id> stays it too. Empty: listed
	// by its id. Never another group's id, former id or listed name, nor
	// a found group's.
	ListedAs string `json:"listedAs,omitempty"`
	Routing  string `json:"routing,omitempty"` // as Provider.Routing, over all the members' keys and accounts
	// RoutedAt is when the user last changed Routing (SaveGroup): a
	// conversation the group last answered before it is routed the new
	// way at its next turn under Stays: Auto, whatever its old member
	// cached, as a reorder of a provider's accounts is (NoteReordered;
	// #6708: picked by hand to A, then Use before expiry, the
	// conversation stayed on A by a 2.8k-token cache)
	RoutedAt time.Time `json:"routedAt,omitzero"`
	// BehindAt is, per member as Members spells it, when the user last put
	// another ahead of it: one added, moved or switched on there, or made the first of all
	// (behindAt). A conversation the member last answered before that is
	// routed anew at its next turn, as RoutedAt has the whole group's;
	// an edit that puts nothing ahead of it leaves the conversation, and
	// its cache, where it is (missdeerme on X: the models of a group
	// changed, the open conversation stayed on the old one)
	BehindAt map[string]time.Time `json:"behindAt,omitempty"`
	// Off are the members switched off: kept where they are in the
	// order, but sent nothing until switched on again, so trying a group
	// without one doesn't mean taking it out.
	Off []string `json:"off,omitempty"`
	// Context is how long a request every member takes, in tokens. It,
	// Output and Levels are read off the members (resolvedGroup).
	Context int `json:"context,omitempty"`
	// Output is the longest reply every member gives, in tokens.
	Output int `json:"output,omitempty"`
	// Levels are the reasoning levels every member has, lowest first.
	Levels []string `json:"levels,omitempty"`
	// Caps are, for the members (as Members spells them) held to some,
	// how many of the group's requests each may have in flight at once
	// (sloceanxc on X; MemberCap): one full is passed over for the next
	// member in the group's order with room, and with every member full
	// the request waits as for a key's MaxConcurrency.
	Caps map[string]int `json:"caps,omitempty"`
	// Accounts hold the group to some accounts or keys of the providers
	// they name (duanckham on X: a personal and a company GPT account,
	// each group's tasks on its own), as a gateway key's account list
	// does (#905) and in its form, "<provider>/<account stable id or key
	// fingerprint>": a request through the group is sent only on those
	// of a provider it names, a provider it names none of on every
	// account it has. Empty, every account of every member serves.
	Accounts []string `json:"accounts,omitempty"`
	// Keys bind the group to some gateway keys (access.Key.ID; Xerxes754
	// on X: a group for one or two keys alone). Set, a request with
	// another key may neither use the group nor see it in a model list,
	// whatever models that key may use; a key issued under one of them
	// may, as it may what its issuer may. A request with no key (this
	// computer's own) is held by no key and passes. Empty, every key the
	// group is given passes, as before. Saved, nil keeps the group's
	// (SaveGroup), so a caller that doesn't know of them leaves them be;
	// empty clears them.
	Keys []string `json:"keys,omitempty"`
	// Auto is set on a group magpie found: one model served by several
	// providers. It is derived, never stored.
	Auto bool `json:"auto,omitempty"`
	// Spelled is how a vendor spells the model of a group magpie found
	// (auto-…), which agents are given it by: auto/<Spelled> (Ref). It is
	// derived from the members each time the groups are read, never stored.
	Spelled string `json:"-"`
	// Hidden is stored for a found group the user removed.
	Hidden bool `json:"hidden,omitempty"`
	// Disabled is a group of the user's switched off (PAMI on Discord):
	// kept on the Routing page as it is, but not offered to agents, a
	// request to it turned away with a word of why, and skipped where
	// another group has it in it, until switched on again (SwitchGroup).
	// Only SwitchGroup changes it: a save keeps it as it was.
	Disabled bool `json:"disabled,omitempty"`
}

// Member is one of a group's models as it resolves now.
type Member struct {
	ID       string // the group's member it is
	Provider Provider
	Model    string // what the vendor is asked for
	// At is its place among the group's members that can serve now.
	At int
}

// Groups lists the user's groups, then those magpie found, hidden ones
// too (marked so), in the order the user put them in (SetGroupOrder) where
// they did: the Routing page, the gateway's model list, the CLI and the
// TUI all list them so.
func Groups() []Group {
	return groupsIn(providerEntries())
}

// groupsIn is the groups among entries (Groups), built once while a
// request holds the catalog: a request looked its group up by building
// every group again, matching each pattern and finding the automatic
// groups over every model (FindGroup, then the groups' entries). Each
// caller gets a copy of its own to change.
func groupsIn(entries []Entry) []Group {
	return cloneGroups(heldFrom("groups", entries, buildGroupsIn))
}

// sharedGroups is Groups for a caller that only reads them: no copy, so
// nothing it is given may be changed. PublicRef, asked for every model a
// page lists, copied every group and its rules each time (115 MB of a live
// magpie's 2.6 GB in a minute and a half).
func sharedGroups() []Group {
	return heldFrom("groups", providerEntries(), buildGroupsIn)
}

// sharedGroupsIn is groupsIn without the copy, for a caller that only
// reads them: a group found in it is copied alone (cloneGroup). A routing
// group's lookup (FindGroup, GroupFinder) copied every group and its
// rules for the one it wanted, each time: 4 MB of the window's 15-second
// drift poll, and once per request on a group.
func sharedGroupsIn(entries []Entry) []Group {
	return heldFrom("groups", entries, buildGroupsIn)
}

// cloneGroup is g with nothing shared with it (cloneGroups).
func cloneGroup(g Group) Group { return cloneGroups([]Group{g})[0] }

// GroupsBound says some routing group is bound to gateway keys
// (Group.Keys), read from the groups held for the catalog, no copy made:
// a model list for a key no group binds needs no other look.
func GroupsBound() bool {
	return slices.ContainsFunc(sharedGroups(), func(g Group) bool { return len(g.Keys) > 0 })
}

// cloneGroups is gs with nothing shared with it: no slice, map or pointer
// of a group or its rules.
func cloneGroups(gs []Group) []Group {
	if gs == nil {
		return nil
	}
	out := make([]Group, len(gs))
	for i, g := range gs {
		g.Members, g.Off, g.Levels = slices.Clone(g.Members), slices.Clone(g.Off), slices.Clone(g.Levels)
		g.Accounts, g.Keys, g.Former = slices.Clone(g.Accounts), slices.Clone(g.Keys), slices.Clone(g.Former)
		g.Caps, g.BehindAt = maps.Clone(g.Caps), maps.Clone(g.BehindAt)
		out[i] = g
	}
	return out
}

// groupsBuilt counts buildGroupsIn, for the test that a held request
// builds the groups once.
var groupsBuilt atomic.Int64

func buildGroupsIn(entries []Entry) []Group {
	groupsBuilt.Add(1)
	f := heldOf("file", load)
	return sameModelGroups(entries, f.Groups)
}

func AutoGroupID(model string) string { return "auto-" + Slug(catalog.RoutingModel(windowless(model))) }

var groupDots = lazyre.New(`\.{2,}`)

// GroupSlug derives a group's own id from a name as Slug does, the dots
// kept: "GPT 6.1 Sol" → "gpt-6.1-sol", so an agent sending group/<id> sends
// the model's name as harnesses that price or tune by it read it (#968). A
// run of dots is one, and none starts or ends it. The ids magpie finds
// (auto-…) stay Slug's, so no id saved before changes.
func GroupSlug(name string) string {
	s := strings.Join(strings.FieldsFunc(strings.ToLower(name), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '.'
	}), "-")
	return strings.Trim(groupDots.ReplaceAllString(s, "."), "-.")
}

func AutoGroupOf(_, model string) string { return AutoGroupID(model) }

func entryKey(e Entry, _ map[string]string) string { return catalog.RoutingModel(windowless(e.Model)) }

// MergeName is the name the groups magpie finds merge p's model by, when
// the user said nothing of it: its id as vendors agree on it (sameModel),
// with the maker's name its vendor left off put back (unprefixed) or the
// one it put in front taken off (makerGlued), the release a dated or
// unnumbered id is (catalog.Release), for an id models.dev knows
// no model by the model its vendor's name for it is (namedAs), without a
// context window it is offered at (mergeName). name is the vendor's name
// for the model.
func MergeName(p Provider, model, name string) string {
	return mergeKeyIn(p.Catalogs(), p.ID, model, name, nil)
}

// mergeKey is mergeKeyIn with pid's catalogs, as the providers list it,
// and the name pid's list gives the model, read only for an id models.dev
// knows no model by (namedAs reads it for no other).
func mergeKey(pid, model string, same map[string]string) string {
	name := ""
	if same[pid+"/"+model] == "" && unknownID(model) {
		name = modelNameOf(pid, model)
	}
	return mergeKeyIn(catalogsOfProvider(pid), pid, model, name, same)
}

// modelNameOf is the name provider pid's list gives its model, "" for
// none: the vendor's, not one the user gave it (sharedEntry's Default).
// It reads the list kept across a hold (keptAvailable), not the picks
// made of it, as a request's path asks it of every model it weighs.
func modelNameOf(pid, model string) string {
	p := lookIn(sharedAll(), pid)
	if p == nil || p.ID != pid {
		return ""
	}
	for _, m := range p.keptAvailable() {
		if m.ID == model {
			return m.Name
		}
	}
	return ""
}

// unknownID is whether models.dev knows no model by id, however it is
// spelt (catalog.Spelling), a window after an "@" left off.
func unknownID(id string) bool { return catalog.Spelling(windowless(id)) == "" }

// makerGlued is the model a vendor's id is when the vendor puts its own
// or the maker's name in front of the model's id with an "_", as
// AutoClaw lists GLM-5.3-Flash as zai_glm-5.3-flash and the Coding
// Plan's GLM-5.3 as zaicoding_glm-5.3 (cxzlw on Discord: each was a group
// of AutoClaw's two accounts apart from ZCode's, WorkBuddy's and
// CodeArts' GLM-5.3): the spelling models.dev gives the model after it
// (catalog.Spelling), where the words before it are letters alone and it
// starts with one, and a version in it (foundModel). models.dev lists no
// bare id so made, so none it knows
// moves; one whose rest it knows no model by stays its own, and the rest
// is the whole model, never a part of it: zai_glm-5.3-flashx-legal is
// glm-5.3-flashx-legal, not glm-5.3-flash. "" for any other id.
func makerGlued(id string) string {
	m := strings.ToLower(lastPart(windowless(id)))
	for i := 0; i < len(m); i++ {
		if m[i] != '_' {
			continue
		}
		maker, rest := m[:i], m[i+1:]
		if !makerWords(maker) {
			return ""
		}
		if rest == "" || rest[0] < 'a' || rest[0] > 'z' {
			continue
		}
		if s := catalog.Spelling(rest); foundModel(s) {
			return s
		}
	}
	return ""
}

// foundModel is whether s, a spelling models.dev gives a model
// (catalog.Spelling), names one model that makerGlued or namedAs may
// take an id to: an id, with no space, and with a version in it. models.dev
// lists words a vendor's router or tier goes by as models too ("auto",
// "fast", "free", "large", "glm-latest"), each vendor's its own, so
// AutoClaw's zai_auto or a model named Fast joins nobody's.
func foundModel(s string) bool {
	return s != "" && !strings.ContainsFunc(s, unicode.IsSpace) && strings.ContainsAny(s, "0123456789")
}

// makerWords is whether s is a name a vendor puts before a model's id:
// words of letters a-z joined by "_" or "-" ("zai", "zai_coding").
func makerWords(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < 'a' || c > 'z') && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

// namedAs is the model a vendor's id is by the name the vendor gives it
// alone (name), for an id models.dev knows no model by: Qoder lists
// GLM-5.3 as gmodel and GLM-5.3-Flash as gfmodel, named so, which made a
// group of Qoder and Qoder CN apart from the one ZCode, WorkBuddy and
// CodeArts serve the model in (cxzlw on Discord). The name is the model
// only where models.dev knows a model by it (catalog.Spelling), with a
// version in it (foundModel), spelt as SameModel spells ids, so GLM-5.3-Flash is never GLM-5.3 nor
// GLM-5.3-FlashX; and a tag after it naming the vendor itself, "(Qoder)"
// on Qoder's, is no part of it (ownTagless). An id models.dev knows keeps
// its own: a relay's k3.1-pro named "K3.1 Pro" is k3.1-pro. "" for any
// other id or name.
func namedAs(pid, model, name string) string {
	name = strings.TrimSpace(name)
	if name == "" || name == model || !unknownID(model) {
		return ""
	}
	n := ownTagless(pid, name)
	if mergeName(n) == mergeName(model) {
		return ""
	}
	if s := catalog.Spelling(n); foundModel(s) {
		return s
	}
	return ""
}

// ownTagless is a model's name without a tag after it in brackets that
// names the provider pid lists it under, as its id begins: "GLM-5.3"
// for Qoder's or Qoder CN's "GLM-5.3 (Qoder)". Any other tag ("(high)",
// "(Preview)") stays.
func ownTagless(pid, name string) string {
	t := strings.TrimSpace(name)
	if !strings.HasSuffix(t, ")") {
		return name
	}
	i := strings.LastIndexByte(t, '(')
	if i <= 0 {
		return name
	}
	letters := func(s string) string {
		return strings.Map(func(r rune) rune {
			if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, strings.ToLower(s))
	}
	tag := letters(t[i+1 : len(t)-1])
	if tag == "" || !strings.HasPrefix(letters(pid), tag) {
		return name
	}
	return strings.TrimSpace(t[:i])
}

// catalogsOfProvider is the provider pid's Catalogs, none for a provider there
// isn't.
func catalogsOfProvider(pid string) []string {
	if p := lookIn(sharedAll(), pid); p != nil && p.ID == pid {
		return p.Catalogs()
	}
	return nil
}

// unprefixedOf is the model pid's catalogs say its model is, listed with
// the maker's name left off (catalog.Unprefixed), "" for none.
func unprefixedOf(pid, model string) string {
	return catalog.Unprefixed(catalogsOfProvider(pid), model)
}

// releaseOf is the release of a model pid's model is, by a snapshot date
// in its id or by pid's catalogs (catalog.Release), "" for none.
func releaseOf(pid, model string) string {
	return catalog.Release(catalogsOfProvider(pid), windowless(model))
}

// mergeKeyIn is what the groups magpie finds merge pid's model by: the
// model the user said it is the same as (same, by "<provider>/<model>"),
// spelt as vendors agree on it, else the model pid's catalogs (cs) say an
// id it lists with the maker's name left off is (catalog.Unprefixed: Kimi
// Code's k3.1-pro is kimi-k3.1-pro), else the release of a model an id
// is by its snapshot date or by what pid's catalogs say of it
// (catalog.Release: Volcengine's deepseek-v4-1-flash-261214, OpenCode
// Go's deepseek-v4.1-flash named DeepSeek V4.1 Flash 1214, are
// deepseek-v4.1-flash-1214), else the model an id with a name put
// in front is, or an id models.dev doesn't know is by the vendor's name
// for it, name (foundAs: AutoClaw's zai_glm-5.3-flash, Qoder's gmodel
// named GLM-5.3), else its own id so spelt.
func mergeKeyIn(cs []string, pid, model, name string, same map[string]string) string {
	if v := same[pid+"/"+model]; v != "" {
		return mergeName(v)
	}
	if v := editionTwins[pid+"/"+model]; v != "" {
		return mergeName(v)
	}
	if v := catalog.Unprefixed(cs, model); v != "" {
		return mergeName(v)
	}
	if v := catalog.Release(cs, windowless(model)); v != "" {
		return mergeName(v)
	}
	if v := foundAs(pid, model, name); v != "" {
		return mergeName(v)
	}
	return mergeName(model)
}

// foundAsOf is foundAs of provider pid's model, its name read from pid's
// list only for an id models.dev knows no model by.
func foundAsOf(pid, model string) string {
	if v := makerGlued(model); v != "" {
		return v
	}
	if !unknownID(model) {
		return ""
	}
	return namedAs(pid, model, modelNameOf(pid, model))
}

// foundAs is the model a vendor's id that is not the model's own is, by
// the maker's name it put in front (makerGlued) or by its name
// (namedAs), "" for neither.
func foundAs(pid, model, name string) string {
	if v := makerGlued(model); v != "" {
		return v
	}
	return namedAs(pid, model, name)
}

// mergeName is id as vendors agree on it (sameModel), without the context
// window a plugin offers the model at (windowless): the Cursor plugin's
// claude-haiku-5-5@1m and claude-opus-5-5@300k, the grok plugin's
// grok-4.7@500k are each the same model, at the same price per token,
// asked for at a window of its own (modelWindow), so they join the group
// of claude-haiku-5-5 another provider serves (Will on Discord: ticking
// claude-haiku-5-5@1m in Cursor left auto/claude-haiku-5-5 without it).
// A group's members already differ in window by provider.
func mergeName(id string) string { return sameModel(windowless(id)) }

// windowless is id without the context window it names after an "@"
// (modelWindow, and a Grok one without its k: grokWindow); any other id,
// a Vertex snapshot's @20260801 included, as it is.
func windowless(id string) string {
	if !strings.Contains(id, "@") {
		return id
	}
	t := strings.TrimSpace(id)
	l := strings.ToLower(t)
	m := modelWindow.FindStringSubmatch(l)
	if m == nil {
		m = grokWindow.FindStringSubmatch(l)
	}
	if m == nil {
		return id
	}
	if len(l) == len(t) {
		return t[:len(m[1])] // as the vendor spells it
	}
	return m[1]
}

// windowTokens is the context window, in tokens, an id offers its model at
// after an "@" (windowless): 300000 for claude-opus-5-5@300k, 1000000 for
// @1m, 131072 for grok-4.7@131072; 0 for an id at no window.
func windowTokens(id string) int64 {
	w := windowless(id)
	if w == id {
		return 0
	}
	n := strings.ToLower(strings.TrimSpace(id))
	n = n[strings.LastIndexByte(n, '@')+1:]
	mul := int64(1)
	switch {
	case strings.HasSuffix(n, "k"):
		mul, n = 1000, n[:len(n)-1]
	case strings.HasSuffix(n, "m"):
		mul, n = 1000000, n[:len(n)-1]
	}
	v, err := strconv.ParseInt(n, 10, 64)
	if err != nil {
		return 0
	}
	return v * mul
}

// editionTwins are the models a vendor's international edition lists
// under another id than its China edition does, which are the same model:
// the found groups merge each with its twin, as they merge Qoder's and
// Trae's two editions by their one id (Kts6M2fwWN43967 on X: WorkBuddy and
// WorkBuddy AI stayed two rows). The user's own "same as" (ModelSameAs)
// is read first. WorkBuddy AI lists deepseek-v4.1-flash under its paid
// id, -sg, which the product config names as the free id's paid id
// (allowPaidSwitch), so a signed-in account may list that one alone.
var editionTwins = map[string]string{
	"workbuddy-ai/deepseek-v4.1-flash-sg": "deepseek-v4.1-flash",
}

// GoneAutoGroup reports whether ref names a group magpie found that is gone
// with its model: there is no such group now and no provider serves the
// model.
func GoneAutoGroup(ref string) bool {
	gid, ok := GroupIDOf(ref)
	if i := strings.LastIndex(gid, ":"); i > 0 && slices.Contains(MemberEfforts, gid[i+1:]) {
		gid = gid[:i]
	}
	if !ok || !strings.HasPrefix(gid, "auto-") || gid == "auto-" {
		return false
	}
	entries := providerEntries()
	if _, ok := groupOf(sharedGroupsIn(entries), gid); ok {
		return false
	}
	served, _ := groupCatalog(entries)
	return !slices.ContainsFunc(served, func(e Entry) bool { return AutoGroupID(e.Model) == gid })
}

func foundGroups(entries []Entry) []Group {
	available, _ := groupCatalog(entries)
	return autoGroupsOf(available, nil, 2)
}

// foundFrom is entries with idle's models it lacks, each provider's in
// the Providers order, so a provider on again is back in its place.
func foundFrom(entries, idle []Entry) []Entry {
	have := make(map[string]bool, len(entries))
	for _, e := range entries {
		have[e.ID] = true
	}
	// idle's models entries lacks, in a list of their own only when there
	// are any: most often there are none
	var lack []Entry
	for _, e := range idle {
		if !have[e.ID] {
			lack = append(lack, e)
		}
	}
	idle = lack
	if len(idle) == 0 {
		return entries
	}
	at := map[string]int{}
	for i, p := range All() {
		at[p.ID] = i
	}
	pos := func(e Entry) int {
		if i, ok := at[e.Provider.ID]; ok {
			return i
		}
		return len(at)
	}
	out := append(append(make([]Entry, 0, len(entries)+len(idle)), entries...), idle...)
	slices.SortStableFunc(out, func(a, b Entry) int { return cmp.Compare(pos(a), pos(b)) })
	return out
}

// autoGroups are the models more than one provider serves under the
// same name — however each vendor spells it (see sameModel), or as the
// user said one is the same as another (same: settings' ModelSameAs) — in
// the order the providers were added.
func autoGroups(entries []Entry, same map[string]string) []Group {
	return autoGroupsOf(entries, same, 2)
}

func autoGroupsOf(entries []Entry, same map[string]string, least int) []Group {
	var order []string
	by := map[string][]Entry{}
	for _, e := range entries {
		k := entryKey(e, same)
		if k == "" || Slug(k) == "" {
			continue
		}
		i := slices.IndexFunc(by[k], func(o Entry) bool { return o.Provider.ID == e.Provider.ID })
		if i < 0 {
			if by[k] == nil {
				order = append(order, k)
			}
			by[k] = append(by[k], e)
		} else if o := by[k][i]; windowless(o.Model) != o.Model && (windowless(e.Model) == e.Model || windowTokens(e.Model) > windowTokens(o.Model)) {
			// a provider that serves the model unsized and at a window
			// (grok-4.7 and grok-4.7@500k) is in the group by the model;
			// one that serves it at windows only, by the longest, at the
			// same price per token (the owner, 11-29: Cursor's
			// gemini-4-neon@300k was in auto/gemini-4-neon over its @1m)
			by[k][i] = e
		}
	}
	var out []Group
	for _, k := range order {
		es := by[k]
		if len(es) < 2 || k == "" {
			continue
		}
		// the model's own name: one a user gave it is that provider's alone
		own := func(e Entry) string {
			if e.Default != "" {
				return e.Default
			}
			return e.Name
		}
		g := Group{ID: "auto-" + Slug(k), Name: cmp.Or(own(es[0]), windowless(es[0].Model)), Auto: true, Routing: Ordered, Disabled: true}
		for _, e := range es {
			g.Members = append(g.Members, e.ID)
			if g.Name == es[0].Model && own(e) != e.Model {
				g.Name = own(e) // a vendor that names it, over one that only lists its id
			}
		}
		// the name goes with the id agents are given (auto/<Spelled>): the
		// one models.dev gives that spelling, else, where no vendor names
		// it, that spelling itself, not the first provider's (XYenon on
		// Discord: glm-5-3-flash beside auto/glm-5.3-flash). A group the
		// user changed is stored with their name, never this one.
		g.Spelled = spelledIn(g, nil)
		if n := catalog.NameOf(g.Spelled); g.Spelled != "" && n != "" {
			g.Name = n
		} else if g.Spelled != "" && g.Name == es[0].Model {
			g.Name = g.Spelled
		}
		out = append(out, g)
	}
	return out
}

// sameModel is a model's name as vendors agree on it: catalog.SameModel,
// which says what it keeps and what it folds.
func sameModel(id string) string { return catalog.SameModel(id) }

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// FindGroup looks a group up by its catalog id ("group/<id>") and resolves
// its members; one not ready now is left out.
func FindGroup(id string) (Group, []Member, bool) {
	return GroupFinder()(id)
}

func MembersOf(g Group) []Member {
	entries := providerEntries()
	return membersIn(entries, nil, g)
}

// NoChatMembersOf are the members of such a group no chat goes to
// (noChatIn), which MembersOf leaves out: a group of those alone is
// planned by them.
func NoChatMembersOf(g Group) []Member {
	entries := providerEntries()
	find := entriesBy(entries)
	all := slices.DeleteFunc(slices.Clone(sharedGroupsIn(entries)), func(x Group) bool { return x.ID == g.ID })
	kept := func(p Provider, model string) bool { return noChatIn(entries, find, p, model) != "" }
	return slices.DeleteFunc(membersFound(entries, find, append(all, cloneGroup(g)), cloneGroup(g), kept),
		func(m Member) bool { return !kept(m.Provider, m.Model) })
}

// FallbackGroup is the routing group a provider's fallback entry names
// ("group/<id>", 01huadalang on Discord), as the gateway routes it,
// with its members ready now. ok is false for an entry naming a model,
// and for a group removed or switched off: such an entry is passed over.
func FallbackGroup(id string) (Group, []Member, bool) {
	if _, ok := GroupIDOf(id); !ok {
		return Group{}, nil, false
	}
	g, ms, ok := FindGroup(id)
	return g, ms, ok
}

// Alone is p for a request that stays on its own keys and accounts: a
// token count (another model may count otherwise), a decision, a drawing
// or a check of the models its keys serve.
func (p Provider) Alone() Provider {
	p.Fallback = nil
	return p
}

// FallbackModels are the models p's fallbacks reach, in order: an entry
// naming a model, that model as routing reaches it (ResolveRoute); one
// naming a routing group, the group's members. An entry that reaches
// nothing is left out, as the gateway passes it over, and a model met
// again is listed where it was met first.
func FallbackModels(p Provider) []Member {
	var out []Member
	seen := map[string]bool{}
	for _, id := range p.Fallback {
		_, ms, ok := FallbackGroup(id)
		if !ok {
			out = withRouted(out, seen, id)
			continue
		}
		for i := range ms {
			if firstMet(seen, &ms[i].Provider, ms[i].Model) {
				out = append(out, ms[i:i+1]...)
			}
		}
	}
	return out
}

// firstMet notes model of p in seen, and says it wasn't there.
func firstMet(seen map[string]bool, p *Provider, model string) bool {
	k := p.ID + "/" + model
	if seen[k] {
		return false
	}
	seen[k] = true
	return true
}

// withRouted is out with the model id reaches (ResolveRoute), unless it is
// in seen already. Not inlined: a Member is 2 KB, and FallbackModels asks
// it from the bottom of a request's stack, with fallbacks or none.
//
//go:noinline
func withRouted(out []Member, seen map[string]bool, id string) []Member {
	p, m, ok := ResolveRoute(id)
	if !ok || !firstMet(seen, &p, m) {
		return out
	}
	return append(out, Member{ID: id, Provider: p, Model: m})
}

// GroupsAfter are the routing groups the user built that have id
// ("provider/model") in them as a member and another member to go on to,
// as "group/<id>", in the user's order; one magpie found (Auto), hidden
// or switched off is none. A request for the model that its own accounts
// can't take (every one held at its usage cap, or Codex's own sign-in out
// of its allowance) goes on to these when nothing set as its fallback
// takes it (adorable_piglet on Discord, v0.1.3354): the Codex app asks
// Codex's own model, never the group built around it. A request that
// named the provider itself ("claude/…") is not sent on to these
// (gateway's namedProvider, Anotiaww on X).
func GroupsAfter(id string) []string {
	var out []string
	EachGroupAfter(id, func(gid string, _ []Member) { out = append(out, gid) })
	return out
}

// GroupProviders is a group GroupsAfter has, and the provider of each of
// its members, in the members' order.
type GroupProviders struct {
	ID        string
	Providers []string
}

// EachGroupAfter calls each with every group GroupsAfter has for id, in
// its order, and the members FallbackGroup found it: a caller that wants
// the members too asked FallbackGroup for each group a second time, a
// whole walk of its members on every request.
func EachGroupAfter(id string, each func(gid string, ms []Member)) {
	for _, gid := range MemberGroups()[id] {
		g, ms, ok := FallbackGroup(gid)
		if ok && !g.Auto && slices.ContainsFunc(ms, func(m Member) bool { return m.Provider.ID+"/"+m.Model != id }) {
			each(gid, ms)
		}
	}
}

// GroupFor is the group a model's id without a provider in it names, as
// "group/<id>": the group of that id, else the group of that model however
// a vendor spells it ("grok-4.7" is the group grok-4-7 or auto-grok-4-7).
// A request for the model is the group's then, as it would be for the
// group's own id; failing those, the group whose name it is (groupNamed);
// ok is false when no group has it. An id with a provider
// in it ("a/m") names that provider's model, never a group. A group that is
// off isn't one either: the name is its model's, as with no group.
func GroupFor(id string) (string, bool) {
	id = strings.TrimSuffix(strings.TrimSpace(id), "[1m]")
	if id == "" || strings.Contains(id, "/") {
		return "", false
	}
	return groupForIn(sharedGroups(), id)
}

// groupForIn is GroupFor over the groups all, read once for many ids.
func groupForIn(all []Group, id string) (string, bool) { return groupCalled(all, id, false) }

// groupCalled is the group of all the bare id names: among those that are
// on, or among those that are off (DisabledGroup).
func groupCalled(all []Group, id string, off bool) (string, bool) {
	k := Slug(catalog.RoutingModel(windowless(id)))
	for _, gid := range []string{strings.ToLower(id), k, "auto-" + k} {
		if g, ok := groupOf(all, gid); ok && g.Disabled == off {
			return GroupPrefix + g.ID, true
		}
	}
	// the name the user listed a group as (Group.ListedAs)
	if gid, ok := listedIn(all, id, off); ok {
		return gid, true
	}
	return groupNamed(all, id, off)
}

// groupNamed is the group whose name, not its id, the request gave: a
// client the user typed the group's name into (ZCode's own model field)
// asks for it so, and a group renamed keeps its id (MOMO on Discord: "DS
// Flash" was 404 once group set name= gave it that name). The name is
// matched as the id is, by its slug; one with no slug (a name in Chinese:
// 煮酒 on Discord, whose groups ZCode lists by name) only as it is
// written. Only one group may have it, and a model a provider serves by
// that id is the provider's, not the group's.
func groupNamed(all []Group, id string, off bool) (string, bool) {
	id = strings.TrimSpace(id)
	k := Slug(catalog.RoutingModel(windowless(id)))
	if id == "" {
		return "", false
	}
	var hit *Group
	for i, g := range all {
		if g.Hidden || g.Disabled != off || strings.TrimSpace(g.Name) == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(g.Name), id) || k != "" && Slug(catalog.RoutingModel(windowless(g.Name))) == k {
			if hit != nil {
				return "", false // two groups go by it: neither is meant
			}
			hit = &all[i]
		}
	}
	if hit == nil {
		return "", false
	}
	for _, e := range providerEntries() {
		if e.Model == id || e.ID == id {
			return "", false
		}
	}
	return GroupPrefix + hit.ID, true
}

// GroupFinder is FindGroup for looking up many: every provider's models
// are read once, when the first group is looked up, not again for each.
func GroupFinder() func(id string) (Group, []Member, bool) {
	var (
		entries []Entry
		all     []Group
		find    entryOf
		read    bool
	)
	return func(id string) (Group, []Member, bool) {
		// the mark Claude Code puts on a 1M window rides on the group's
		// id, as it does on a model's: GroupFor takes it off for the
		// gateway, and a ref the gateway routes is a group here too
		gid, ok := GroupIDOf(id)
		if !ok {
			return Group{}, nil, false
		}
		if !read {
			entries, read = providerEntries(), true
			all, find = sharedGroupsIn(entries), indexedModels(entries).last
		}
		if g, ok := routedGroupOf(all, gid); ok && !g.Disabled {
			groupsFound.Add(1)
			g = cloneGroup(g)
			return resolvedGroup(entries, find, g, nil)
		}
		return Group{}, nil, false
	}
}

// KeptGroupFinder is GroupFinder with each group's members kept across
// requests as the groups and the catalog they are found in are
// (heldFrom): while the catalog is the same one, a group's members are
// the same. The Providers page found every agent's group and every
// served group's members again on each poll, a Member over a kilobyte
// each (~160 KB a poll with a few groups). What it gives is shared, so
// read only.
func KeptGroupFinder() func(id string) (Group, []Member, bool) {
	var (
		entries []Entry
		all     []Group
		find    entryOf
		read    bool
	)
	return func(id string) (Group, []Member, bool) {
		gid, ok := GroupIDOf(id)
		if !ok {
			return Group{}, nil, false
		}
		if !read {
			entries, read = providerEntries(), true
			all, find = sharedGroupsIn(entries), indexedModels(entries).last
		}
		f := heldFrom("group found\x00"+gid, entries, func([]Entry) groupFound {
			g, ok := routedGroupOf(all, gid)
			if !ok || g.Disabled {
				return groupFound{}
			}
			groupsFound.Add(1)
			g = cloneGroup(g)
			g, ms, ok := resolvedGroup(entries, find, g, nil)
			return groupFound{g, ms, ok}
		})
		return f.g, f.ms, f.ok
	}
}

// groupFound is what KeptGroupFinder keeps of a group.
type groupFound struct {
	g  Group
	ms []Member
	ok bool
}

// groupsFound counts the groups GroupFinder found members for, for a test
// that counts them.
var groupsFound atomic.Int64

// GroupsFound is how many times a group's members were found, for another
// package's test that counts them.
func GroupsFound() int64 { return groupsFound.Load() }

// FindDrawingGroup is FindGroup for a drawing (the gateway's images API):
// a member that is one of its provider's image models, as draws says, is
// the group's even where the provider's picks leave it out (unpicked).
// Picks are of chat models, and an image model is offered to a group
// beside them (jzw690 on X), so a group of image models draws on its
// members without any of them being a model agents are offered.
func FindDrawingGroup(id string, draws func(p Provider, model string) bool) (Group, []Member, bool) {
	return FindGroupAlso(id, draws)
}

// FindGroupAlso is FindGroup with a member also says is the group's kept
// where its provider's picks leave it out: picks are of chat models, so a
// group of models made for another API (images, embeddings, speech,
// video) keeps those of a provider with picks only so (FindDrawingGroup,
// the gateway's media groups).
func FindGroupAlso(id string, also func(p Provider, model string) bool) (Group, []Member, bool) {
	gid, ok := GroupIDOf(id)
	if !ok {
		return Group{}, nil, false
	}
	entries := providerEntries()
	all := sharedGroupsIn(entries)
	if g, ok := routedGroupOf(all, gid); ok && !g.Disabled {
		g = cloneGroup(g)
		return resolvedGroup(entries, indexedModels(entries).last, g, also)
	}
	return Group{}, nil, false
}

// GroupRoutedAt is when the user last changed group id's routing
// (Group.RoutedAt); the zero time when never, or no such group. It reads
// the groups held for the catalog, no copy made: the gateway asks it once
// a request to a group.
func GroupRoutedAt(id string) time.Time {
	for _, g := range sharedGroups() {
		if g.ID == id && !g.Hidden {
			return g.RoutedAt
		}
	}
	return time.Time{}
}

// groupOf is the group of an id among all, unless it was removed.
func groupOf(all []Group, id string) (Group, bool) {
	for _, g := range all {
		if g.ID == id && !g.Hidden {
			return g, true
		}
	}
	return Group{}, false
}

// routedGroupOf is the group a request for group/<id> goes to: the group
// of that id, or else the one renamed from it (Former), so an agent or a
// script still on the old id keeps working after a rename. A group of
// that id, switched off too, holds the id; one magpie found that is
// removed (Hidden, as a rename leaves a found group's old id) does not.
func routedGroupOf(all []Group, id string) (Group, bool) {
	if g, ok := groupOf(all, id); ok {
		return g, true
	}
	for _, g := range all {
		if !g.Hidden && slices.Contains(g.Former, id) {
			return g, true
		}
	}
	return Group{}, false
}

func membersIn(entries []Entry, all []Group, g Group) []Member {
	return membersFound(entries, entriesBy(entries), all, g, nil)
}

func membersFound(entries []Entry, find entryOf, _ []Group, g Group, also func(p Provider, model string) bool) []Member {
	var out []Member
	for _, id := range g.routes() {
		pid, model, ok := strings.Cut(id, "/")
		if !ok || strings.HasPrefix(id, GroupPrefix) {
			return nil
		}
		var p Provider
		var m string
		if j := find(pid, model); j >= 0 && entries[j].ID == id {
			p, m = *entries[j].Provider, entries[j].Model
		} else {
			p, m, ok = resolveAlso(entries, id, also)
			if !ok {
				continue
			}
		}
		if unpicked(find, p, m) || unlistedInLive(find, p, m) {
			m = listedSpelling(entries, p.ID, m)
			if also == nil || !also(p, m) {
				continue
			}
		}
		if also == nil && noChatIn(entries, find, p, m) != "" {
			continue
		}
		out = append(out, Member{ID: id, Provider: p, Model: m, At: len(out)})
	}
	return out
}

// resolveAlso resolves a group member that a media route says belongs to p
// even though Select none keeps p out of resolveIn: its own id still serves
// the embedding, rerank, speech, transcription, image or video model. also
// is the route's check for that kind, and a chat group passes nil, so Select
// none still stays out of chat groups.
func resolveAlso(entries []Entry, id string, also func(p Provider, model string) bool) (Provider, string, bool) {
	if p, model, ok := resolveIn(entries, id); ok || also == nil {
		return p, model, ok
	}
	pid, model, ok := strings.Cut(id, "/")
	if !ok {
		return Provider{}, "", false
	}
	p := lookIn(sharedAll(), pid)
	if p == nil || !p.On() || !also(*p, model) {
		return Provider{}, "", false
	}
	return p.clone(), model, true
}

// unpicked reports whether p's model m is one the user unchecked in p's
// model list since a group took it (timonwong, #3911): p has picks and
// its served models (entries, as find has them) lack m. resolveIn takes
// any "provider/model" of a provider that is on, so that a request can
// name a model its list lacks; a group's member is the user's pick of a
// model they now said not to serve, and the Routing page strikes it.
// A provider with no picks still routes a model its list lacks (#2642),
// a decision model, never in the catalog, is still a decision group's,
// and a model the vendor serves that no list can name (servesUnlisted:
// Codex's codex-auto-review) had no box to uncheck.
func unpicked(find entryOf, p Provider, m string) bool {
	if !p.picking() || find(p.ID, m) >= 0 || p.DecidesModel(m) || p.servesUnlisted(m) {
		return false
	}
	// an id a plugin's model was listed by before is that model's
	// (plugin_former.go)
	now := p.nowListedAs(m)
	return now == m || find(p.ID, now) < 0
}

// unlistedInLive reports whether p has a live model list fetched from its
// own endpoint (catalog.Live) that does not contain m (#10239). resolveIn
// accepts any "provider/model" of an enabled provider so a direct request
// can still ask for an unlisted model (#2642), but in a routing group or
// fallback a provider whose fetched live list lacks m is already shown as
// "not served now, skipped" and should not receive routed attempts.
// A model the vendor serves but never lists (servesUnlisted) is not gone
// from it: devjia on Discord routed Codex's auto-review through a group
// of codex/codex-auto-review alone, which the ChatGPT backend lists as
// hidden and so the fetched list leaves out, and the review fell back to
// the conversation's model.
func unlistedInLive(find entryOf, p Provider, m string) bool {
	if find(p.ID, m) >= 0 || p.DecidesModel(m) || p.servesUnlisted(m) {
		return false
	}
	if p.Account != nil && p.Account.magpieList {
		return false
	}
	live, _, ok := p.live()
	if !ok || len(live) == 0 {
		return false
	}
	if len(p.liveByID(m)) > 0 {
		return false
	}
	own := p.OwnModelID(m)
	if slices.ContainsFunc(live, func(x catalog.Model) bool { return strings.EqualFold(x.ID, own) }) {
		return false
	}
	if now := p.nowListedAs(m); now != m && (find(p.ID, now) >= 0 || len(p.liveByID(now)) > 0) {
		return false
	}
	return true
}

// listedSpelling is provider pid's model m as its list spells it, where
// the two differ only in case (DeepSeek-V4-Pro for deepseek-v4-pro), else
// m. A member saved in another case than the provider lists its model by
// (a model typed in, a list fetched again in the vendor's own case) was
// taken for one the user unticked, and a group of only such members
// left every agent's picker with no word of why (@CHENGJIAHEGOXIS on X).
// Asked only once the exact one is missing.
func listedSpelling(entries []Entry, pid, m string) string {
	for i := range entries {
		if e := &entries[i]; e.Provider.ID == pid && e.Model != m && strings.EqualFold(e.Model, m) {
			return e.Model
		}
	}
	return m
}

// ResolveRoute is Resolve for a model a route names, a routing group's
// member or a provider's fallback, as routing reaches it: not one the
// user unchecked (unpicked). A request naming the model itself goes by
// Resolve, which still takes it.
func ResolveRoute(id string) (Provider, string, bool) {
	entries := providerEntries()
	p, m, ok := resolveIn(entries, ThroughSelf(strings.TrimSuffix(strings.TrimSpace(id), "[1m]")))
	if !ok {
		return Provider{}, "", false
	}
	find := findListed(entries)
	if unpicked(find, p, m) || unlistedInLive(find, p, m) {
		listed := listedSpelling(entries, p.ID, m)
		if listed == m || unpicked(find, p, listed) || unlistedInLive(find, p, listed) {
			return Provider{}, "", false
		}
		m = listed
	}
	return p, m, true
}

// Unpicked reports whether id, "provider/model", names a model the user
// has since unchecked in that provider's list (unpicked), and which
// provider: Resolve still takes it, so an agent left on it goes on asking
// the vendor for the old model, while the user picked the provider's
// others (JNDliuliuM on X: Codex CLI still on it after a restart).
func Unpicked(id string) (pid string, ok bool) {
	entries := providerEntries()
	p, m, found := resolveIn(entries, ThroughSelf(strings.TrimSuffix(strings.TrimSpace(id), "[1m]")))
	if !found {
		return "", false
	}
	find := findListed(entries)
	if !unpicked(find, p, m) {
		return "", false
	}
	return p.ID, true
}

// Unticked reports whether id, a model as a request names it
// ("provider/model" or a bare id), is one its provider lists and the user
// left unticked in that provider's model list, and which provider and
// model: the provider has picks (Models), its list has the model, and the
// catalog doesn't serve it (unpicked). The gateway refuses such a request
// on every route that holds a conversation, as it leaves the model out of
// groups and fallbacks (ResolveRoute). JackyFill on X: a Claude account
// with four models ticked, a remote magpie shown those four, and a request
// from Claude Code for a fifth was sent to the account all the same.
//
// Not unticked: a routing group; a provider with no picks, whose list is
// the vendor's (Best in family and Free only are filters, not the user's
// boxes, and a request may name a model they leave out); a model the
// provider's list doesn't have, which the user never had a box for
// (#2642); a decision model; and one of another kind than chat (an image,
// video, embedding, speech or transcription model), whose picks are kept
// apart from the chat models'.
//
// The provider is the one every request holds, only for reading: it is
// asked for each request a provider with picks serves, and four copies of it
// were 14 KB of that request's stack.
func Unticked(id string) (*Provider, string, bool) {
	id = ThroughSelf(strings.TrimSuffix(strings.TrimSpace(id), "[1m]"))
	if id == "" || IsGroupRef(id) {
		return nil, "", false
	}
	if _, ok := GroupFor(id); ok {
		return nil, "", false
	}
	entries := providerEntries()
	p, m, _, ok := resolveInRef(entries, id)
	if !ok || !p.picking() {
		return nil, "", false
	}
	find := findListed(entries)
	if unpicked(find, *p, m) {
		// by the id its box has: the vendor's own id of a model listed by
		// one of the user's had no box, so it was served with that unticked
		m = listedSpelling(entries, p.ID, p.spelledFor(p.listedFor(m)))
	}
	if !unpicked(find, *p, m) {
		return nil, "", false
	}
	if !slices.ContainsFunc(p.Available(), func(l catalog.Model) bool { return strings.EqualFold(l.ID, m) }) {
		return nil, "", false // no box for it in the editor
	}
	if p.ModelKind(m) != "" || MakesOnly(*p, m, nil) != "" {
		return nil, "", false // picked apart from the chat models
	}
	return p, m, true
}

// groupEntries are the catalog's groups: each with a member ready, named
// as the user named it, answering for its first member when an agent asks
// what the model can do, and reasoning when any member does — a member
// that doesn't think doesn't take reasoning from the others, as a
// text-only member doesn't take images (#756) — offering the reasoning
// levels the members have in common, as before, but for those fixed at
// an effort of their own, which take whatever the agent asks, and those
// whose levels nothing magpie reads knows (levelsUnknown), which are
// sent it as asked, those that think with no levels to pick from,
// which are sent it as asked up to high (the gateway's fitFor), and those
// known not to think, which are sent no reasoning ask (Quiet). With
// every member fixed, the group offers the levels they are fixed at, so
// that an agent still asks it to reason. A group that names its own
// levels (Group.Levels) offers those, and so does a group in it for its
// models. Held while a request holds the catalog (heldFrom).
func groupEntries(entries []Entry) []Entry {
	return heldFrom("group entries", entries, buildGroupEntries)
}

// groupSharedKimi gives a group what the providers' lists say of a model
// (AlwaysThinks, DynamicTools, DefaultEffort) when every member's entry
// says the same: a group of Kimi Code's models keeps always_thinking and
// dynamically_loaded_tools in Kimi Code (jiabubu on Discord: one Kimi
// model put in a group to list it first lost both). One member without it,
// or one magpie has no entry for, and the group has none: Kimi Code would
// send a member that can't the request shaped for one that can
func groupSharedKimi(e *Entry, ms []Member, entries []Entry, find entryOf) {
	for i, m := range ms {
		j := find(m.Provider.ID, m.Model)
		if j < 0 {
			e.AlwaysThinks, e.DynamicTools, e.DefaultEffort = false, false, ""
			return
		}
		x := &entries[j]
		if i == 0 {
			e.AlwaysThinks, e.DynamicTools, e.DefaultEffort = x.AlwaysThinks, x.DynamicTools, x.DefaultEffort
			continue
		}
		e.AlwaysThinks = e.AlwaysThinks && x.AlwaysThinks
		e.DynamicTools = e.DynamicTools && x.DynamicTools
		if e.DefaultEffort != x.DefaultEffort {
			e.DefaultEffort = ""
		}
	}
}

func buildGroupEntries(entries []Entry) []Entry {
	var out []Entry
	find := indexedModels(entries).last
	for _, g := range groupsIn(entries) {
		if g.Disabled || g.Hidden {
			continue
		}
		ms := membersFound(entries, find, nil, g, nil)
		if e, ok := commonEntry(g, ms, entries, find); ok {
			out = append(out, e)
		}
	}
	return out
}

// smallestWindow is the smallest window a member of ms is known to have
// (0 when none is), and whether the user typed it, on the member's
// provider for its model or all of its models. A group told its
// smallest member's window is then told one the user typed (#2224: a
// group following its smallest member, a 500K the user set on it, was
// handed to Claude Desktop and Codex as magpie's default 272K, which a
// group set to 500K itself wasn't). A tie counts as typed: the window is
// the user's either way.
func smallestWindow(entries []Entry, ms []Member) (n int, typed bool) {
	return smallestWindowBy(entries, entriesBy(entries), ms)
}

// MembersImageInput is whether a group of ms takes images: not when one of
// them is known not to, nil when that isn't known of each.
func MembersImageInput(ms []Member) *bool {
	models := ServedModels()
	all := len(ms) > 0
	for i := range ms {
		e := models.Lookup(ms[i].Provider.ID, ms[i].Model)
		if e != nil && e.ImageInput != nil && !*e.ImageInput {
			return ptrTo(false)
		}
		all = all && e != nil && e.Images
	}
	if !all {
		return nil
	}
	return &all
}

func smallestWindowBy(entries []Entry, find entryOf, ms []Member) (n int, typed bool) {
	for _, m := range ms {
		ctx, set := 0, false
		if j := find(m.Provider.ID, m.Model); j >= 0 {
			ctx, set = entries[j].Context, entries[j].WindowSet
		}
		switch {
		case ctx <= 0:
		case n == 0 || ctx < n:
			n, typed = ctx, set
		case ctx == n:
			typed = typed || set
		}
	}
	return n, typed
}

// levelsUnknown reports whether nothing magpie reads says which reasoning
// levels the model of x takes, or that it takes none: it has none in the
// catalog, no account's list gives it, its vendor and its maker don't list
// it, and models.dev lists no model of its id at all.
func levelsUnknown(x Entry) bool {
	if len(x.Efforts) > 0 || x.Provider.Account != nil && x.Provider.Account.models != nil {
		return false
	}
	if _, ok := catalog.ListedBy(x.Provider.Catalogs(), x.Model); ok {
		return false
	}
	if _, ok := catalog.ListedBy(makerCatalogs(), x.Model); ok {
		return false
	}
	return !catalog.Knows(x.Model)
}

// Quiet reports whether the model is known not to think: magpie has a
// word on it — its vendor's or its maker's list, or its provider's own
// account list — and that word says no reasoning. A model nothing speaks
// for isn't quiet: the gateway sends it the effort the agent asked for,
// as #597 leaves it. Nor is one that takes levels — a model that thinks,
// or one the user gave levels of their own, which the gateway fits an
// effort to. A group's member that is quiet is sent no reasoning ask,
// which some vendors turn away with a 400 on a model that can't think,
// but for one the user fixed at an effort (Group's member syntax, #189):
// the gateway leaves that alone, the user's word over magpie's.
func (e Entry) Quiet() bool {
	return e.Reasonless || !e.Reasoning && len(e.Efforts) == 0 && !levelsUnknown(e)
}

// NoteLongest limits the length of a group's note in characters.
const NoteLongest = 300

// SaveGroup adds or replaces a group of the user's. Changing one magpie
// found makes it the user's.
func SaveGroup(g Group) error { return saveGroup(g, false, false) }

func saveGroup(g Group, whole, pinned bool) error {
	return ConfigureGroup(g.ID, g.routes(), &g.Routing, nil)
}

// MemberGroups are the routing groups each model is in, as "group/<id>",
// by the model's "provider/model" id; a member fixed at an effort counts as
// its model, and a group removed is none. A provider kept for routing
// groups (Provider.Unlisted) reaches agents through these alone: a model
// of it in none of them is used by nothing. Held while a request holds the
// catalog, so it is shared, only for reading: the providers' page asked
// for it once for each provider, 11.6 MB of what twenty polls allocated.
func MemberGroups() map[string][]string {
	return heldFrom("member-groups", providerEntries(), memberGroupsIn)
}

// memberGroupsBuilt counts MemberGroups built, for a test.
var memberGroupsBuilt atomic.Int64

func memberGroupsIn(entries []Entry) map[string][]string {
	memberGroupsBuilt.Add(1)
	out := map[string][]string{}
	for _, g := range groupsIn(entries) {
		if g.Hidden {
			continue
		}
		for _, id := range g.Members {
			if strings.HasPrefix(id, GroupPrefix) {
				continue
			}
			m, _ := memberEffortIn(entries, id)
			if !slices.Contains(out[m], GroupPrefix+g.ID) {
				out[m] = append(out[m], GroupPrefix+g.ID)
			}
		}
	}
	return out
}

func SwitchGroup(id string, on bool) error {
	return ConfigureGroup(id, nil, nil, &on)
}

// DisabledGroup is the group that is switched off a model id names:
// "group/<id>", or a name GroupFor would take were it on.
func DisabledGroup(id string) (Group, bool) {
	all := sharedGroups()
	gid, ok := GroupIDOf(id)
	if !ok {
		name, bare := bareModelID(id)
		if !bare {
			return Group{}, false
		}
		ref, found := groupCalled(all, name, true)
		if !found {
			return Group{}, false
		}
		gid = strings.TrimPrefix(ref, GroupPrefix)
	}
	if g, ok := groupOf(all, gid); ok && g.Disabled {
		return cloneGroup(g), true
	}
	return Group{}, false
}
