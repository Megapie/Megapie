package library

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/proc"
)

// A server taken out of an agent's config keeps running in an agent that
// doesn't read its config again until it restarts: Codex, the Codex app
// and Claude Code. With every server turned off in the Library, one user's
// agents went on holding 17.75 GB of node processes for them, one set more
// for each Codex session (#3885). So once no agent has a stdio server any
// more, the processes of it those agents started are ended, and no others:
// the router ends its own, and the user may run the same command themselves.

// ending ends the processes of the servers a change took out, before the
// change returns, as magpie library mcp exits after it; tests keep it from
// ending anything on the machine running them.
var ending = endDropped

func endDropped(dropped []*Server) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, s := range toEnd(dropped) {
		n, err := proc.EndTrees(ctx, launchedBy(s), readsOnce)
		if err != nil {
			log.Printf("library: ending %s's processes: %v", s.Name, err)
		} else if n > 0 {
			log.Printf("library: ended %d process trees of %s, taken out of every agent", n, s.Name)
		}
	}
}

// readsOnce is whether program is one of the agents above, which read their
// config as they start.
func readsOnce(program string) bool {
	name := progName(program)
	return name == "codex" || name == "claude"
}

// toEnd are the dropped servers whose processes are ended: those no agent
// has any more, and none while an agent's look hasn't answered (#8245).
// Such an agent is left out of Targets for the pass, so a server its config
// still runs would read as taken out of every agent, and its processes,
// which that agent may be using, ended. Unknown is never dropped: they are
// left running, as before #3885.
func toEnd(dropped []*Server) []*Server {
	all, unknown := knownTargets()
	if len(unknown) > 0 {
		log.Printf("library: not ending the processes of %d servers taken out: can't tell yet whether %s are here", len(dropped), strings.Join(unknown, ", "))
		return nil
	}
	return unused(dropped, all)
}

// unused are the dropped stdio servers no agent has any more. One an agent's
// config runs keeps running, by command and arguments, whatever its name
// there. So does one the library has on for an agent whose config has no
// command of it, given it through the router, at the gateway's address
// (mcp_run.go) or by its own plugin: its open sessions may run the command
// it had, which can be another line than the library's (npxDirect,
// forSerena), so that one is told by its name too. None are unused while the
// library or a config can't be read: what it has is unknown.
func unused(dropped []*Server, all []*Target) []*Server {
	l, err := load()
	if err != nil {
		log.Printf("library: not ending the processes of %d servers taken out: %v", len(dropped), err)
		return nil
	}
	held, on := map[string]bool{}, map[string]bool{}
	for _, t := range all {
		if t.MCP == nil {
			continue
		}
		have, err := t.MCP.read()
		if err != nil {
			log.Printf("library: not ending the processes of %d servers taken out: can't read which %s has", len(dropped), t.Agent.Name)
			return nil
		}
		for _, s := range have {
			held[launchKey(s)] = true
		}
		for _, s := range l.MCP {
			if slices.Contains(s.Agents, t.Agent.ID) && launchKey(have[s.Name]) == "" {
				held[launchKey(s)], on[s.Name] = true, true
			}
		}
	}
	var out []*Server
	for _, s := range dropped {
		k := launchKey(s)
		if k != "" && !held[k] && !on[s.Name] && !slices.ContainsFunc(out, func(o *Server) bool { return launchKey(o) == k }) {
			out = append(out, s)
		}
	}
	return out
}

// launchKey is a stdio server's command and arguments as launchedBy reads
// them; "" for a server with no command, or one too plain to tell its
// processes by (an interpreter with nothing after it).
func launchKey(s *Server) string {
	if s == nil || s.Command == "" || s.URL != "" {
		return ""
	}
	name := progName(s.Command)
	args := words(strings.Join(s.Args, " "))
	if len(args) == 0 && interpreters[name] {
		return ""
	}
	return name + "\x00" + strings.Join(args, "\x00")
}

var interpreters = map[string]bool{
	"node": true, "npx": true, "npm": true, "pnpm": true, "bunx": true, "bun": true, "deno": true,
	"uv": true, "uvx": true, "python": true, "python3": true, "py": true, "pipx": true,
	"docker": true, "podman": true, "sh": true, "bash": true, "zsh": true, "cmd": true,
	"powershell": true, "pwsh": true, "java": true, "go": true, "ruby": true,
}

// launchedBy picks a command line that runs s: its arguments last, with
// its command's program before them. It reads npx -y x run as
// `cmd /d /s /c "npx -y x"` and as `node …\npx-cli.js -y x` alike, the
// wrapper and the node it starts for Codex on Windows.
func launchedBy(s *Server) func(string) bool {
	key := launchKey(s)
	name := progName(s.Command)
	args := words(strings.Join(s.Args, " "))
	return func(line string) bool {
		if key == "" {
			return false
		}
		w := words(line)
		if len(w) <= len(args) || !slices.EqualFunc(w[len(w)-len(args):], args, strings.EqualFold) {
			return false
		}
		before := w[:len(w)-len(args)]
		if len(args) == 0 {
			return progName(before[len(before)-1]) == name
		}
		return slices.ContainsFunc(before, func(x string) bool { return progName(x) == name })
	}
}

// words is a command line split at spaces, its quotes dropped.
func words(line string) []string {
	return strings.Fields(strings.ReplaceAll(line, `"`, " "))
}

// progName is a program's name, lowercased, with no folder, extension or
// -cli: npx for C:\Program Files\nodejs\node_modules\npm\bin\npx-cli.js.
func progName(p string) string {
	p = strings.ToLower(p[strings.LastIndexAny(p, `/\`)+1:])
	for _, ext := range []string{".exe", ".cmd", ".bat", ".ps1", ".js", ".cjs", ".mjs"} {
		p = strings.TrimSuffix(p, ext)
	}
	return strings.TrimSuffix(p, "-cli")
}
