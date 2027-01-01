package library

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/pluginrt"
)

var ErrDisabled = errors.New("Library is disabled")

// Unrelated configuration refreshes must not postpone the next check.
func sectionTimer(ctx context.Context, part string, first, period time.Duration, tick func(time.Time), disable func()) {
	var timer *time.Timer
	var due <-chan time.Time
	var changed <-chan struct{}
	refresh := func() {
		changed = pluginrt.Changes()
		on := sections.On(part)
		switch {
		case on && timer == nil:
			timer = time.NewTimer(first)
			due = timer.C
		case !on && timer != nil:
			timer.Stop()
			timer, due = nil, nil
			if disable != nil {
				disable()
			}
		}
	}
	refresh()
	for {
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-changed:
			refresh()
		case now := <-due:
			tick(now)
			timer.Reset(period)
		}
	}
}

// A closed section shows nothing, runs nothing and has nothing in the agents,
// while the Library keeps what it holds and who that is for, for when it is
// opened again (docs/subsystems/library.md). So its things never leave the
// Library itself: a name of theirs is taken, a plugin's parts are the
// plugin's, a group has its skills. Only two looks at it leave them out:
// restrict for what shows, runs or serves the Library, and withhold for what
// writes the agents.
type withheld struct {
	swap              []func()
	mcp, instructions bool
}

func replace[T any](w *withheld, field *T, with T) {
	exchange := func() { *field, with = with, *field }
	exchange()
	w.swap = append(w.swap, exchange)
}
func omit[T any](w *withheld, field *T) {
	var none T
	replace(w, field, none)
}
func (w *withheld) exchange() {
	for _, f := range w.swap {
		f()
	}
}

func omitParts[T any](w *withheld, list *[]T, skip func(T) bool) {
	var inactive []T
	for _, x := range *list {
		if skip(x) {
			inactive = append(inactive, x)
		}
	}
	if len(inactive) == 0 {
		return
	}
	*list = slices.DeleteFunc(*list, skip)
	restoring := true
	w.swap = append(w.swap, func() {
		if restoring {
			*list = append(*list, inactive...)
		} else {
			*list = slices.DeleteFunc(*list, skip)
		}
		restoring = !restoring
	})
}

// restrict leaves l with what the open sections hold.
func (l *Library) restrict(s sections.State) {
	w := &l.withheld
	l.closeSections(w, s)
	if !s.Allows("mcp") {
		omit(w, &l.MCP)
	}
	if !s.Allows("skills") {
		omit(w, &l.Skills)
		omit(w, &l.SkillGroups)
	}
	if !s.Allows("plugins") {
		omit(w, &l.Plugins)
		omitParts(w, &l.MCP, func(x *Server) bool { return x.Bundle != "" })
		omitParts(w, &l.Skills, func(x *Skill) bool { return x.Bundle != "" })
	}
}

// whole has a restricted l hold everything again, until the func it returns
// is called: whether the Library has a thing is asked of all of it.
func (l *Library) whole() func() {
	l.withheld.exchange()
	return l.withheld.exchange
}

// withhold turns off what the closed sections hold, each thing as its own
// switch does, until the func it returns is called: the agents are written
// between the two.
func (l *Library) withhold(s sections.State) func() {
	w := &l.withheld
	l.closeSections(w, s)
	mcp, skills, plugins := s.Allows("mcp"), s.Allows("skills"), s.Allows("plugins")
	w.mcp, w.instructions = !mcp, !s.Allows("instructions")
	for _, x := range l.MCP {
		if !mcp || !plugins && x.Bundle != "" {
			omit(w, &x.Agents)
		}
	}
	for _, x := range l.Skills {
		if !skills || !plugins && x.Bundle != "" {
			replace(w, &x.OffHere, true)
		}
	}
	for _, b := range l.Plugins {
		if !skills {
			omit(w, &b.Skills)
		}
		if !plugins {
			replace(w, &b.Off, true)
		}
	}
	return func() {
		w.exchange()
		*w = withheld{}
	}
}

// closeSections leaves out of l what the closed sections hold beside their
// servers, skills and plugins.
func (l *Library) closeSections(w *withheld, s sections.State) {
	instructions, skills, plugins := s.Allows("instructions"), s.Allows("skills"), s.Allows("plugins")
	if !instructions {
		omit(w, &l.Instructions)
	}
	if !s.Allows("mcp") {
		omit(w, &l.MCPHub)
	}
	if !skills {
		omit(w, &l.SkillRouter)
		omit(w, &l.SharedSkills)
		omit(w, &l.AutoUpdateSkills)
	}
	// a project's skills without the plugins' among them
	own := func(m map[string][]string) map[string][]string {
		m = maps.Clone(m)
		maps.DeleteFunc(m, func(name string, _ []string) bool {
			x := l.skill(name)
			return x != nil && x.Bundle != ""
		})
		return m
	}
	for _, p := range l.Projects {
		if !instructions {
			omit(w, &p.InstrAgents)
		}
		switch {
		case !skills:
			omit(w, &p.Skills)
			omit(w, &p.SkillsOff)
		case !plugins:
			replace(w, &p.Skills, own(p.Skills))
			replace(w, &p.SkillsOff, own(p.SkillsOff))
		}
		if !plugins {
			omit(w, &p.Plugins)
			omit(w, &p.ClaudePlugins)
		}
	}
}

// servedAt is whether the gateway at base serves the Library's server called
// name at u.
func servedAt(u, base, name string) bool {
	base, name = strings.TrimRight(base, "/"), url.PathEscape(name)
	return u == base+RunPath+name || u == base+"/mcp/"+name
}

// managedMCP says whether entry, what t's agent has under name, is still the
// server MegaPie wrote there: at an address, or by a command line, that it
// gives t the server by. Another one is the user's.
func (l *Library) managedMCP(t *Target, name string, entry map[string]any, base string) bool {
	had, ok := t.MCP.decode(name, entry)
	if !ok {
		return false
	}
	base = strings.TrimRight(base, "/")
	if name == HubEntry && (strings.HasPrefix(had.URL, base+gateway.HubMCPPath) || had.URL == "" && hubShaped(entry)) {
		return true
	}
	s := l.server(name)
	if s == nil {
		return false
	}
	if had.URL != "" {
		return had.URL == s.URL || servedAt(had.URL, base, name)
	}
	is := func(s *Server) bool {
		s = t.MCP.withCmdVars(s)
		return had.Command == s.Command && slices.Equal(had.Args, s.Args)
	}
	return is(s) || is(t.asRun(s))
}

// ApplySections runs only on an explicit switch. Starting or closing a
// window must never be interpreted as a request to withdraw client files.
func ApplySections(next sections.State) error {
	if !next.Allows("mcp") {
		(Hub{}).Stop()
	}
	mu.Lock()
	defer mu.Unlock()
	l, err := loadWhole()
	if err != nil || len(l.raw) == 0 {
		return err
	}
	res := l.sync(next)
	l.restrict(next)
	l.kickNative()
	if err := l.save(); err != nil {
		return err
	}
	var problems []error
	for _, p := range Failed(res.Problems) {
		problems = append(problems, fmt.Errorf("%s %s: %s", p.Agent, p.What, p.Error))
	}
	return errors.Join(problems...)
}
