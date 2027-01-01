package provider

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/catalog"
)

func groupCatalog(entries []Entry) ([]Entry, map[string]Entry) {
	hidden := make(map[string]Entry)
	available := foundFrom(entries, heldOffEntries())
	seen := make(map[string]bool, len(available))
	for _, e := range available {
		seen[e.ID] = true
	}
	available = slices.Clip(available)
	var decisions []Entry
	ps := sharedAll()
	for i := range ps {
		p := &ps[i]
		if !p.Ready() || p.KeptToAgent() {
			continue
		}
		p.eachDecider(func(string) bool { return false }, func(m catalog.Model) {
			id := p.ID + "/" + m.ID
			if !seen[id] {
				decisions = append(decisions, Entry{Provider: p, ID: id, Model: m.ID, Name: m.Name})
			}
		})
		models, _ := p.liveAll()
		for _, m := range models {
			if m.ID == "" || (!m.Draws && !m.Films && m.Serves == "") {
				continue
			}
			id := p.ID + "/" + m.ID
			if m.Draws && p.DrawerHidden(m.ID) || m.Films && p.VideomakerHidden(m.ID) || m.Serves != "" && p.APIModelHidden(m.ID) {
				hidden[id] = Entry{Provider: p, ID: id, Model: m.ID}
				continue
			}
			if !seen[id] {
				seen[id] = true
				available = append(available, Entry{Provider: p, ID: id, Model: m.ID, Name: m.ID})
			}
		}
	}
	omit := func(e Entry) bool { _, ok := hidden[e.ID]; return ok }
	if len(hidden) != 0 && slices.ContainsFunc(available, omit) {
		available = slices.DeleteFunc(slices.Clone(available), omit)
	}
	// A group has one public model ID. A decision-only API cannot
	// join a chat or media group of the same name.
	if len(decisions) != 0 {
		used := make(map[string]bool, len(available))
		for i := range available {
			used[entryKey(available[i], nil)] = true
		}
		for _, e := range decisions {
			if !used[entryKey(e, nil)] {
				available = append(available, e)
			}
		}
	}
	return available, hidden
}

// storedGroups are the groups as providers.json has them.
type storedGroups []Group

func (gs *storedGroups) UnmarshalJSON(b []byte) (err error) {
	*gs, _, err = DecodeGroups(b)
	return err
}

// DecodeGroups are the groups providers.json or a backup has, b as saved.
// One saved with rules, which magpie no longer runs, is dropped as it is
// read, and named in ruled: without them it would send turns where the user
// said not to.
// One saved with patterns or a template, which magpie no longer follows
// either, has no members of its own to go by, so it is kept but not routed.
func DecodeGroups(b []byte) (gs []Group, ruled []string, err error) {
	var saved []struct {
		Group
		Rules    []json.RawMessage `json:"rules"`
		RuleOnly []string          `json:"ruleOnly"`
		Match    []string          `json:"match"`
		Template string            `json:"template"`
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		return nil, nil, err
	}
	for _, g := range saved {
		if len(g.Rules) != 0 || len(g.RuleOnly) != 0 {
			ruled = append(ruled, cmp.Or(g.Name, g.ID))
			continue
		}
		g.Incompatible = g.Incompatible || len(g.Match) != 0 || g.Template != ""
		gs = append(gs, g.Group)
	}
	return gs, ruled, nil
}

// memberModel is the provider a saved member names and the model, as the
// groups merge models. ok is false for one that is more than a model of a
// provider: a group, a pattern, or a model at an effort or an account.
func memberModel(entries []Entry, id string) (pid, key string, ok bool) {
	pid, model, ok := strings.Cut(id, "/")
	if m, _ := memberEffortIn(entries, id); !ok || m != id || IsPattern(id) || strings.HasPrefix(id, GroupPrefix) {
		return "", "", false
	}
	key = catalog.RoutingModel(windowless(model))
	return pid, key, key != ""
}

// Saved membership is an allowlist. Discovery can suggest another provider
// but cannot send an existing conversation to it. Whether the members are one
// model is read off their ids, never off who serves now: a member that can't
// be asked is passed over (membersFound), and the group goes on with the rest.
func sameModelGroups(entries []Entry, saved []Group) []Group {
	entries, hidden := groupCatalog(entries)
	found := autoGroups(entries, nil)
	byID := make(map[string]Entry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	seen := make(map[string]bool, len(saved))
	out := make([]Group, 0, len(found)+len(saved))
	if !served(saved) {
		return nil
	}
	here := map[string]bool{}
	for i, ps := 0, sharedAll(); i < len(ps); i++ {
		here[ps[i].ID] = true
	}
	removed := func(id string) bool {
		pid, _, _ := strings.Cut(id, "/")
		_, ok := byID[id]
		return !ok && !here[pid]
	}
	unticked := func(id string) bool { _, ok := hidden[id]; return ok }
	for _, old := range saved {
		if old.Hidden {
			continue
		}
		seen[old.ID] = true
		g := groupSettings(old)
		key := ""
		providers := map[string]bool{}
		for _, id := range g.Members {
			pid, k, ok := memberModel(entries, id)
			if !ok || providers[pid] || key != "" && k != key {
				g.Incompatible = true
				break
			}
			key, providers[pid] = k, true
		}
		if len(g.Members) == 0 || old.Routing == "manual" {
			g.Incompatible = true
		}
		if g.Incompatible {
			g.Disabled = true
			g.Name = cmp.Or(old.Name, old.ID)
		} else {
			// left out as the group is read, not in the file: a provider
			// added again under its id is a member again
			g.Members, g.Off = slices.DeleteFunc(g.Members, removed), slices.DeleteFunc(g.Off, removed)
			for _, id := range g.Members {
				if e, ok := byID[id]; ok {
					g.Name = cmp.Or(e.Default, e.Name, e.Model)
					break
				}
			}
			for _, candidate := range found {
				if key != entryKey(byID[candidate.Members[0]], nil) {
					continue
				}
				g.Name = candidate.Name
				if g.ID == candidate.ID {
					g.Spelled = candidate.Spelled
				}
				for _, id := range candidate.Members {
					if !providers[byID[id].Provider.ID] {
						g.Members = append(g.Members, id)
						g.Off = append(g.Off, id)
					}
				}
				break
			}
			if len(g.Members) == 0 {
				continue
			}
			g.Name = cmp.Or(g.Name, old.Name, old.ID)
		}
		if len(hidden) > 0 && slices.ContainsFunc(g.Members, unticked) {
			g.Members = slices.DeleteFunc(g.Members, unticked)
			g.Off = slices.DeleteFunc(g.Off, unticked)
			if len(g.Members) == 0 || len(g.Members) == 1 && !accountGroup(byID[g.Members[0]]) {
				continue
			}
		}
		if len(g.routes()) == 0 {
			g.Disabled = true
		}
		if g.Spelled == "" {
			g.Spelled = spelledIn(g, nil)
		}
		out = append(out, g)
	}
	for _, g := range found {
		if !seen[g.ID] {
			out = append(out, g)
		}
	}
	return out
}

func groupSettings(old Group) Group {
	routing := old.Routing
	if routing != "" && !GroupRouting(routing) {
		routing = Ordered
	}
	return Group{ID: old.ID, Members: slices.Clone(old.Members), Off: slices.Clone(old.Off), Routing: routing,
		RoutedAt: old.RoutedAt, BehindAt: old.BehindAt, Former: old.Former, ListedAs: old.ListedAs, Keys: old.Keys, Accounts: old.Accounts, Caps: old.Caps,
		Disabled: old.Disabled, Incompatible: old.Incompatible}
}

func checkedSelection(id string, members []string, routing *string, on *bool, groups []Group) (Group, error) {
	i := slices.IndexFunc(groups, func(g Group) bool { return g.ID == id })
	if i < 0 {
		return Group{}, fmt.Errorf("unknown routing group %q", id)
	}
	g := groups[i]
	if g.Incompatible {
		return Group{}, errors.New("this group cannot route safely, choose a same-model group")
	}
	if routing != nil {
		if *routing != "" && !GroupRouting(*routing) {
			return Group{}, errors.New("unsupported routing strategy")
		}
		g.Routing = *routing
	}
	if on != nil {
		g.Disabled = !*on
	}
	if members != nil {
		for i, m := range members {
			if !slices.Contains(g.Members, m) || slices.Contains(members[:i], m) {
				return Group{}, fmt.Errorf("invalid group member %q", m)
			}
		}
		g.Off = slices.DeleteFunc(slices.Clone(g.Members), func(m string) bool { return slices.Contains(members, m) })
		g.Members = append(slices.Clone(members), g.Off...)
	}
	if len(g.routes()) == 0 && !g.Disabled {
		return Group{}, errors.New("select a provider first")
	}
	return g, nil
}

func ConfigureGroup(id string, members []string, routing *string, on *bool) error {
	defer Hold()()
	f, err := read()
	if err != nil {
		return err
	}
	entries := providerEntries()
	g, err := checkedSelection(id, members, routing, on, sameModelGroups(entries, f.Groups))
	if err != nil {
		return err
	}
	name := g.Name
	g = groupSettings(g)
	g.Name = name
	if i := slices.IndexFunc(f.Groups, func(old Group) bool { return old.ID == id }); i >= 0 {
		if members == nil { // those the group was read without stay in the file
			g.Members, g.Off = f.Groups[i].Members, f.Groups[i].Off
		}
		g.savedOver(entries, f.Groups[i])
		f.Groups[i] = g
	} else {
		f.Groups = append(f.Groups, g)
	}
	return store(f)
}

// common is what a and b both have; nil is one nothing is known of.
func common(a, b []string) []string {
	if a == nil || b == nil {
		return slices.Concat(a, b)
	}
	return slices.DeleteFunc(slices.Clone(a), func(k string) bool { return !slices.Contains(b, k) })
}

// lesser is the smaller of two limits, 0 being one that isn't known.
func lesser(a, b int) int {
	if a == 0 || b != 0 && b < a {
		return b
	}
	return a
}

// commonEntry is a group as agents are told of it: the least its members
// take and what they all do. What isn't known of a member takes nothing from
// what the others are known to do, and isn't said of the group.
func commonEntry(g Group, ms []Member, entries []Entry, find entryOf) (Entry, bool) {
	if len(ms) == 0 || DecisionGroup(ms) {
		return Entry{}, false
	}
	e := Entry{ID: g.Ref(), Model: ms[0].Model, Name: g.Name, Provider: &ms[0].Provider, Group: g.ID, Named: !g.Auto, Images: true}
	var unsaid, blind, quiet bool // its kinds of input aren't known, takes no images, doesn't think
	for _, m := range ms {
		e.Icons = append(e.Icons, m.Provider.Icon)
		j := find(m.Provider.ID, m.Model)
		if j < 0 { // its provider doesn't list it
			unsaid, e.Images = true, false
			continue
		}
		x := &entries[j]
		e.Context, e.Output = lesser(e.Context, x.Context), lesser(e.Output, x.Output)
		in, out := x.Modalities()
		if len(out) == 0 {
			out = []string{"text"}
		}
		e.Inputs, e.Outputs = common(e.Inputs, in), common(e.Outputs, out)
		unsaid = unsaid || in == nil
		e.Images = e.Images && x.Images
		blind = blind || x.ImageInput != nil && !*x.ImageInput
		if len(x.Efforts) > 0 {
			e.Efforts = common(e.Efforts, x.Efforts)
		}
		e.Reasoning = e.Reasoning || x.Reasoning || len(x.Efforts) > 0
		quiet = quiet || x.Quiet()
	}
	if unsaid {
		e.Inputs = nil
	}
	if e.Images || blind {
		e.ImageInput = ptrTo(e.Images)
	}
	if quiet {
		e.Reasoning, e.Efforts = false, nil
	}
	e.Shared = slices.Clone(e.Efforts)
	e.WindowSet = e.Context > 0
	e.OutputSet = e.Output > 0
	groupSharedKimi(&e, ms, entries, find)
	return e, true
}

func GroupSummaries(groups []Group) map[string]Entry {
	entries := providerEntries()
	find := indexedModels(entries).last
	out := make(map[string]Entry, len(groups))
	for _, g := range groups {
		if g.Incompatible {
			continue
		}
		if e, ok := commonEntry(g, membersFound(entries, find, nil, g, nil), entries, find); ok {
			out[g.ID] = e
		}
	}
	return out
}

func resolvedGroup(entries []Entry, find entryOf, g Group, also func(Provider, string) bool) (Group, []Member, bool) {
	ms := membersFound(entries, find, nil, g, also)
	if e, ok := commonEntry(g, ms, entries, find); ok {
		g.Context, g.Output, g.Levels = e.Context, e.PublishedOutput(), e.Efforts
	}
	return g, ms, true
}
