package cli

import (
	"slices"
	"strings"
	"unicode"

	"github.com/yetone/magpie/internal/ident"
	"github.com/yetone/magpie/internal/provider"
	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
)

const groupUsage = "megapie groups | group <id> | group on|off <id> | group set <id> [routing=smart|order|rotate] [members=provider/model,...]"

var routingNames = []struct {
	value, name string
	also        []string
}{
	{"", "smart", []string{"default", "auto"}},
	{provider.Ordered, "order", []string{"ordered", "in-order"}},
	{provider.Rotate, "rotate", []string{"in-turn", "round-robin"}},
}

func parseRouting(v string) (string, error) {
	v = strings.TrimSpace(v)
	v = strings.ToLower(v)
	var names []string
	for _, r := range routingNames {
		if v == r.value || v == r.name || slices.Contains(r.also, v) {
			return r.value, nil
		}
		names = append(names, r.name)
	}
	return "", fmt.Errorf("routing %q is not one MegaPie has: %s", v, strings.Join(names, ", "))
}
func routingName(v string) string {
	for _, r := range routingNames {
		if r.value == v {
			return r.name
		}
	}
	return v
}
func splitList(v string) []string {
	return strings.FieldsFunc(v, func(r rune) bool { return r == ',' || r == ' ' })
}

// splitIDs splits a list of model ids at commas, each trimmed: an id can
// hold a space ("Opus 5.5" on a relay, #1976), which splitList would cut in
// two. An item with a space in it that whole doesn't take (no model the
// group can have) is split at its spaces, as such a list was before; with
// whole nil, never.
func splitIDs(v string, whole func(string) bool) []string {
	var out []string
	for _, id := range strings.Split(v, ",") {
		if id = strings.TrimSpace(id); id == "" {
			continue
		}
		if whole != nil && strings.ContainsFunc(id, unicode.IsSpace) && !whole(id) {
			out = append(out, strings.Fields(id)...)
			continue
		}
		out = append(out, id)
	}
	return out
}

func findGroup(ref string) (provider.Group, error) {
	all := provider.Groups()
	ref = strings.TrimPrefix(provider.CanonicalRef(ident.Trim(strings.TrimSpace(ref))), provider.GroupPrefix)
	for _, match := range []func(provider.Group) bool{
		func(g provider.Group) bool { return g.ID == ref },
		func(g provider.Group) bool { return strings.EqualFold(g.ID, ref) },
		func(g provider.Group) bool { return strings.EqualFold(g.Name, ref) && !g.Hidden },
	} {
		if i := slices.IndexFunc(all, match); i >= 0 {
			return all[i], nil
		}
	}
	var ids []string
	for _, g := range all {
		if !g.Hidden {
			ids = append(ids, g.ID)
		}
	}
	if len(ids) == 0 {
		return provider.Group{}, fmt.Errorf("no group %q; there are none yet", ref)
	}
	return provider.Group{}, fmt.Errorf("no group %q (groups: %s)", ref, strings.Join(ids, ", "))
}

func parseTokens(v string) (int, error) { return provider.ParseTokens(v) }

func showGroup(g provider.Group) error {
	state := "on"
	if g.Disabled {
		state = "off"
	}
	if g.Incompatible {
		state = "unavailable (choose a same-model group)"
	}
	var members []string
	for _, m := range g.Members {
		if !g.IsOff(m) {
			members = append(members, m)
		}
	}
	fmt.Printf("%s  %s  %s  %s  %s\n", g.Ref(), g.Name, state, routingName(g.Routing), strings.Join(members, ", "))
	return nil
}

func groups() error {
	for _, g := range provider.Groups() {
		if err := showGroup(g); err != nil {
			return err
		}
	}
	return nil
}

func groupCmd(args []string) error {
	if len(args) == 2 {
		switch args[1] {
		case "help", "-h", "--help":
			fmt.Println(groupUsage)
			return nil
		case "list":
			return groups()
		}
		g, err := findGroup(args[1])
		if err != nil {
			return err
		}
		return showGroup(g)
	}
	if len(args) < 3 {
		return fmt.Errorf("%s", groupUsage)
	}
	g, err := findGroup(args[2])
	if err != nil {
		return err
	}
	switch args[1] {
	case "on", "off":
		if len(args) != 3 {
			return fmt.Errorf("%s", groupUsage)
		}
		return provider.SwitchGroup(g.ID, args[1] == "on")
	case "set":
		if len(args) < 4 {
			return fmt.Errorf("%s", groupUsage)
		}
		var routing *string
		var members []string
		for _, arg := range args[3:] {
			k, v, ok := strings.Cut(arg, "=")
			if !ok {
				return fmt.Errorf("%s", groupUsage)
			}
			switch k {
			case "routing":
				r, err := parseRouting(v)
				if err != nil {
					return err
				}
				routing = &r
			case "members", "models":
				members = splitIDs(v, nil)
				if len(members) == 0 {
					return fmt.Errorf("select a provider first")
				}
			default:
				return fmt.Errorf("unknown group setting %q", k)
			}
		}
		return provider.ConfigureGroup(g.ID, members, routing, nil)
	default:
		return fmt.Errorf("%s", groupUsage)
	}
}
