package library

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
)

func whats(ls []PluginLeft) []string {
	out := []string{}
	for _, x := range ls {
		out = append(out, x.What)
	}
	return out
}

// MegaPie gives agents a plugin's skills and MCP servers. Its commands,
// subagents and hooks go to none, nor then what Claude Code runs only of a
// plugin it has whole: each is named before the plugin is installed, as it
// is, and on its row after, wherever the plugin keeps it.
func TestPluginSaysWhatIsLeftOut(t *testing.T) {
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  []string
	}{
		{"nothing", nil, []string{}},
		{"its folders", map[string]string{
			"commands/ship.md": "Ship it\n", "agents/reviewer.md": "Review\n", "hooks/hooks.json": `{"hooks":{}}`,
		}, []string{"commands", "subagents", "hooks"}},
		{"Claude Code's manifest", map[string]string{
			".claude-plugin/plugin.json": `{"name":"acme-kit","commands":"./more/ship.md","agents":["./more/r.md"]}`,
		}, []string{"commands", "subagents"}},
		{"Codex's manifest", map[string]string{
			".codex-plugin/plugin.json": `{"name":"acme-kit","hooks":"./codex-hooks.json"}`,
		}, []string{"hooks"}},
		{"Antigravity's hooks", map[string]string{
			"hooks.json": `{"guard":{"PreToolUse":[]}}`, "plugin.json": `{"name":"acme-kit"}`,
		}, []string{"hooks"}},
		{"what Claude Code runs of the whole", map[string]string{
			"commands/ship.md": "Ship it\n", "monitors/monitors.json": `[{"name":"watch","command":"tail -F x"}]`, "bin/tool": "x\n",
		}, []string{"commands", "monitor watch", "program bin/tool"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := sandbox(t)
			pluginAgents(t, h)
			src := filepath.Join(t.TempDir(), "acme")
			writeNativePlugin(t, src)
			for f, s := range tc.files {
				write(t, filepath.Join(src, f), s)
			}
			p, err := ProbePlugins(src)
			if err != nil {
				t.Fatal(err)
			}
			if got := whats(p.Candidates[0].Left); !slices.Equal(got, tc.want) {
				t.Errorf("before it is installed: %q, want %q", got, tc.want)
			}
			if ps := p.Candidates[0].ClaudeOnly; len(ps) != 0 {
				t.Errorf("said to run in Claude Code, which isn't given them: %+v", ps)
			}
			says := func(when string, res *Result, want []string) {
				t.Helper()
				said := []string{}
				for _, x := range res.Skipped {
					what, _, _ := strings.Cut(x.Error, ": ")
					said = append(said, what)
					if x.What != "plugin:acme-kit" {
						t.Errorf("%s, said of %q: %s", when, x.What, x.Error)
					}
				}
				if !slices.Equal(said, want) {
					t.Errorf("%s: %q, want %q", when, said, want)
				}
			}
			says("as it is installed", ok(t)(InstallPlugins(src, nil, []string{"claude"})), tc.want)
			row := func(when string) {
				t.Helper()
				if got := leftOfPlugin(View0(t)); !slices.Equal(append([]string{}, got...), tc.want) {
					t.Errorf("%s: %q, want %q", when, got, tc.want)
				}
			}
			row("on its row")
			// installed by a MegaPie that dropped them with nothing said
			patch(t, path(), func(m map[string]any) { delete(m["plugins"].([]any)[0].(map[string]any), "left") })
			row("on the row of one installed before")
			says("an update that finds nothing new", ok(t)(UpdatePlugin("acme-kit")), []string{})
			write(t, filepath.Join(src, "skills/tdd/SKILL.md"), pluginTestSkill("tdd")+"More.\n")
			says("an update to other files", ok(t)(UpdatePlugin("acme-kit")), tc.want)
		})
	}
}

// A marketplace can say a plugin's hooks itself, in none of its files.
func TestPluginSaysAMarketplacesHooksAreLeftOut(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	mk := t.TempDir()
	writeNativePlugin(t, filepath.Join(mk, "acme"))
	write(t, filepath.Join(mk, "acme/bin/tool"), "x\n")
	write(t, filepath.Join(mk, ".claude-plugin/marketplace.json"), `{"name":"m","plugins":[{"name":"acme-kit","source":"./acme",
		"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo done"}]}]}}]}`)
	p, err := ProbePlugins(mk)
	if err != nil {
		t.Fatal(err)
	}
	if got := whats(p.Candidates[0].Left); !slices.Equal(got, []string{"hooks"}) {
		t.Errorf("before it is installed: %q", got)
	}
	// its folder has none of them, so that still goes to Claude Code whole
	samePartsSaid(t, "before", p.Candidates[0].ClaudeOnly, map[string]string{"program bin/tool": ""})
	nativeOn(t, nativeAgents(t, h))
	ok(t)(InstallPlugins(mk, []string{"acme-kit"}, []string{"claude"}))
	if ps := Settled(); len(ps) > 0 {
		t.Fatalf("%+v", ps)
	}
	v := View0(t)
	if got := v.Plugins[0].Native; !slices.Equal(got, []string{"claude"}) {
		t.Fatalf("installed whole in %q", got)
	}
	if got := leftOfPlugin(v); !slices.Equal(got, []string{"hooks"}) {
		t.Errorf("on its row: %q", got)
	}
	samePartsSaid(t, "after", v.Plugins[0].ClaudeOnly, map[string]string{"program bin/tool": ""})
}

// magpieWhole is a home whose Claude Code, Codex and Antigravity each have
// the library's plugin whole, hooks, a subagent and a command in it, as
// Magpie installed it and wrote down.
func magpieWhole(t *testing.T) (h, src string, ran *[]string, run func(string, []string) error) {
	t.Helper()
	h, plugins := agyPlugins(t, "1.6.4")
	pluginAgents(t, h)
	src = filepath.Join(t.TempDir(), "acme")
	writePlugin(t, src)
	write(t, filepath.Join(src, "monitors/monitors.json"), `[{"name":"watch","command":"tail -F x"}]`)
	ok(t)(InstallPlugins(src, nil, nil))

	cc, agy := nativeAgents(t, h), agyFake(plugins)
	run = func(name string, args []string) error {
		if name == "agy" {
			return agy(name, args)
		}
		return cc(name, args)
	}
	write(t, filepath.Join(pluginsDir(), ".claude-plugin/marketplace.json"), `{"name":"magpie-library","plugins":[{"name":"acme-kit","source":"./acme-kit"}]}`)
	for _, c := range [][]string{
		{"claude", "plugin", "marketplace", "add", pluginsDir()}, {"claude", "plugin", "install", "acme-kit@magpie-library"},
		{"codex", "plugin", "marketplace", "add", pluginsDir()}, {"codex", "plugin", "add", "acme-kit@magpie-library"},
	} {
		if err := run(c[0], c[1:]); err != nil {
			t.Fatal(err)
		}
	}
	b := gjson.Get(read(t, path()), "plugins.0")
	tok := b.Get("hash").String() + "|" + b.Get("installed").String() + "|" + b.Get("version").String()
	at := filepath.Join(plugins, "acme-kit")
	write(t, filepath.Join(at, ".magpie-plugin"), "copied from "+pluginDir("acme-kit")+" by magpie\n"+tok+"|3\n")
	write(t, filepath.Join(at, ".claude-plugin/plugin.json"), `{"name":"acme-kit"}`)
	write(t, filepath.Join(at, "skills/tdd/SKILL.md"), pluginTestSkill("tdd"))
	write(t, filepath.Join(at, "hooks/hooks.json"), `{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"echo done"}]}]}}`)
	lanes := map[string]map[string]string{"claude": {"acme-kit": tok}, "codex": {"acme-kit": tok}, "agy": {"acme-kit": tok + "|3"}}
	st, err := json.Marshal(map[string]any{"lanes": map[string]string{"claude": "claude", "codex": "codex", "agy": "agy"}, "given": lanes, "wanted": lanes})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(Dir(), "plugin-native.json"), string(st))
	ok(t)(PluginAgents("acme-kit", []string{"claude", "codex", "agy"}))
	return h, src, nativeOn(t, run), run
}

// hasWhole and hasLoose are which of the three have the plugin whole, and
// which its skill by itself.
func hasWhole(t *testing.T, h string) string {
	t.Helper()
	cl, cx := wholeIn(t, h)
	return fmt.Sprintf("claude %v, codex %v, agy %v", cl, cx, exists(filepath.Join(h, ".gemini/config/plugins/acme-kit/hooks/hooks.json")))
}

func hasLoose(t *testing.T, h string) string {
	t.Helper()
	return fmt.Sprintf("claude %v, codex %v, agy %v", exists(filepath.Join(h, ".claude/skills/tdd")), exists(filepath.Join(h, ".codex/skills/tdd")), exists(filepath.Join(h, ".gemini/config/skills/tdd")))
}

const (
	inAll  = "claude true, codex true, agy true"
	inNone = "claude false, codex false, agy false"
)

// A plugin with hooks, subagents or commands is given to no agent whole any
// more, but one an agent has whole already keeps working there: only what
// its user does to it takes it out, and its skills then go in by themselves.
func TestPluginAlreadyWholeStaysWhole(t *testing.T) {
	for _, tc := range []struct {
		name        string
		do          func(t *testing.T, h, src string, run func(string, []string) error)
		whole       string
		loose       string
		leftOnceOut bool
	}{
		{name: "nothing", do: func(*testing.T, string, string, func(string, []string) error) {}, whole: inAll, loose: inNone},
		{name: "a server added", do: func(t *testing.T, h, _ string, _ func(string, []string) error) {
			ok(t)(SaveServer("", Server{Name: "notes", Transport: "stdio", Command: "notes", Agents: []string{"claude"}}))
			if !strings.Contains(read(t, filepath.Join(h, ".claude.json")), "notes") {
				t.Error("Claude Code wasn't given the server")
			}
		}, whole: inAll, loose: inNone},
		{name: "an update that finds nothing new", do: func(t *testing.T, _, _ string, _ func(string, []string) error) {
			if res := ok(t)(UpdatePlugin("acme-kit")); !slices.Contains(res.Current, "acme-kit") {
				t.Errorf("not said to be up to date: %+v", res)
			}
		}, whole: inAll, loose: inNone},
		{name: "an update to other files", do: func(t *testing.T, _, src string, _ func(string, []string) error) {
			write(t, filepath.Join(src, "skills/tdd/SKILL.md"), pluginTestSkill("tdd")+"More.\n")
			ok(t)(UpdatePlugin("acme-kit"))
		}, whole: inNone, loose: inAll, leftOnceOut: true},
		{name: "taken off Codex", do: func(t *testing.T, _, _ string, _ func(string, []string) error) {
			ok(t)(PluginAgents("acme-kit", []string{"claude", "agy"}))
		}, whole: "claude true, codex false, agy true", loose: inNone},
		{name: "turned off", do: func(t *testing.T, _, _ string, _ func(string, []string) error) {
			ok(t)(PluginOn("acme-kit", false))
		}, whole: inNone, loose: inNone, leftOnceOut: true},
		{name: "one of its skills taken out", do: func(t *testing.T, _, _ string, _ func(string, []string) error) {
			ok(t)(RemoveSkill("tdd"))
		}, whole: inNone, loose: inNone, leftOnceOut: true},
		{name: "uninstalled in Claude Code by its user", do: func(t *testing.T, _, _ string, run func(string, []string) error) {
			if err := run("claude", []string{"plugin", "uninstall", "--keep-data", "acme-kit@magpie-library"}); err != nil {
				t.Fatal(err)
			}
		}, whole: "claude false, codex true, agy true", loose: "claude true, codex false, agy false", leftOnceOut: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, src, ran, run := magpieWhole(t)
			tc.do(t, h, src, run)
			settle := func(when string) {
				t.Helper()
				if ps := Settled(); len(ps) > 0 {
					t.Fatalf("%s: %+v", when, ps)
				}
			}
			settle("after it")
			// and as MegaPie starts
			ok(t)(Sync())
			settle("at the start")
			if got := hasWhole(t, h); got != tc.whole {
				t.Errorf("whole: %s, want %s; ran:\n%s", got, tc.whole, strings.Join(*ran, "\n"))
			}
			if got := hasLoose(t, h); got != tc.loose {
				t.Errorf("its skill by itself: %s, want %s", got, tc.loose)
			}
			for _, c := range *ran {
				if strings.Contains(c, "install acme-kit") && !strings.Contains(c, "uninstall") || strings.Contains(c, "plugin add acme-kit") || strings.HasPrefix(c, "agy plugin install") {
					t.Errorf("installed again: %s", c)
				}
			}
			// Claude Code and Codex look an installed plugin up in the marketplace
			listed := strings.Contains(read(t, filepath.Join(pluginsDir(), ".claude-plugin/marketplace.json")), `"acme-kit"`)
			if want := strings.Contains(tc.whole, "true"); listed != want {
				t.Errorf("listed in the marketplace: %v, want %v", listed, want)
			}
			left, runs := []string{}, map[string]string{"monitor watch": "tail -F x"}
			if tc.leftOnceOut {
				left, runs = []string{"commands", "subagents", "hooks", "monitor watch"}, nil
			}
			v := View0(t)
			if got := append([]string{}, leftOfPlugin(v)...); !slices.Equal(got, left) {
				t.Errorf("left out of what its agents have: %q, want %q", got, left)
			}
			samePartsSaid(t, "in Claude Code", v.Plugins[0].ClaudeOnly, runs)
		})
	}
}

// One removed goes out of every agent that has it whole.
func TestPluginAlreadyWholeRemoved(t *testing.T) {
	h, _, _, _ := magpieWhole(t)
	if got := hasWhole(t, h); got != inAll {
		t.Fatalf("whole before: %s", got)
	}
	ok(t)(RemovePlugin("acme-kit"))
	if ps := Settled(); len(ps) > 0 {
		t.Fatalf("%+v", ps)
	}
	if got := hasWhole(t, h); got != inNone {
		t.Errorf("whole: %s", got)
	}
	if _, err := os.Stat(pluginDir("acme-kit")); err == nil {
		t.Error("its folder stays")
	}
}
