package library

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/proc"
)

// A server turned off goes from the agents that run it only once no agent's
// config runs that command: another agent's entry, or the user's own under
// another name, keeps it (#3885).
func TestDroppedServerEndedOnceNoAgentRunsIt(t *testing.T) {
	h := sandbox(t)
	write(t, filepath.Join(h, ".codex", "config.toml"), "")
	write(t, filepath.Join(h, ".config", "opencode", "opencode.json"), "{}")
	var dropped []*Server
	was := ending
	ending = func(d []*Server) { dropped = append(dropped, d...) }
	t.Cleanup(func() { ending = was })
	names := func(ss []*Server) []string {
		var out []string
		for _, s := range ss {
			out = append(out, s.Name+": "+s.Command+" "+filepath.Join(s.Args...))
		}
		return out
	}

	ok(t)(SaveServer("", Server{Name: "tavily", Transport: "stdio", Command: "npx", Args: []string{"-y", "tavily-mcp"}, Agents: []string{"codex", "opencode"}}))
	if len(dropped) != 0 {
		t.Fatalf("dropped on adding: %v", names(dropped))
	}
	ok(t)(ServerAgents("tavily", []string{"opencode"}))
	if got := names(dropped); !slices.Equal(got, []string{"tavily: npx " + filepath.Join("-y", "tavily-mcp")}) {
		t.Fatalf("dropped from codex: %v", got)
	}
	if got := unused(dropped, Targets()); len(got) != 0 {
		t.Errorf("OpenCode runs it still, but it is ended: %v", names(got))
	}

	// the user's own entry in Claude Code, by another name, runs the same
	write(t, filepath.Join(h, ".claude.json"), `{"mcpServers": {"web": {"command": "npx", "args": ["-y", "tavily-mcp"]}}}`)
	dropped = nil
	ok(t)(ServerAgents("tavily", nil))
	if len(dropped) != 1 {
		t.Fatalf("dropped from opencode: %v", names(dropped))
	}
	if got := unused(dropped, Targets()); len(got) != 0 {
		t.Errorf("Claude Code's own entry runs it, but it is ended: %v", names(got))
	}
	write(t, filepath.Join(h, ".claude.json"), `{}`)
	if got := unused(dropped, Targets()); len(got) != 1 {
		t.Errorf("no agent runs it, but it isn't ended: %v", names(got))
	}

	// taken out of the library while on an agent
	ok(t)(ServerAgents("tavily", []string{"codex"}))
	dropped = nil
	ok(t)(RemoveServer("tavily"))
	if got := unused(dropped, Targets()); len(got) != 1 {
		t.Errorf("removed: %v, ended %v", names(dropped), names(got))
	}
}

// launchedBy reads the processes a server's command line starts, from the
// lines of #3885's Windows machine and their macOS and Linux forms.
func TestLaunchedBy(t *testing.T) {
	tavily := launchedBy(&Server{Command: "npx", Args: []string{"-y", "tavily-mcp"}})
	for line, want := range map[string]bool{
		`C:\WINDOWS\system32\cmd.exe /d /s /c "npx -y tavily-mcp"`:                                                   true,
		`"C:\Program Files\nodejs\node.exe" "C:\Program Files\nodejs\node_modules\npm\bin\npx-cli.js" -y tavily-mcp`: true,
		`node /usr/local/lib/node_modules/npm/bin/npx-cli.js -y tavily-mcp`:                                          true,
		`npm exec tavily-mcp`: false, // what npx runs is under the npx it is ended with
		`node C:\Users\u\AppData\Local\npm-cache\_npx\1\node_modules\tavily-mcp\build\index.js`: false,
		`cmd.exe /d /s /c "npx -y tavily-mcp-two"`:                                              false,
		`bunx -y tavily-mcp`:      false,
		`npx -y other tavily-mcp`: false,
		`tavily-mcp`:              false,
	} {
		if got := tavily(line); got != want {
			t.Errorf("%s: %v, want %v", line, got, want)
		}
	}
	bin := launchedBy(&Server{Command: `C:\tools\firecrawl-mcp.cmd`})
	if !bin(`C:\WINDOWS\system32\cmd.exe /d /s /c "C:\tools\firecrawl-mcp.cmd"`) || bin(`firecrawl-mcp-x`) {
		t.Error("a server with no arguments is told by its program")
	}
	// an interpreter with nothing after it is anything it runs
	for _, s := range []*Server{{Command: "node"}, {Command: "npx"}, {URL: "https://x", Command: "npx", Args: []string{"x"}}, {}} {
		if launchKey(s) != "" || launchedBy(s)(`node index.js`) || launchedBy(s)(`node`) {
			t.Errorf("%+v picks", s)
		}
	}
}

// What the tests below have running, this test binary again: a server's
// process, there until its stdin closes, or, with a command line in
// MAGPIE_FAKE_AGENT, the program that started that one, as an agent does.
func TestFakeReaped(t *testing.T) {
	if os.Getenv("MAGPIE_FAKE_REAPED") == "" {
		t.Skip("run by the tests of the processes ended")
	}
	if line := os.Getenv("MAGPIE_FAKE_AGENT"); line != "" {
		os.Unsetenv("MAGPIE_FAKE_AGENT")
		var argv []string
		if err := json.Unmarshal([]byte(line), &argv); err != nil {
			t.Fatal(err)
		}
		cmd := proc.Command(argv[0], argv[1:]...)
		cmd.Stdin, cmd.Stdout = os.Stdin, os.Stdout
		cmd.Run()
		os.Exit(0)
	}
	fmt.Println("up")
	io.Copy(io.Discard, os.Stdin)
	os.Exit(0)
}

// reaping is a sandbox where processes are really ended, and a server whose
// command line only this test's own processes have.
func reaping(t *testing.T) (string, Server) {
	t.Helper()
	ps, _ := exec.LookPath("ps") // what a Mac's processes are read with
	h := hubSandbox(t)
	if runtime.GOOS != "windows" && ps != "" {
		if err := os.Symlink(ps, filepath.Join(h, "bin", "ps")); err != nil {
			t.Fatal(err)
		}
	}
	was := ending
	ending = endDropped
	t.Cleanup(func() { ending = was })
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return h, Server{Name: "notes", Transport: "stdio", Command: self,
		Args: []string{"-test.run=^TestFakeReaped$", fmt.Sprintf("reaped-%d-%d", os.Getpid(), time.Now().UnixNano())}}
}

// runBy has a program called by run s; ended says whether that process of s
// is gone within d.
func runBy(t *testing.T, by string, s Server) (ended func(d time.Duration) bool) {
	t.Helper()
	line, err := json.Marshal(append([]string{s.Command}, s.Args...))
	if err != nil {
		t.Fatal(err)
	}
	cmd := proc.Command(s.Command, "-test.run=^TestFakeReaped$")
	cmd.Args[0] = by
	cmd.Env = append(os.Environ(), "MAGPIE_FAKE_REAPED=1", "MAGPIE_FAKE_AGENT="+string(line))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewReader(out)
	up, _ := lines.ReadString('\n')
	gone := make(chan struct{})
	go func() {
		io.Copy(io.Discard, lines)
		cmd.Wait()
		close(gone)
	}()
	t.Cleanup(func() {
		in.Close()
		<-gone
	})
	if up != "up\n" {
		t.Fatalf("%s's server never ran: %q", by, up)
	}
	return func(d time.Duration) bool {
		select {
		case <-gone:
			return true
		case <-time.After(d):
			return false
		}
	}
}

// A server on for an agent is in use by the sessions it has open, however
// new ones are given it. Turning the router on takes the server's entry out of
// every config, and turning it off for one agent leaves it on for another
// through the router: neither ends a process of it.
func TestServerOnForAnAgentKeepsRunning(t *testing.T) {
	t.Run("the router turned on", func(t *testing.T) {
		_, notes := reaping(t)
		notes.Agents = []string{"codex"}
		ok(t)(SaveServer("", notes))
		ended := runBy(t, "codex", notes)
		ok(t)(SetMCPHub(true))
		if ended(time.Second) {
			t.Error("the server of a session Codex has open was ended")
		}
	})
	t.Run("turned off for another agent", func(t *testing.T) {
		h, notes := reaping(t)
		desktop, _ := desktopFiles(t, h) // it takes no router
		write(t, desktop, `{}`)
		notes.Agents = []string{"claude-desktop", "codex"}
		ok(t)(SaveServer("", notes))
		ended := runBy(t, "codex", notes)
		ok(t)(SetMCPHub(true))
		ok(t)(ServerAgents("notes", []string{"codex"}))
		if ended(time.Second) {
			t.Error("turning it off for Claude Desktop ended Codex's")
		}
	})
	t.Run("turned off for another agent, with Codex on magpie", func(t *testing.T) {
		_, notes := reaping(t)
		resetRuns(t)
		was := runWired
		runOn, runWired = true, func(*agent.Agent) bool { return true }
		t.Cleanup(func() { resyncs.Wait(); runOn, runWired = false, was })
		notes.Agents = []string{"claude", "codex"}
		ok(t)(SaveServer("", notes)) // Codex's entry is the gateway's address
		ended := runBy(t, "codex", notes)
		ok(t)(ServerAgents("notes", []string{"codex"}))
		if ended(time.Second) {
			t.Error("turning it off for Claude Code ended Codex's")
		}
	})
	// an agent's own entry may run another command line than the library
	// has: node on the package's program for npx (npxDirect)
	t.Run("by another command line, or name", func(t *testing.T) {
		sandbox(t)
		ok(t)(SaveServer("", Server{Name: "acme", Transport: "stdio", Command: "npx", Args: []string{"-y", "@acme/mcp"}, Agents: []string{"codex"}}))
		ok(t)(SetMCPHub(true))
		dropped := []*Server{
			{Name: "acme", Command: "node", Args: []string{"/magpie/mcp-npm/1/node_modules/@acme/mcp/cli.js"}},
			{Name: "mine", Command: "npx", Args: []string{"-y", "@acme/mcp"}},
		}
		if got := toEnd(dropped); len(got) != 0 {
			t.Errorf("Codex has it through the router, but %d are ended: %v", len(got), got[0])
		}
		ok(t)(ServerAgents("acme", nil))
		if got := toEnd(dropped); len(got) != 2 {
			t.Errorf("no agent has it, but %d are ended, want 2", len(got))
		}
	})
}

// Serena is started with each agent's own --context (forSerena): turned off
// for one, no other runs that line, though the server is on for another.
func TestServerOffForTheOnlyAgentWithItsLine(t *testing.T) {
	sandbox(t)
	var dropped []*Server
	was := ending
	ending = func(d []*Server) { dropped = append(dropped, d...) }
	t.Cleanup(func() { ending = was })
	ok(t)(SaveServer("", Server{Name: "serena", Transport: "stdio", Command: "serena", Args: []string{"start-mcp-server", "--context", "codex"}, Agents: []string{"claude", "codex"}}))
	ok(t)(ServerAgents("serena", []string{"claude"}))
	if got := toEnd(dropped); len(got) != 1 || !launchedBy(got[0])("serena start-mcp-server --context codex") {
		t.Errorf("Codex's own Serena isn't ended: %v", got)
	}
}

// An agent's config that can't be read may run the server: nothing is ended.
func TestNoServerEndedWhileAConfigCannotBeRead(t *testing.T) {
	h := sandbox(t)
	dropped := []*Server{{Name: "notes", Command: "notes-mcp", Args: []string{"--stdio"}}}
	write(t, filepath.Join(h, ".claude.json"), `{"mcpServers": {"notes": {"command": "notes-mcp",`)
	if got := toEnd(dropped); len(got) != 0 {
		t.Error("Claude Code's config can't be read, but the server is ended")
	}
	write(t, filepath.Join(h, ".claude.json"), `{}`)
	if got := toEnd(dropped); len(got) != 1 {
		t.Error("no agent's config has it, but it isn't ended")
	}
}

// Off for every agent, a server's processes end in the agents that keep them
// until they restart (#3885), Claude Code as the Claude app has it, at a path
// with a space in it, included. The same command line run by anything else is
// not theirs.
func TestServerOffEndsOnlyWhatAgentsRun(t *testing.T) {
	_, notes := reaping(t)
	notes.Agents = []string{"claude", "codex"}
	ok(t)(SaveServer("", notes))
	want := map[string]bool{
		"codex": true,
		"/Applications/Codex.app/Contents/Resources/codex": true,
		"claude": true,
		"/Users/u/Library/Application Support/Claude/claude-code/2.1.9/claude.app/Contents/MacOS/claude": true,
		"-zsh": false, // the user, in a terminal
		"/Applications/MegaPie.app/Contents/MacOS/megapie": false, // the router, which ends its own
	}
	ended := map[string]func(time.Duration) bool{}
	for by := range want {
		ended[by] = runBy(t, by, notes)
	}
	ok(t)(ServerAgents("notes", nil))
	for by, ends := range want {
		if ends && !ended[by](20*time.Second) {
			t.Errorf("run by %s, it is still running", by)
		} else if !ends && ended[by](time.Second) {
			t.Errorf("run by %s, it was ended", by)
		}
	}
}
