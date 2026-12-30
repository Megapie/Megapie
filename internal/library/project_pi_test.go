package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// The Pi packages an older magpie gave a project by source stay in its
// .pi/settings.json as the user's, one turned off or adopted as it was, and
// in its worktree's; only a plugin's folder is still magpie's to take out.
// The library keeps nothing of them, and removing the project leaves them.
func TestProjectPiPackagesStayAfterUpgrade(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "pi-kit")
	write(t, filepath.Join(src, "package.json"), `{"name":"pi-kit","pi":{"extensions":["./index.ts"]}}`)
	write(t, filepath.Join(src, "index.ts"), "export default function () {}\n")
	ok(t)(InstallPlugins(src, nil, []string{}))
	dir := filepath.Join(t.TempDir(), "a")
	gitInit(t, dir)
	ok(t)(AddProject(dir))
	ok(t)(ProjectPlugin(dir, "pi-kit", []string{"pi"}))
	wt := filepath.Join(filepath.Dir(dir), "a-wt")
	own := filepath.Join(dir, ".git", "worktrees", "a-wt")
	write(t, filepath.Join(wt, ".git"), "gitdir: "+own+"\n")
	write(t, filepath.Join(own, "gitdir"), filepath.Join(wt, ".git")+"\n")
	write(t, filepath.Join(own, "commondir"), "../..\n")
	keepProjectTrees()

	// as an older magpie left them
	kit, _ := json.Marshal(pluginDir("pi-kit"))
	off := `{"extensions":[],"prompts":[],"skills":[],"source":"npm:pi-off","themes":[]}`
	for _, d := range []string{dir, wt} {
		write(t, filepath.Join(d, ".pi/settings.json"), `{"packages":[`+string(kit)+`,"npm:pi-on",`+off+`]}`)
	}
	var lib map[string]any
	if err := json.Unmarshal([]byte(read(t, path())), &lib); err != nil {
		t.Fatal(err)
	}
	p := lib["projects"].([]any)[0].(map[string]any)
	for _, x := range []map[string]any{p, p["trees"].([]any)[0].(map[string]any)} {
		var recs []any
		if err := json.Unmarshal([]byte(`[{"source":"npm:pi-on","entry":"npm:pi-on"},{"source":"npm:pi-off","entry":`+off+`,"orig":"npm:pi-off"}]`), &recs); err != nil {
			t.Fatal(err)
		}
		x["pi"] = map[string]any{"npm:pi-on": "on", "npm:pi-off": "off"}
		x["piNotCarried"] = []any{map[string]any{"kind": "extension", "source": "./x.ts"}}
		x["piRecs"] = append(x["piRecs"].([]any), recs...)
	}
	b, err := json.Marshal(lib)
	if err != nil {
		t.Fatal(err)
	}
	write(t, path(), string(b))
	if err := CleanRemovedServers(); err != nil {
		t.Fatal(err)
	}
	ok(t)(Sync())
	if s := read(t, path()); strings.Contains(s, "npm:pi-") || strings.Contains(s, "piNotCarried") {
		t.Errorf("the library still has them:\n%s", s)
	}
	packages := func(d string) string {
		return strings.Join(strings.Fields(read(t, filepath.Join(d, ".pi/settings.json"))), "")
	}
	for _, d := range []string{dir, wt} {
		if got := packages(d); got != `{"packages":[`+string(kit)+`,"npm:pi-on",`+off+`]}` {
			t.Errorf("%s after the upgrade: %s", d, got)
		}
	}
	ok(t)(ProjectPlugin(dir, "pi-kit", nil))
	ok(t)(RemoveProject(dir, false))
	if n := len(View0(t).Projects); n != 0 {
		t.Errorf("%d projects left", n)
	}
	for _, d := range []string{dir, wt} {
		if got := packages(d); got != `{"packages":["npm:pi-on",`+off+`]}` {
			t.Errorf("%s with the plugin and project gone: %s", d, got)
		}
	}
}

// A plugin that is a Pi package, given to a project for Pi (#7243), is one
// entry of its .pi/settings.json: its folder. Applied again it stays one;
// withdrawn, only that entry goes; a declaration the project has of the same
// package is left byte for byte.
func TestProjectPluginPiPackage(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "acme")
	writePlugin(t, src)
	if err := os.WriteFile(filepath.Join(src, "package.json"), []byte(`{"name":"acme-kit","pi":{"skills":["./skills"],"extensions":["./extension.ts"]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	ok(t)(InstallPlugins(src, nil, []string{}))
	dir := pluginDir("acme-kit")
	a, b := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	for _, d := range []string{a, b} {
		gitInit(t, d)
		ok(t)(AddProject(d))
	}
	file := filepath.Join(a, ".pi/settings.json")
	count := func(p string) int { return strings.Count(read(t, p), inJSON(dir)) }

	// not for Pi: no package
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"claude"}))
	gone(t, file)
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"pi"}))
	if count(file) != 1 {
		t.Fatalf("one entry for the plugin:\n%s", read(t, file))
	}
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"pi"}))
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"pi", "claude"}))
	if count(file) != 1 {
		t.Fatalf("applied again:\n%s", read(t, file))
	}
	gone(t, filepath.Join(b, ".pi"))
	ok(t)(ProjectPlugin(a, "acme-kit", nil))
	gone(t, file)

	// the project's own filtered declaration of the same folder
	own := "{\n  \"theme\": \"dark\",\n  \"packages\": [{\"source\": " + strconv.Quote(dir) + ", \"skills\": [\"demo\"]}]\n}\n"
	write(t, file, own)
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"pi"}))
	if read(t, file) != own {
		t.Fatalf("assignment changed the native entry:\n%s", read(t, file))
	}
	ok(t)(ProjectPlugin(a, "acme-kit", nil))
	if read(t, file) != own {
		t.Fatalf("withdrawal changed the native entry:\n%s", read(t, file))
	}

	// beside the project's other packages: only the managed entry goes
	write(t, file, "{\"packages\": [\"npm:pi-own\"]}\n")
	ok(t)(ProjectPlugin(a, "acme-kit", []string{"pi"}))
	if s := read(t, file); count(file) != 1 || !strings.Contains(s, "npm:pi-own") {
		t.Fatalf("beside:\n%s", s)
	}
	ok(t)(ProjectPlugin(a, "acme-kit", nil))
	if s := read(t, file); strings.Contains(s, dir) || !strings.Contains(s, "npm:pi-own") {
		t.Fatalf("withdrawn:\n%s", s)
	}
}

// An extension-only Pi package (#7267, jinpwng) is a plugin: the probe
// finds it by its package.json, shows its extension and names it by the
// package, and a project giving it to Pi gets one entry, its folder.
func TestPiExtensionOnlyPackageIsAPlugin(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "folder")
	write(t, filepath.Join(src, "package.json"), `{"name":"@acme/pi-guard","version":"1.2.0","description":"Guards","pi":{"extensions":["./extension.ts"]}}`)
	write(t, filepath.Join(src, "extension.ts"), "export default function (pi: any) { pi.on('session_start', async () => {}) }\n")
	forgetProbes()
	p, err := ProbePlugins(src)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Candidates) != 1 || p.Candidates[0].Extensions != 1 || p.Candidates[0].Name != "acme-pi-guard" || p.Candidates[0].Version != "1.2.0" {
		t.Fatalf("probe: %+v", p.Candidates)
	}
	ok(t)(InstallPlugins(src, nil, []string{}))
	v := View0(t)
	if len(v.Plugins) != 1 || v.Plugins[0].Name != "acme-pi-guard" || !slices.Equal(v.Plugins[0].Extensions, []string{"extension.ts"}) {
		t.Fatalf("bundle: %+v", v.Plugins)
	}
	if len(v.Skills)+len(v.Servers) != 0 {
		t.Fatalf("an extension is no library item: %+v", v)
	}
	proj := filepath.Join(t.TempDir(), "proj")
	gitInit(t, proj)
	ok(t)(AddProject(proj))
	file := filepath.Join(proj, ".pi/settings.json")
	write(t, file, "{\"packages\": [\"npm:pi-own\"]}\n")
	ok(t)(ProjectPlugin(proj, "acme-pi-guard", []string{"pi"}))
	ok(t)(ProjectPlugin(proj, "acme-pi-guard", []string{"pi"}))
	s := read(t, file)
	if strings.Count(s, inJSON(pluginDir("acme-pi-guard"))) != 1 || !strings.Contains(s, "npm:pi-own") {
		t.Fatalf("one entry beside the project's own:\n%s", s)
	}
	ok(t)(ProjectPlugin(proj, "acme-pi-guard", nil))
	if s := read(t, file); strings.Contains(s, inJSON(pluginDir("acme-pi-guard"))) || !strings.Contains(s, "npm:pi-own") {
		t.Fatalf("withdrawn:\n%s", s)
	}

	// a package.json with no "pi" object is no plugin still
	plain := filepath.Join(t.TempDir(), "plain")
	write(t, filepath.Join(plain, "package.json"), `{"name":"left-pad"}`)
	forgetProbes()
	if _, err := ProbePlugins(plain); err == nil || !strings.Contains(err.Error(), "no plugin") {
		t.Fatalf("a plain package: %v", err)
	}
}

// The extensions a package declares, resolved as Pi does: a file, a
// folder's index, each extension in a folder, a glob, and "!" leaving one
// out; nothing outside the package.
func TestPiPackageExtensions(t *testing.T) {
	d := t.TempDir()
	write(t, filepath.Join(d, "package.json"), `{"pi":{"extensions":["./a.ts","./withindex","./many","./globbed/*.ts","!globbed/skip.ts","../out.ts"]}}`)
	for _, f := range []string{"a.ts", "withindex/index.ts", "withindex/helper.ts", "many/x.ts", "many/y.js", "many/notes.md", "globbed/g.ts", "globbed/skip.ts"} {
		write(t, filepath.Join(d, f), "//")
	}
	write(t, filepath.Join(filepath.Dir(d), "out.ts"), "//")
	got := piPackageExtensions(d)
	want := []string{"a.ts", "globbed/g.ts", "many/x.ts", "many/y.js", "withindex/index.ts"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	nopi := t.TempDir()
	write(t, filepath.Join(nopi, "package.json"), `{"name":"x"}`)
	write(t, filepath.Join(nopi, "extensions/e.ts"), "//")
	if got := piPackageExtensions(nopi); got != nil {
		t.Fatalf("no pi object: %v", got)
	}
}
