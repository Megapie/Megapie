package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/testenv"
)

// piReleased serves v as the newest Pi of pi.dev, and has npm's registry
// say another, which an update of Pi's install script's Pi isn't to.
func piReleased(t *testing.T, v string) {
	t.Helper()
	pi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"ok":true,"version":"` + v + `","packageName":"@earendil-works/pi-coding-agent"}`))
	}))
	npm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"9.9.9"}`))
	}))
	useRegistry(t, npm.URL)
	was := piReleases
	piReleases = pi.URL
	versions, latests = memo{}, memo{}
	t.Cleanup(func() {
		pi.Close()
		npm.Close()
		piReleases = was
		versions, latests = memo{}, memo{}
	})
}

// The Pi of Pi's install script, in its own folder alone, is on the Agents
// page with its version and pi.dev's newest, and is updated by pi update
// through its launcher, never by npm beside it (huoxin on X). An npm Pi on
// PATH comes before it and is npm's to update.
func TestPiInstallersUpdate(t *testing.T) {
	home := syncHome(t)
	home, _ = filepath.EvalSymlinks(home)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PI_CODING_AGENT_DIR", "")
	t.Setenv("PATH", t.TempDir())
	piReleased(t, "1.12.0")
	dir := filepath.Join(home, ".pi", "agent")
	bin := testenv.LayPi(t, dir, "1.11.0", "#!/bin/sh\necho 1.11.0\n")
	proc.Forget()
	t.Cleanup(proc.Forget)

	oldVer, oldRun, oldCheck := runVersion, runUpdate, runCheck
	t.Cleanup(func() { runVersion, runUpdate, runCheck = oldVer, oldRun, oldCheck })
	runVersion = func(bin string) string {
		t.Errorf("%s was run for its version", bin)
		return ""
	}
	runCheck = func(context.Context, string, []string) (string, int, error) { return "1.12.0", 0, nil }
	var ran [][]string
	runUpdate = func(_ context.Context, u *updater) ([]byte, error) {
		ran = append(ran, u.cmd)
		testenv.LayPi(t, dir, "1.12.0", "#!/bin/sh\necho 1.12.0\n") // the launcher is written as it was
		return []byte("Updated pi to 1.12.0"), nil
	}

	a := pi(home)
	if got := a.BinPath(); got != bin {
		t.Fatalf("BinPath() = %q, want the installer's %q", got, bin)
	}
	shown := filepath.Base(bin) + " update"
	c, ok := a.CLI()
	if !ok || c.Path != bin || c.Version != "1.11.0" || c.Latest != "1.12.0" || !c.Update || c.Via != "self" || c.Command != shown {
		t.Fatalf("before: %+v %v", c, ok)
	}
	if c, err := a.UpdateCLI(); err != nil || c.Version != "1.12.0" || c.Update {
		t.Fatalf("after: %+v, %v", c, err)
	}
	if want := [][]string{{bin, "update"}}; !reflect.DeepEqual(ran, want) {
		t.Fatalf("ran %q, want %q", ran, want)
	}
	if runtime.GOOS == "windows" {
		return // links; the installer puts its folder on the user's PATH there
	}

	// the installer's link to it in a folder of PATH
	local := filepath.Join(home, ".local", "bin")
	at := link(t, bin, filepath.Join(local, "pi"))
	t.Setenv("PATH", local)
	proc.Forget()
	if c, ok := a.CLI(); !ok || c.Path != at || c.Version != "1.12.0" || c.Via != "self" || c.Command != "pi update" {
		t.Errorf("linked: %+v %v", c, ok)
	}

	// npm's on PATH
	runVersion = func(string) string { return "0.73.1" }
	npm := filepath.Join(home, "npm")
	file(t, filepath.Join(npm, "bin", "npm"), "#!/bin/sh\n")
	mine := fakePiInstall(t, npm)
	t.Setenv("PATH", filepath.Dir(mine))
	proc.Forget()
	if c, ok := a.CLI(); !ok || c.Path != mine || c.Version != "0.73.1" || c.Latest != "9.9.9" || c.Via != "npm" || !strings.HasPrefix(c.Command, "npm install -g ") {
		t.Errorf("npm's: %+v %v", c, ok)
	}
}

// Pi's own model registry is read from the release Pi's install script put
// in, which its launcher, no link into it, starts.
func TestPiInstallersModels(t *testing.T) {
	home, dir := piNativeHome(t)
	t.Setenv("PATH", t.TempDir())
	testenv.LayPi(t, dir, "1.11.0", "#!/bin/sh\n")
	proc.Forget()
	t.Cleanup(proc.Forget)
	data := filepath.Join("node_modules", "@earendil-works", "pi-ai", "dist", "providers", "data", "openai-codex.json")
	writeFile(t, filepath.Join(dir, "install", "releases", "1.11.0", data), `{"openai-codex-responses": {
	  "chat:gpt-6-astra": {"id":"gpt-6-astra","name":"GPT-6 Astra","provider":"openai-codex","input":["text"],"type":"chat"}}}`)
	nodeModulesOf = findNodeModules
	t.Cleanup(func() { nodeModulesOf = func(string, []string) []string { return nil } })
	if got := pickRows(pi(home).Field("model").Options(map[string]string{}), "openai-codex/"); len(got) != 1 || got[0].value != "openai-codex/gpt-6-astra" {
		t.Fatalf("its own models: %+v", got)
	}
}
