package library

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/appdir"
)

// ---- Antigravity ---------------------------------------------------------------

// agyPluginsSince is the first agy whose `plugin install` takes the skills
// a Claude plugin's manifest names ("skills"), not only its skills folder
// (its changelog, 1.5.6). Before it a plugin of such a manifest would lose
// them, so an older agy, or one whose version can't be told, is given the
// parts.
const agyPluginsSince = "1.5.6"

// nativeIDs are the agents that read the plugin system id's lane installs
// in: Antigravity's app and agy both read ~/.gemini/config, so a plugin
// installed there for one is the other's too.
func nativeIDs(id string) []string {
	if id == "agy" || id == "antigravity" {
		return []string{"agy", "antigravity"}
	}
	return []string{id}
}

// agyPlugs is whether a is an agy whose plugin command takes a Claude
// plugin.
func agyPlugs(a *agent.Agent) bool {
	return a.ID == "agy" && since(agyVersion(a), agyPluginsSince)
}

// agyTakes is whether id is Antigravity or its CLI, with an agy here that
// is given plugins whole.
func agyTakes(id string) bool {
	return len(nativeIDs(id)) > 1 && slices.ContainsFunc(detected(), func(a *agent.Agent) bool {
		return agyPlugs(a) && nativeBin(a) != ""
	})
}

// nativeTo is whether the plugin is given to an agent id's lane installs
// for.
func (b *Plugin) nativeTo(id string) bool {
	return slices.ContainsFunc(nativeIDs(id), func(a string) bool { return slices.Contains(b.Agents, a) })
}

// agyPluginsDir is where Antigravity keeps the plugins installed in it,
// each in a folder of its manifest's name.
func agyPluginsDir() string { return filepath.Join(home(), ".gemini", "config", "plugins") }

// agyMagpiePlugins are the plugins magpie installed in Antigravity, by the
// mark in their folders: another's plugin of the same name isn't one.
func agyMagpiePlugins() []string {
	es, _ := os.ReadDir(agyPluginsDir())
	var out []string
	for _, e := range es {
		if e.IsDir() && isFile(filepath.Join(agyPluginsDir(), e.Name(), nativeMark)) {
			out = append(out, e.Name())
		}
	}
	return out
}

// agyLane installs plugins in Antigravity with agy's own `agy plugin
// install <folder>`, which turns a Claude Code plugin into its own: the
// skills, the subagents, the commands (each a skill, <plugin>-cmd-<name>)
// and the hooks of the events it has. It is given a copy made for it
// (agyStage), not the library's folder, for what that turning leaves out.
// The plugin's MCP servers stay in Antigravity's mcp_config.json as magpie
// writes them, signed in and with the user's changes, so they aren't the
// installed plugin's.
func agyLane(a *agent.Agent, bin string) *nativeLane {
	config := filepath.Dir(agyPluginsDir())
	ln := &nativeLane{key: "agy", agent: "agy", name: a.Name, files: []string{
		filepath.Join(config, "config.json"), filepath.Join(config, "import_manifest.json"),
	}}
	at := func(name string) string { return filepath.Join(agyPluginsDir(), name) }
	// one the user turned off in Antigravity (config.json) is there still,
	// and `plugin install` keeps it off
	ln.has = func(name string) (bool, error) {
		_, err := os.Stat(filepath.Join(at(name), nativeMark))
		if errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		return err == nil, err
	}
	// a folder of that name without magpie's mark is another's plugin,
	// which `plugin install` would write over
	ln.elsewhere = func(b *Plugin) string {
		if _, err := os.Lstat(at(b.Name)); err == nil && !isFile(filepath.Join(at(b.Name), nativeMark)) {
			return at(b.Name)
		}
		return ""
	}
	ln.add = func(b *Plugin, _ bool) error {
		tmp, err := appdir.MkdirTemp("", "magpie-agy-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
		staged := filepath.Join(tmp, b.Name)
		if err := agyStage(b, staged); err != nil {
			return err
		}
		_, err = nativeRun(bin, nil, "plugin", "install", staged)
		return err
	}
	ln.drop = func(name string) error {
		if in, err := ln.has(name); err != nil || !in {
			return err
		}
		_, err := nativeRun(bin, nil, "plugin", "uninstall", name)
		return err
	}
	return ln
}

// agyStaged is how agyStage makes a copy. It changes when agyStage does,
// so that the copies made before are replaced (laneToken).
const agyStaged = "4"

// agyManifest is the manifest the plugin at dir has for Antigravity itself,
// and where: .antigravity-plugin/plugin.json, or a plugin.json at its root
// with Antigravity's own hooks or servers beside it. It is nil for a plugin
// with neither: a plugin.json alone at the root is any tool's.
func agyManifest(dir string) (man map[string]any, at string, err error) {
	at = ".antigravity-plugin/plugin.json"
	man, err = readJSONFile(filepath.Join(dir, filepath.FromSlash(at)))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, "", err
	}
	if err != nil {
		at = "plugin.json"
		if man, err = readJSONFile(filepath.Join(dir, at)); err != nil || !isFile(filepath.Join(dir, "mcp_config.json")) {
			return nil, "", nil
		}
	}
	if man == nil {
		man = map[string]any{}
	}
	return man, at, nil
}

// agySidecars is whether the plugin at dir has sidecars, programs
// Antigravity starts with a plugin and keeps running.
func agySidecars(dir string) bool {
	es, _ := os.ReadDir(dir)
	return slices.ContainsFunc(es, func(e fs.DirEntry) bool {
		return strings.EqualFold(e.Name(), "sidecars") || strings.EqualFold(e.Name(), "sidecars.json")
	})
}

// agyStage puts at dst the copy of plugin b's folder `agy plugin install`
// is given: only what the library read of the plugin and shows (readPlugin).
// agy 1.6.4 leaves ${CLAUDE_PLUGIN_ROOT} in a skill as it is and tells the
// agent no such folder, so each names the library's, as the skill MegaPie
// gives by itself does.
func agyStage(b *Plugin, dst string) error {
	from := pluginDir(b.Name)
	if err := coworkCopy(from, dst, laneToken("agy", b)); err != nil {
		return err
	}
	if err := filepath.WalkDir(dst, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "SKILL.md" {
			return err
		}
		return pluginSkillText(filepath.Dir(p), b.Name)
	}); err != nil {
		return err
	}
	in := func(p string) string { return filepath.Join(dst, filepath.FromSlash(p)) }
	const claude = ".claude-plugin/plugin.json"
	man, err := readJSONFile(in(claude))
	if err != nil {
		return fmt.Errorf("plugin.json: %w", err)
	}
	own, at, err := agyManifest(dst)
	if err != nil {
		return err
	}
	// the parts are where the library found them (readPlugin): Claude Code's
	// manifest first, then Codex's, then Antigravity's
	parts := maps.Clone(man)
	if parts == nil {
		parts = map[string]any{}
	}
	codex, err := readJSONFile(in(".codex-plugin/plugin.json"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	for _, m := range []map[string]any{codex, own} {
		for _, k := range []string{"skills"} {
			if _, ok := parts[k]; !ok && m[k] != nil {
				parts[k] = m[k]
			}
		}
	}
	if err := agyStrip(dst); err != nil {
		return err
	}
	if err := agyWriteManifest(in(claude), b.Name, man, parts); err != nil {
		return err
	}
	if own != nil {
		if err := agyWriteManifest(in(at), b.Name, own, parts); err != nil {
			return err
		}
	}
	return nil
}

// agyInert are the JSON files at a plugin's root that say how its scripts
// run (package.json's "type") and nothing to agy.
var agyInert = []string{"package.json", "package-lock.json", "tsconfig.json", "jsconfig.json", "deno.json"}

// agyStrip takes out of the copy at dst every manifest and every file at
// its root agy could read something to run from. Names are compared without
// case, as a Mac's or Windows' disk does.
func agyStrip(dst string) error {
	es, err := os.ReadDir(dst)
	if err != nil {
		return err
	}
	for _, e := range es {
		name, p := strings.ToLower(e.Name()), filepath.Join(dst, e.Name())
		out := false
		if e.IsDir() {
			out = name == "sidecars" || strings.HasPrefix(name, ".") && (strings.HasSuffix(name, "plugin") || isFile(filepath.Join(p, "plugin.json")))
		} else {
			out = filepath.Ext(name) == ".json" && !slices.Contains(agyInert, name)
		}
		if !out {
			continue
		}
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// agyWriteManifest writes a plugin's manifest man at p under the library's
// name for it: what describes it, and where its parts are. Its hooks and
// servers aren't among them, nor anything else a manifest may name.
func agyWriteManifest(p, name string, man, parts map[string]any) error {
	m := map[string]any{}
	for _, k := range []string{"version", "displayName", "description", "author", "homepage", "repository", "license", "keywords", "logo", "suggestedPrompts"} {
		if v, ok := man[k]; ok {
			m[k] = v
		}
	}
	for _, k := range []string{"skills"} {
		if v, ok := parts[k]; ok {
			m[k] = v
		}
	}
	m["name"] = name
	raw, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return agyWrite(p, append(raw, '\n'), 0o644)
}

func agyWrite(p string, raw []byte, mode fs.FileMode) error {
	if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return os.WriteFile(p, raw, mode)
}
