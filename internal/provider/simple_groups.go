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

// storedGroups are the groups as providers.json has them. One saved with
// rules, which magpie no longer runs, is dropped as it is read: without
// them it would send turns where the user said not to.
// One saved with patterns or a template, which magpie no longer follows
// either, has no members of its own to go by, so it is kept but not routed.
type storedGroups []Group

func (gs *storedGroups) UnmarshalJSON(b []byte) error {
	var saved []struct {
		Group
		Rules    []json.RawMessage `json:"rules"`
		RuleOnly []string          `json:"ruleOnly"`
		Match    []string          `json:"match"`
		Template string            `json:"template"`
	}
	if err := json.Unmarshal(b, &saved); err != nil {
		return err
	}
	*gs = nil
	for _, g := range saved {
		if len(g.Rules) == 0 && len(g.RuleOnly) == 0 {
			g.Incompatible = g.Incompatible || len(g.Match) != 0 || g.Template != ""
			*gs = append(*gs, g.Group)
		}
	}
	return nil
}

// Saved membership is an allowlist. Discovery can suggest another provider
// but cannot send an existing conversation to it.
func sameModelGroups(entries []Entry, saved []Group) []Group {
	entries, hidden := groupCatalog(entries)
	found := autoGroupsOf(entries, nil, 2)
	byID := make(map[string]Entry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}
	seen := make(map[string]bool, len(saved))
	out := make([]Group, 0, len(found)+len(saved))
	if !served(saved) {
		return nil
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
			e, ok := byID[id]
			if !ok {
				e, ok = hidden[id]
			}
			if !ok || strings.HasPrefix(id, GroupPrefix) || providers[e.Provider.ID] {
				g.Incompatible = true
				break
			}
			providers[e.Provider.ID] = true
			k := entryKey(e, nil)
			if k == "" || (key != "" && k != key) {
				g.Incompatible = true
				break
			}
			key = k
			if g.Name == "" {
				g.Name = cmp.Or(e.Default, e.Name, e.Model)
			}
		}
		if len(providers) < 2 || old.Routing == "manual" {
			g.Incompatible = true
		}
		if g.Incompatible {
			g.Disabled = true
			g.Name = cmp.Or(old.Name, old.ID)
		} else {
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
		}
		if len(hidden) > 0 && slices.ContainsFunc(g.Members, unticked) {
			g.Members = slices.DeleteFunc(g.Members, unticked)
			g.Off = slices.DeleteFunc(g.Off, unticked)
			if len(g.Members) < 2 {
				continue
			}
			if len(g.routes()) == 0 {
				g.Disabled = true
			}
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
		g.savedOver(entries, f.Groups[i])
		f.Groups[i] = g
	} else {
		f.Groups = append(f.Groups, g)
	}
	return store(f)
}

func intersect(a, b []string) []string {
	return slices.DeleteFunc(slices.Clone(a), func(k string) bool { return !slices.Contains(b, k) })
}

func commonEntry(g Group, ms []Member, entries []Entry, find entryOf) (Entry, bool) {
	if len(ms) == 0 || DecisionGroup(ms) {
		return Entry{}, false
	}
	e := Entry{ID: g.Ref(), Model: ms[0].Model, Name: g.Name, Provider: &ms[0].Provider, Group: g.ID, Named: !g.Auto}
	for i, m := range ms {
		j := find(m.Provider.ID, m.Model)
		if j < 0 {
			return Entry{}, false
		}
		x := entries[j]
		e.Icons = append(e.Icons, m.Provider.Icon)
		in, out := x.Modalities()
		if len(in) == 0 {
			in = []string{"text"}
		}
		if len(out) == 0 {
			out = []string{"text"}
		}
		if i == 0 {
			e.Context, e.Output = x.Context, x.Output
			e.Efforts = slices.Clone(x.Efforts)
			e.Images, e.Reasoning = x.Images, x.Reasoning || len(x.Efforts) > 0
			e.Inputs, e.Outputs = in, out
		} else {
			e.Context = min(e.Context, x.Context)
			e.Output = min(e.Output, x.Output)
			e.Images = e.Images && x.Images
			e.Reasoning = e.Reasoning && (x.Reasoning || len(x.Efforts) > 0)
			e.Efforts = intersect(e.Efforts, x.Efforts)
			e.Inputs, e.Outputs = intersect(e.Inputs, in), intersect(e.Outputs, out)
		}
	}
	e.ImageInput = ptrTo(e.Images)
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
