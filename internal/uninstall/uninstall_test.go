package uninstall

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// fakes puts a fake in for everything Run asks of the system, and records
// what it was asked, in order.
func fakes(t *testing.T, list []*agent.Agent, isWired map[string]bool, failing map[string]error) *[]string {
	t.Helper()
	var did []string
	wasAgents, wasConnected, wasDisconnect := agents, connected, disconnectOne
	wasFailover, wasLeftovers, wasPort, wasRestart := endFailover, endLeftovers, portRollouts, restartCodexApp
	wasService, wasAutostart, wasShortcut, wasScheme, wasExe := removeService, autostartOff, removeShortcut, removeScheme, executable
	wasForget, wasTwin := forgetInstall, leaveTwin
	t.Cleanup(func() {
		forgetInstall, leaveTwin = wasForget, wasTwin
		agents, connected, disconnectOne = wasAgents, wasConnected, wasDisconnect
		endFailover, endLeftovers, portRollouts, restartCodexApp = wasFailover, wasLeftovers, wasPort, wasRestart
		removeService, autostartOff, removeShortcut, removeScheme, executable = wasService, wasAutostart, wasShortcut, wasScheme, wasExe
	})
	agents = func() []*agent.Agent { return list }
	connected = func(a *agent.Agent) bool { return isWired[a.ID] }
	disconnectOne = func(a *agent.Agent) error {
		did = append(did, "disconnect "+a.ID)
		if err := failing[a.ID]; err != nil {
			return err
		}
		isWired[a.ID] = false
		return nil
	}
	endFailover = func() (bool, error) { did = append(did, "failover"); return true, nil }
	endLeftovers = func() (bool, error) { did = append(did, "leftovers"); return false, nil }
	leaveTwin = func() (bool, error) { did = append(did, "claude MegaPie"); return false, nil }
	portRollouts = func(time.Duration) { did = append(did, "rollouts") }
	restartCodexApp = func(context.Context, time.Duration) (int, bool, error) {
		did = append(did, "codex app")
		return 1, false, nil
	}
	step := func(name string) func() error {
		return func() error { did = append(did, name); return nil }
	}
	removeService = step("service")
	autostartOff = step("autostart")
	removeShortcut = func(string) error { did = append(did, "shortcut"); return nil }
	removeScheme = func(string) error { did = append(did, "scheme"); return nil }
	forgetInstall = step("install folder")
	executable = func() (string, error) { return "/opt/magpie/magpie", nil }
	return &did
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gone(t *testing.T, p string) bool {
	t.Helper()
	_, err := os.Stat(p)
	return errors.Is(err, os.ErrNotExist)
}

// Uninstalling stops the service before anything else (one still serving
// would wire agents again), disconnects only the agents magpie is in,
// restarts the Codex app's app-server when Codex was one of them, and
// removes magpie's files last.
func TestRunOrder(t *testing.T) {
	codex := &agent.Agent{ID: "codex", Name: "Codex"}
	claude := &agent.Agent{ID: "claude", Name: "Claude Code"}
	gemini := &agent.Agent{ID: "gemini", Name: "Gemini CLI"}
	did := fakes(t, []*agent.Agent{codex, claude, gemini}, map[string]bool{"codex": true, "claude": true}, nil)
	settings := filepath.Join(appdir.Config(), "settings.json")
	write(t, settings, "{}")
	write(t, filepath.Join(appdir.Cache(), "models.json"), "{}")

	r := Run(context.Background())

	want := []string{"service", "autostart", "shortcut", "scheme", "install folder", "failover", "disconnect codex", "disconnect claude", "claude MegaPie", "leftovers", "rollouts", "codex app"}
	if !slices.Equal(*did, want) {
		t.Fatalf("did %q, want %q", *did, want)
	}
	if r.Failed() || r.CodexApp {
		t.Fatalf("report: %+v", r)
	}
	if !gone(t, appdir.Config()) || !gone(t, appdir.Cache()) {
		t.Fatal("MegaPie's folders left")
	}
	if r.Exe != "/opt/magpie/magpie" {
		t.Fatalf("exe %q", r.Exe)
	}
	if len(r.Agents) != 2 || r.Agents[0].What != "Codex" || r.Agents[1].What != "Claude Code" {
		t.Fatalf("agents %+v", r.Agents)
	}
}

// Orca's Disconnect is refused while it runs the user's own Codex
// (agent.FollowsError, eerttreeeert on X); uninstalling disconnects that
// Codex too, which takes Orca off, so it is no failure.
func TestRunPassesAnAgentThatFollows(t *testing.T) {
	orca := &agent.Agent{ID: "orca", Name: "Orca"}
	codex := &agent.Agent{ID: "codex", Name: "Codex"}
	fakes(t, []*agent.Agent{orca, codex}, map[string]bool{"orca": true, "codex": true}, map[string]error{"orca": &agent.FollowsError{App: "Orca", Agents: []string{"Codex"}}})
	r := KeepData(context.Background())
	if r.Failed() || len(r.Agents) != 2 {
		t.Fatalf("report: %+v", r)
	}
}

// KeepData, for install.sh --uninstall, does Run's agents and system and
// leaves magpie's files for a magpie installed again.
func TestKeepData(t *testing.T) {
	codex := &agent.Agent{ID: "codex", Name: "Codex"}
	did := fakes(t, []*agent.Agent{codex}, map[string]bool{"codex": true}, nil)
	settings := filepath.Join(appdir.Config(), "settings.json")
	write(t, settings, "{}")

	r := KeepData(context.Background())

	want := []string{"service", "autostart", "shortcut", "scheme", "install folder", "failover", "disconnect codex", "claude MegaPie", "leftovers", "rollouts", "codex app"}
	if !slices.Equal(*did, want) {
		t.Fatalf("did %q, want %q", *did, want)
	}
	if gone(t, settings) || len(r.Data) != 0 || r.Failed() {
		t.Fatalf("settings gone or data touched: %+v", r)
	}
}

// An agent that can't be disconnected is said, and the rest are still
// done; Codex not among them leaves the Codex app alone.
func TestRunSaysWhatFailed(t *testing.T) {
	claude := &agent.Agent{ID: "claude", Name: "Claude Code"}
	goose := &agent.Agent{ID: "goose", Name: "Goose"}
	did := fakes(t, []*agent.Agent{claude, goose}, map[string]bool{"claude": true, "goose": true}, map[string]error{"claude": errors.New("settings.json: permission denied")})
	r := Run(context.Background())
	if slices.Contains(*did, "codex app") {
		t.Fatalf("the Codex app restarted with no Codex connected: %q", *did)
	}
	if !slices.Contains(*did, "disconnect goose") {
		t.Fatalf("goose skipped after claude failed: %q", *did)
	}
	if !r.Failed() {
		t.Fatal("not failed")
	}
	says := strings.Join(r.Says(), "\n")
	if !strings.Contains(says, "! disconnected Claude Code: settings.json: permission denied") || !strings.Contains(says, "✓ disconnected Goose") {
		t.Fatalf("says:\n%s", says)
	}
}

// A Codex turn still running past the wait leaves the app-server alone,
// and the report tells the user to reopen the app.
func TestRunCodexAppLeft(t *testing.T) {
	codex := &agent.Agent{ID: "codex", Name: "Codex"}
	fakes(t, []*agent.Agent{codex}, map[string]bool{"codex": true}, nil)
	restartCodexApp = func(context.Context, time.Duration) (int, bool, error) { return 0, true, nil }
	if r := Run(context.Background()); !r.CodexApp {
		t.Fatal("CodexApp not said")
	}
}

// What no Disconnect could name (the marks gone with magpie's folder) goes
// even with no agent connected, says so, and restarts the Codex app's
// app-server for it alone; one that can't be taken is said.
func TestRunTakesCodexLeftovers(t *testing.T) {
	t.Run("taken", func(t *testing.T) {
		did := fakes(t, nil, map[string]bool{}, nil)
		endLeftovers = func() (bool, error) { return true, nil }
		r := Run(context.Background())
		if !slices.Contains(*did, "codex app") {
			t.Fatalf("the Codex app not restarted for its leftovers alone: %q", *did)
		}
		if len(r.Agents) != 1 || r.Agents[0].What != "Codex's leftover settings" || r.Agents[0].Err != "" {
			t.Fatalf("agents %+v", r.Agents)
		}
	})
	t.Run("failed", func(t *testing.T) {
		fakes(t, nil, map[string]bool{}, nil)
		endLeftovers = func() (bool, error) { return false, errors.New("config.toml: permission denied") }
		r := Run(context.Background())
		if r.CodexApp {
			t.Fatal("the Codex app restarted over a leftover that failed")
		}
		if !r.Failed() {
			t.Fatal("not failed")
		}
		if says := strings.Join(r.Says(), "\n"); !strings.Contains(says, "! disconnected Codex's leftover settings: config.toml: permission denied") {
			t.Fatalf("says:\n%s", says)
		}
	})
}

// Claude MegaPie.app goes with magpie, Claude Desktop connected or not
// (Armitage on Discord: it stayed in Spotlight), and is said; one that
// can't go is said too.
func TestRunTakesClaudeMagpie(t *testing.T) {
	t.Run("taken", func(t *testing.T) {
		did := fakes(t, nil, map[string]bool{}, nil)
		r := Run(context.Background())
		if !slices.Contains(*did, "claude MegaPie") {
			t.Fatalf("Claude MegaPie not asked after: %q", *did)
		}
		if slices.ContainsFunc(r.System, func(d Done) bool { return d.What == "Claude MegaPie" }) {
			t.Fatalf("none there, yet said: %+v", r.System)
		}
		leaveTwin = func() (bool, error) { return true, nil }
		r = Run(context.Background())
		if !slices.Contains(r.Says(), "✓ removed Claude MegaPie") {
			t.Fatalf("says %q", r.Says())
		}
	})
	t.Run("failed", func(t *testing.T) {
		fakes(t, nil, map[string]bool{}, nil)
		leaveTwin = func() (bool, error) { return true, errors.New("Claude MegaPie is still running") }
		r := Run(context.Background())
		if !r.Failed() {
			t.Fatal("not failed")
		}
		if says := strings.Join(r.Says(), "\n"); !strings.Contains(says, "! removed Claude MegaPie: Claude MegaPie is still running") {
			t.Fatalf("says:\n%s", says)
		}
	})
}

// Skills and servers the user's agents use from the Library stay; the
// rest of magpie's folder goes.
func TestDataKeepsLibraryInUse(t *testing.T) {
	fakes(t, nil, map[string]bool{}, nil)
	skill := filepath.Join(library.Dir(), "skills", "docx", "SKILL.md")
	write(t, skill, "# docx")
	settings := filepath.Join(appdir.Config(), "settings.json")
	write(t, settings, "{}")
	write(t, filepath.Join(appdir.Config(), "usage", "2026-10.db"), "x")

	r := &Report{}
	Data(r)
	if !gone(t, settings) || !gone(t, filepath.Join(appdir.Config(), "usage")) {
		t.Fatal("MegaPie's own files left")
	}
	if gone(t, skill) {
		t.Fatal("a skill in use removed")
	}
	if len(r.Kept) != 1 || r.Kept[0].What != library.Dir() {
		t.Fatalf("kept %+v", r.Kept)
	}

	// an empty Library goes with the rest, a download or an install
	// left in its hidden folders too: magpie's, not the user's
	os.RemoveAll(filepath.Join(library.Dir(), "skills", "docx"))
	for _, d := range []string{".downloads/magpie-skill-1/skills/pdf", ".installing/pdf"} {
		if err := os.MkdirAll(filepath.Join(library.Dir(), filepath.FromSlash(d)), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	r = &Report{}
	Data(r)
	if !gone(t, appdir.Config()) || len(r.Kept) != 0 {
		t.Fatalf("empty library kept: %+v", r)
	}
}

// Never the home, a root or a relative path, from a variable pointing at
// one; a folder inside another is listed once.
func TestFoldersNeverHome(t *testing.T) {
	home, _ := os.UserHomeDir()
	remove, _ := Folders()
	if len(remove) == 0 {
		t.Fatal("nothing to remove")
	}
	for _, p := range remove {
		if !filepath.IsAbs(p) || within(home, p) {
			t.Fatalf("would remove %s (home %s)", p, home)
		}
		for _, q := range remove {
			if p != q && within(p, q) {
				t.Fatalf("%s listed inside %s", p, q)
			}
		}
	}
	root := "/"
	if runtime.GOOS == "windows" {
		root = `C:\`
	}
	h := filepath.Join(root, "Users", "me")
	for p, ok := range map[string]bool{
		"":                                    false,
		"magpie":                              false,
		root:                                  false,
		h:                                     false,
		filepath.Join(root, "Users"):          false,
		filepath.Join(h, ".config", "magpie"): true,
		filepath.Join(root, "Users", "me2"):   true,
	} {
		if removable(p, h) != ok {
			t.Errorf("removable(%q) = %v", p, !ok)
		}
	}
}

// What the app starts as it quits removes magpie's files once the app is
// gone.
func TestAfterExit(t *testing.T) {
	fakes(t, nil, map[string]bool{}, nil)
	settings := filepath.Join(appdir.Config(), "settings.json")
	write(t, settings, "{}")
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r := AfterExit(cmd.Process.Pid, time.Minute)
	if time.Since(start) > 30*time.Second {
		t.Fatal("waited on a process that had ended")
	}
	if r.Failed() || !gone(t, settings) {
		t.Fatalf("report %+v", r)
	}
}

// An agent that couldn't be put back leaves magpie's files: what it had
// before, the user's own key among it, is only there.
func TestRunKeepsTheFilesWhenAnAgentIsLeft(t *testing.T) {
	claude := &agent.Agent{ID: "claude", Name: "Claude Code"}
	failing := map[string]error{"claude": errors.New("settings.json: permission denied")}
	fakes(t, []*agent.Agent{claude}, map[string]bool{"claude": true}, failing)
	settings := filepath.Join(appdir.Config(), "settings.json")
	write(t, settings, "{}")

	r := Run(context.Background())
	if gone(t, settings) || !r.Failed() {
		t.Fatalf("MegaPie's files deleted with Claude Code still on it: %q", r.Says())
	}
	if says := strings.Join(r.Says(), "\n"); !strings.Contains(says, "· kept "+appdir.Config()) {
		t.Fatalf("doesn't say they stay:\n%s", says)
	}

	delete(failing, "claude") // the user mended settings.json
	if r := Run(context.Background()); r.Failed() || !gone(t, settings) {
		t.Fatalf("uninstalled again: %q", r.Says())
	}
}

// home is an empty home of its own.
func home(t *testing.T) string {
	t.Helper()
	h := t.TempDir()
	testenv.SetHome(t, h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	return h
}

// A user who tried MegaPie on magpie's setup, never migrated it, and
// uninstalls MegaPie still has magpie.
func TestDataKeepsMagpiesFolders(t *testing.T) {
	fakes(t, nil, map[string]bool{}, nil)
	h := home(t)
	providers := filepath.Join(h, ".config", "magpie", "providers.json")
	cached := filepath.Join(h, ".cache", "magpie", "models.json")
	write(t, providers, `{"providers":[]}`)
	write(t, cached, "{}")
	skill := filepath.Join(h, ".config", "magpie", "library", "skills", "docx", "SKILL.md")
	write(t, skill, "# docx")

	r := &Report{}
	Data(r)
	for _, p := range []string{providers, cached, skill} {
		if gone(t, p) {
			t.Errorf("%s, magpie's, deleted", p)
		}
	}
	says := strings.Join(r.Says(), "\n")
	for _, p := range []string{filepath.Join(h, ".config", "magpie"), filepath.Join(h, ".cache", "magpie")} {
		if !strings.Contains(says, "· kept "+p) {
			t.Errorf("doesn't say %s stays:\n%s", p, says)
		}
	}
}

func TestDataKeepsMovedMagpie(t *testing.T) {
	h := home(t)
	settings := filepath.Join(h, ".config", "magpie", "settings.json")
	models := filepath.Join(h, ".cache", "magpie", "models.json")
	write(t, settings, "{}")
	write(t, models, "{}")
	if _, err := appdir.AskMove(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	if moved, err := appdir.MovePending(); err != nil || !moved {
		t.Fatalf("move: %v, %v", moved, err)
	}
	r := &Report{}
	Data(r)
	if r.Failed() || gone(t, settings) || gone(t, models) {
		t.Fatalf("lost Magpie's files after a move: %q", r.Says())
	}
}

func TestDataLeavesUserLinkTargets(t *testing.T) {
	for _, skills := range []bool{false, true} {
		h := home(t)
		root := filepath.Join(t.TempDir(), "megapie")
		for _, name := range []string{"config", "cache"} {
			dir := filepath.Join(root, name)
			write(t, filepath.Join(dir, "notes.txt"), "mine")
			if err := os.MkdirAll(filepath.Join(h, "."+name), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(dir, filepath.Join(h, "."+name, "megapie")); err != nil {
				if runtime.GOOS == "windows" {
					t.Skip(err)
				}
				t.Fatal(err)
			}
		}
		if skills {
			write(t, filepath.Join(root, "config", "library", "skills", "mine", "SKILL.md"), "mine")
		}
		r := &Report{}
		Data(r)
		if r.Failed() {
			t.Fatalf("uninstall: %q", r.Says())
		}
		for _, name := range []string{"config", "cache"} {
			link := filepath.Join(h, "."+name, "megapie")
			if b, err := os.ReadFile(filepath.Join(link, "notes.txt")); err != nil || string(b) != "mine" {
				t.Errorf("lost files in linked %s (skills %v): %v", name, skills, r.Says())
			}
		}
	}
}

// The folders moved to another disk (megapie data move) go from there, not
// only the links to them: the providers' keys are in them.
func TestDataFollowsAMove(t *testing.T) {
	fakes(t, nil, map[string]bool{}, nil)
	home(t)
	write(t, filepath.Join(appdir.Config(), "providers.json"), `{"providers":[]}`)
	write(t, filepath.Join(appdir.Cache(), "models.json"), "{}")
	ssd := t.TempDir()
	if err := appdir.Move(filepath.Join(ssd, "megapie")); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(ssd, "megapie", "config", "providers.json")
	if gone(t, moved) {
		t.Fatal("not moved")
	}
	r := &Report{}
	Data(r)
	if r.Failed() || !gone(t, moved) || !gone(t, filepath.Join(ssd, "megapie", "cache")) || !gone(t, appdir.Config()) {
		t.Fatalf("left on the other disk: %q", r.Says())
	}

	// with the Library in use only it stays, reached as before
	home(t)
	skill := filepath.Join(library.Dir(), "skills", "docx", "SKILL.md")
	write(t, skill, "# docx")
	write(t, filepath.Join(appdir.Config(), "providers.json"), `{"providers":[]}`)
	ssd = t.TempDir()
	if err := appdir.Move(filepath.Join(ssd, "megapie")); err != nil {
		t.Fatal(err)
	}
	r = &Report{}
	Data(r)
	if r.Failed() || gone(t, skill) || !gone(t, filepath.Join(ssd, "megapie", "config", "providers.json")) {
		t.Fatalf("with a skill in use: %q", r.Says())
	}
	if err := os.RemoveAll(filepath.Dir(skill)); err != nil {
		t.Fatal(err)
	}
	r = &Report{}
	Data(r)
	if r.Failed() || !gone(t, filepath.Join(ssd, "megapie", "config")) {
		t.Fatalf("empty Library still keeps the moved folder: %q", r.Says())
	}
}

// Goose's config.yaml has a typo: uninstalling skipped Goose, said MegaPie
// was uninstalled and deleted the only copy of what Goose had before.
func TestRunSaysAConfigItCantRead(t *testing.T) {
	fakes(t, nil, nil, nil)
	connected, disconnectOne = (*agent.Agent).Connected, disconnect
	h := home(t)
	path := filepath.Join(h, ".config", "goose", "config.yaml")
	if runtime.GOOS == "windows" {
		path = filepath.Join(os.Getenv("APPDATA"), "Block", "goose", "config", "config.yaml")
	}
	write(t, path, "GOOSE_PROVIDER: openai\nGOOSE_MODEL: gpt-5\n")
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	goose, err := agent.Find("goose")
	if err != nil {
		t.Fatal(err)
	}
	agents = func() []*agent.Agent { return []*agent.Agent{goose} }
	if err := goose.Connect(); err != nil {
		t.Fatal(err)
	}
	good, _ := os.ReadFile(path)
	write(t, path, string(good)+"oops: [\n")

	r := Run(context.Background())
	says := strings.Join(r.Says(), "\n")
	if !strings.Contains(says, "! disconnected Goose: MegaPie can't read Goose's config.yaml") || gone(t, appdir.Config()) {
		t.Fatalf("uninstalled with Goose still on MegaPie:\n%s", says)
	}

	write(t, path, string(good))
	if r := Run(context.Background()); r.Failed() || !gone(t, appdir.Config()) {
		t.Fatalf("mended: %q", r.Says())
	}
	b, _ := os.ReadFile(path)
	if !strings.Contains(string(b), "GOOSE_PROVIDER: openai") || !strings.Contains(string(b), "GOOSE_MODEL: gpt-5") {
		t.Fatalf("Goose isn't back on its own model:\n%s", b)
	}
}

// providers.json can't be read: every agent on MegaPie read as not on it, and
// uninstalling left them on the gateway it took away, with the only copy of
// what they had before.
func TestRunWhileProvidersCantBeRead(t *testing.T) {
	fakes(t, nil, nil, nil)
	connected, disconnectOne = (*agent.Agent).Connected, disconnect
	h := home(t)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Chat: "http://127.0.0.1:1/v1", Models: []string{"m1"}}); err != nil {
		t.Fatal(err)
	}
	claude, openCode := filepath.Join(h, ".claude", "settings.json"), filepath.Join(h, ".config", "opencode", "opencode.json")
	write(t, claude, `{"model": "opus", "env": {"ANTHROPIC_BASE_URL": "https://mine.example", "ANTHROPIC_AUTH_TOKEN": "sk-mine"}}`)
	write(t, openCode, `{"model": "anthropic/claude-opus-5-5"}`)
	var list []*agent.Agent
	for _, id := range []string{"claude", "opencode"} {
		a, err := agent.Find(id)
		if err != nil {
			t.Fatal(err)
		}
		if err := a.Connect(); err != nil {
			t.Fatal(err)
		}
		list = append(list, a)
	}
	agents = func() []*agent.Agent { return list }
	write(t, provider.Path(), "oops {")

	if r := Run(context.Background()); r.Failed() || !gone(t, appdir.Config()) {
		t.Errorf("not uninstalled: %q", r.Says())
	}
	for p, had := range map[string][]string{claude: {`"opus"`, "https://mine.example", "sk-mine"}, openCode: {"anthropic/claude-opus-5-5"}} {
		b, _ := os.ReadFile(p)
		for _, v := range had {
			if s := string(b); !strings.Contains(s, v) || strings.Contains(s, gateway.Addr()) {
				t.Errorf("%s, where the user had %s, says\n%s", p, v, b)
				break
			}
		}
	}
}
