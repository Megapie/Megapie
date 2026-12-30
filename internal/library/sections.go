package library

import (
	"context"
	"errors"
	"fmt"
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

// While the agents see only the enabled assignments, the Library retains
// the others for re-enabling. Applied records always reflect actual writes.
type withheld struct {
	swap         []func()
	servers      map[string]*Server
	instructions bool
}

func omit[T any](w *withheld, field *T) {
	var saved T
	exchange := func() { *field, saved = saved, *field }
	exchange()
	w.swap = append(w.swap, exchange)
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

func (l *Library) restrict(s sections.State) {
	if s.Enabled && s.Disabled == "" {
		return
	}
	w := &l.withheld
	if !s.Allows("instructions") {
		w.instructions = true
		omit(w, &l.Instructions)
	}
	if !s.Allows("mcp") {
		w.servers = map[string]*Server{}
		for _, v := range l.MCP {
			w.servers[v.Name] = v
		}
		omit(w, &l.MCP)
		omit(w, &l.MCPHub)
	}
	if !s.Allows("skills") {
		omit(w, &l.Skills)
		omit(w, &l.SkillRouter)
		omit(w, &l.SharedSkills)
		omit(w, &l.AutoUpdateSkills)
		omit(w, &l.SkillGroups)
	}
	if !s.Allows("plugins") {
		omit(w, &l.Plugins)
		omitParts(w, &l.MCP, func(x *Server) bool { return x.Bundle != "" })
		omitParts(w, &l.Skills, func(x *Skill) bool { return x.Bundle != "" })
	}
	for _, p := range l.Projects {
		if !s.Allows("instructions") {
			omit(w, &p.InstrAgents)
		}
		if !s.Allows("skills") {
			omit(w, &p.Skills)
			omit(w, &p.SkillsOff)
		}
		if !s.Allows("plugins") {
			omit(w, &p.Plugins)
			omit(w, &p.ClaudePlugins)
		}
	}
}

func (l *Library) managedMCP(f *mcpFile, name string, entry map[string]any, base string) bool {
	base = strings.TrimRight(base, "/")
	if name == HubEntry && hubShaped(entry) {
		if raw, _ := entry["url"].(string); raw != "" {
			return strings.HasPrefix(raw, base+gateway.HubMCPPath)
		}
		return true
	}
	want := l.withheld.servers[name]
	had, ok := f.decode(name, entry)
	if want == nil || !ok {
		return false
	}
	if had.URL != "" {
		return had.URL == want.URL || had.URL == base+RunPath+url.PathEscape(name) || had.URL == base+"/mcp/"+url.PathEscape(name)
	}
	want = f.withCmdVars(want)
	if had.Command == want.Command && slices.Equal(had.Args, want.Args) {
		return true
	}
	direct := npxDirect(want)
	return had.Command == direct.Command && slices.Equal(had.Args, direct.Args)
}

// ApplySections runs only on an explicit switch. Starting or closing a
// window must never be interpreted as a request to withdraw client files.
func ApplySections(next sections.State) error {
	if !next.Allows("mcp") {
		(Hub{}).Stop()
	}
	mu.Lock()
	defer mu.Unlock()
	l, err := readSaved()
	if err != nil || len(l.raw) == 0 {
		return err
	}
	if l.Applied == nil {
		l.Applied = map[string]*Applied{}
	}
	l.restrict(next)
	res := l.sync()
	if err := l.save(); err != nil {
		return err
	}
	var problems []error
	for _, p := range Failed(res.Problems) {
		problems = append(problems, fmt.Errorf("%s %s: %s", p.Agent, p.What, p.Error))
	}
	return errors.Join(problems...)
}
