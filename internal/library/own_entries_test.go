package library

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/pelletier/go-toml/v2"
	"github.com/tidwall/jsonc"
	"gopkg.in/yaml.v3"

	"github.com/yetone/magpie/internal/gateway"
)

// ownGitHubs are agents with a server of the user's own called github: the
// files they read, by their paths in the home folder.
var ownGitHubs = []struct {
	name   string
	agents []string
	files  map[string]string
}{
	{"Claude Code and Codex", []string{"claude", "codex"}, map[string]string{
		".claude.json": `{"numStartups": 3, "mcpServers": {"github": {"type": "stdio", "command": "own", "args": ["--token-file", "/me/t"], "env": {"MINE": "1"}, "timeout": 30}, "mine": {"command": "x"}}}`,
		".codex/config.toml": `model = "gpt"

[mcp_servers.github]
command = "own"
args = ["--token-file", "/me/t"]
startup_timeout_sec = 20

[mcp_servers.github.tools.search]
approval_mode = "approve"

[mcp_servers.mine]
command = "x"
`,
	}},
	{"Goose and OpenCode", []string{"goose", "opencode"}, map[string]string{
		".config/goose/config.yaml":      "GOOSE_MODEL: x\nextensions:\n  github:\n    enabled: false\n    type: stdio\n    name: github\n    cmd: own\n    args: [--token-file, /me/t]\n    timeout: 30\n",
		".config/opencode/opencode.json": `{"model": "x", "mcp": {"github": {"type": "local", "command": ["own", "--token-file", "/me/t"], "enabled": false}}}`,
	}},
	{"Antigravity and agy, which read one file", []string{"agy", "antigravity"}, map[string]string{
		".gemini/config/mcp_config.json": `{"mcpServers": {"github": {"command": "own", "args": ["--token-file", "/me/t"], "disabled": true}}}`,
	}},
}

// saysIn is what the agent's file at p says, whatever the order it says it in.
func saysIn(t *testing.T, p string) any {
	t.Helper()
	b := []byte(read(t, p))
	var v any
	var err error
	switch filepath.Ext(p) {
	case ".toml":
		err = toml.Unmarshal(b, &v)
	case ".yaml", ".yml":
		err = yaml.Unmarshal(b, &v)
	default:
		err = json.Unmarshal(jsonc.ToJSON(b), &v)
	}
	if err != nil {
		t.Fatalf("%s: %v\n%s", p, err, b)
	}
	return v
}

// An agent has a server of its own by the name of one the Library gives it.
// The Library's takes its place, which is said, and once it is gone from the
// agent, whichever way, the agent's files say what they said before.
func TestAgentsOwnServerComesBack(t *testing.T) {
	gone := map[string]func(t *testing.T){
		"turned off":      func(t *testing.T) { ok(t)(ServerAgents("github", []string{})) },
		"removed":         func(t *testing.T) { ok(t)(RemoveServer("github")) },
		"section closed":  func(t *testing.T) { sectionsOff(t, "mcp") },
		"router switched": func(t *testing.T) { ok(t)(SetMCPHub(!hubOn())); ok(t)(ServerAgents("github", []string{})) },
		"changed": func(t *testing.T) {
			ok(t)(SaveServer("github", Server{Name: "github", Transport: "stdio", Command: "gh-mcp-2", Agents: serverNamed(t, "github").Agents}))
			ok(t)(ServerAgents("github", []string{}))
		},
		"renamed": func(t *testing.T) {
			ok(t)(SaveServer("github", Server{Name: "gh", Transport: "stdio", Command: "gh-mcp"}))
		},
	}
	for _, own := range ownGitHubs {
		for way, leave := range gone {
			for _, hub := range []bool{false, true} {
				t.Run(own.name+", "+map[bool]string{false: "", true: "through the router, "}[hub]+way, func(t *testing.T) {
					h, _ := antigravity(t)
					t.Cleanup(hubStopAll)
					write(t, filepath.Join(h, ".gemini/antigravity/agyhub_summaries_proto.pb"), "x")
					was := map[string]any{}
					for f, text := range own.files {
						write(t, filepath.Join(h, f), text)
						was[f] = saysIn(t, filepath.Join(h, f))
					}
					ok(t)(SetMCPHub(hub))
					r := ok(t)(SaveServer("", Server{Name: "github", Transport: "stdio", Command: "gh-mcp", Agents: own.agents}))
					if len(r.Replaced["github"]) == 0 || slices.ContainsFunc(r.Replaced["github"], func(id string) bool { return !slices.Contains(own.agents, id) }) {
						t.Errorf("it says their own gave way in %v", r.Replaced)
					}
					ok(t)(Sync())
					for f := range own.files {
						if text := read(t, filepath.Join(h, f)); strings.Contains(text, "own") {
							t.Errorf("while the Library's is on, %s reads\n%s", f, text)
						}
					}
					leave(t)
					for f := range own.files {
						if got := saysIn(t, filepath.Join(h, f)); !reflect.DeepEqual(got, was[f]) {
							t.Errorf("%s says\n%v\nwant\n%v\nin\n%s", f, got, was[f], read(t, filepath.Join(h, f)))
						}
					}
				})
			}
		}
	}
}

// Claude Desktop reads one file signed in to Anthropic and another on a
// gateway: its own server goes back into the one that had it.
func TestDesktopsOwnServerComesBack(t *testing.T) {
	for _, had := range []string{`{}`, `{"mcpServers": {"github": {"command": "own-signed-in"}}}`} {
		h := sandbox(t)
		p, p3 := desktopFiles(t, h)
		write(t, p, had)
		write(t, p3, `{"mcpServers": {"github": {"command": "own"}}}`)
		was := desktopServers(t, p)["github"]["command"]
		r := ok(t)(SaveServer("", Server{Name: "github", Transport: "stdio", Command: "gh-mcp", Agents: []string{"claude-desktop"}}))
		if !slices.Equal(r.Replaced["github"], []string{"claude-desktop"}) {
			t.Errorf("it says their own gave way in %v", r.Replaced)
		}
		ok(t)(ServerAgents("github", []string{}))
		if got := desktopServers(t, p)["github"]["command"]; got != was {
			t.Errorf("signed in it has %v, want %v", got, was)
		}
		if got := desktopServers(t, p3)["github"]["command"]; got != "own" {
			t.Errorf("on a gateway it has %v", got)
		}
	}
}

// One of their own that an agent is given while the router has the Library's
// is the one that comes back, whether MegaPie has seen it by then or not.
func TestAgentsNewerOwnServerComesBack(t *testing.T) {
	for _, seen := range []bool{true, false} {
		h := hubSandbox(t)
		claude := filepath.Join(h, ".claude.json")
		write(t, claude, `{"mcpServers": {"github": {"command": "own"}}}`)
		ok(t)(SetMCPHub(true))
		ok(t)(SaveServer("", Server{Name: "github", Transport: "stdio", Command: "gh-mcp", Agents: []string{"claude"}}))
		write(t, claude, strings.Replace(read(t, claude), `"mcpServers": {`, `"mcpServers": {"github": {"command": "newer"}, `, 1))
		if seen {
			if r := ok(t)(Sync()); !slices.Equal(r.Replaced["github"], []string{"claude"}) {
				t.Errorf("it says their own gave way in %v", r.Replaced)
			}
		}
		ok(t)(ServerAgents("github", []string{}))
		if got := servers(t, claude, "mcpServers"); len(got) != 1 || got["github"].(map[string]any)["command"] != "newer" {
			t.Errorf("seen %v: Claude Code has %v", seen, got)
		}
	}
}

// DeepSeek Harness's own is a row the user added to one profile's list, with
// a value it works out itself; it is no insert of MegaPie's once it is back.
func TestDshOwnServerComesBack(t *testing.T) {
	h := sandbox(t)
	web, tui := filepath.Join(h, ".dsh/profiles/web/cordis.patch.yml"), filepath.Join(h, ".dsh/profiles/tui/cordis.patch.yml")
	write(t, web, "[]\n")
	write(t, tui, "- insert:\n    - id: mcp-github\n      name: '@deepseek-ai/dsh-mcp-client'\n      config:\n        serverName: github\n        transport: stdio\n        command: own\n        cwd: !!js process.cwd()\n")
	r := ok(t)(SaveServer("", Server{Name: "github", Transport: "stdio", Command: "gh-mcp", Agents: []string{"dsh"}}))
	if !slices.Equal(r.Replaced["github"], []string{"dsh"}) {
		t.Errorf("it says their own gave way in %v", r.Replaced)
	}
	ok(t)(ServerAgents("github", []string{}))
	if got := read(t, web); got != "[]\n" {
		t.Errorf("web's list:\n%s", got)
	}
	if got := read(t, tui); strings.Contains(got, "MegaPie") || !strings.Contains(got, "id: mcp-github") ||
		!strings.Contains(got, `command: "own"`) || !strings.Contains(got, `cwd: !!js "process.cwd()"`) {
		t.Errorf("tui's list:\n%s", got)
	}
}

// A server that is the Library's very one is the Library's from then on, and
// so is one as MegaPie gives it, left by a MegaPie whose Library is gone:
// nothing is said, and it goes with the Library's.
func TestAgentsServerThatIsTheLibrarys(t *testing.T) {
	serena := []string{"--from", "git+https://github.com/oraios/serena", "serena", "start-mcp-server"}
	for _, tc := range []struct {
		what  string
		s     Server
		entry string // Claude Code's, "" for the one MegaPie gives it
	}{
		{"by its command", Server{Transport: "stdio", Command: "gh-mcp", Args: []string{"~/notes"}}, `{"command": "gh-mcp", "args": ["~/notes"]}`},
		{"by its command, as MegaPie gives it", Server{Transport: "stdio", Command: "gh-mcp", Args: []string{"~/notes"}}, ""},
		{"told which agent it is for", Server{Transport: "stdio", Command: "uvx", Args: serena}, ""},
		{"at its address", Server{Transport: "http", URL: "https://example.com/mcp", Headers: map[string]string{"Authorization": "Bearer x"}}, ""},
		{"run by MegaPie", Server{Transport: "stdio", Command: "gh-mcp"}, `{"type": "http", "url": "` + gateway.URL() + `/mcp/run/github"}`},
		{"signed in to by MegaPie", Server{Transport: "http", URL: "https://example.com/mcp"}, `{"type": "http", "url": "` + gateway.URL() + `/mcp/github"}`},
	} {
		for _, hub := range []bool{false, true} {
			h := hubSandbox(t)
			claude := filepath.Join(h, ".claude.json")
			tc.s.Name, tc.s.Agents = "github", []string{"claude"}
			if tc.entry == "" {
				write(t, claude, `{"mcpServers": {"mine": {"command": "x"}}}`)
				ok(t)(SaveServer("", tc.s))
				if err := os.Remove(path()); err != nil {
					t.Fatal(err)
				}
			} else {
				write(t, claude, `{"mcpServers": {"github": `+tc.entry+`, "mine": {"command": "x"}}}`)
			}
			if got := servers(t, claude, "mcpServers"); len(got) != 2 {
				t.Fatalf("%s: Claude Code starts with %v", tc.what, got)
			}
			ok(t)(SetMCPHub(hub))
			r := ok(t)(SaveServer("", tc.s))
			if len(r.Replaced) > 0 {
				t.Errorf("%s, router %v: it says their own gave way in %v", tc.what, hub, r.Replaced)
			}
			ok(t)(ServerAgents("github", []string{}))
			if got := servers(t, claude, "mcpServers"); len(got) != 1 || got["mine"] == nil {
				t.Errorf("%s, router %v: Claude Code has %v", tc.what, hub, got)
			}
		}
	}
}

// cc-haha and Claude Code read one file, and only Claude Code's Serena is told
// which agent it is for: what MegaPie wrote there for the one is no server of
// the other's own, to have back in its place.
func TestTwinsOwnServerComesBack(t *testing.T) {
	h := sandbox(t)
	claude := filepath.Join(h, ".claude.json")
	write(t, claude, `{"mcpServers": {"serena": {"command": "own"}}}`)
	write(t, filepath.Join(h, ".claude/cc-haha/providers.json"), `{"schemaVersion": 11, "activeId": null, "providers": []}`)
	r := ok(t)(SaveServer("", Server{Name: "serena", Transport: "stdio", Command: "uvx", Args: []string{"--from", "git+https://github.com/oraios/serena", "serena", "start-mcp-server"}, Agents: []string{"cc-haha", "claude"}}))
	if len(r.Replaced["serena"]) != 1 {
		t.Errorf("it says their own gave way in %v", r.Replaced)
	}
	ok(t)(ServerAgents("serena", []string{}))
	if got := servers(t, claude, "mcpServers"); len(got) != 1 || got["serena"].(map[string]any)["command"] != "own" {
		t.Errorf("they have %v", got)
	}
}

// Updating every plugin says it too, when one of them brings the server.
func TestAgentsOwnServerGivesWayToAPluginsUpdate(t *testing.T) {
	h := sandbox(t)
	pluginAgents(t, h)
	src := filepath.Join(t.TempDir(), "acme")
	writePlugin(t, src)
	ok(t)(InstallPlugins(src, nil, []string{"codex"}))
	codex := filepath.Join(h, ".codex/config.toml")
	write(t, codex, read(t, codex)+"\n[mcp_servers.github]\ncommand = \"own\"\n")
	write(t, filepath.Join(src, ".mcp.json"), `{"mcpServers":{"github":{"command":"gh-mcp"}}}`)
	if r := ok(t)(UpdatePlugins(nil)); !slices.Equal(r.Replaced["github"], []string{"codex"}) {
		t.Errorf("it says their own gave way in %v", r.Replaced)
	}
	ok(t)(RemovePlugin("acme-kit"))
	if got := read(t, codex); !strings.Contains(got, `"own"`) || strings.Contains(got, "gh-mcp") {
		t.Errorf("Codex has\n%s", got)
	}
}

// A file that can't be written for a while, as the Library's server comes,
// changes or goes, has the agent's own once it can.
func TestAgentsOwnServerComesBackLater(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a folder's mode keeps no file from being written there")
	}
	give := func(old, command string) (*Result, error) {
		return SaveServer(old, Server{Name: "github", Transport: "stdio", Command: command, Agents: []string{"codex"}})
	}
	for what, change := range map[string]func() (*Result, error){
		"comes":   func() (*Result, error) { return give("", "gh-mcp") },
		"changes": func() (*Result, error) { return give("github", "gh-mcp-2") },
		"goes":    func() (*Result, error) { return ServerAgents("github", []string{}) },
	} {
		t.Run(what, func(t *testing.T) {
			h := sandbox(t)
			codex := filepath.Join(h, ".codex", "config.toml")
			write(t, codex, "[mcp_servers.github]\ncommand = \"own\"\n")
			was := saysIn(t, codex)
			if what != "comes" {
				ok(t)(give("", "gh-mcp"))
			}
			if err := os.Chmod(filepath.Dir(codex), 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(filepath.Dir(codex), 0o755) })
			r, err := change()
			if err != nil {
				t.Fatal(err)
			}
			if len(Failed(r.Problems)) == 0 || len(r.Replaced) > 0 {
				t.Errorf("it says %v, and their own gave way in %v", r.Problems, r.Replaced)
			}
			if err := os.Chmod(filepath.Dir(codex), 0o755); err != nil {
				t.Fatal(err)
			}
			r = ok(t)(ServerAgents("github", []string{}))
			if len(r.Replaced) > 0 {
				t.Errorf("it says their own gave way in %v", r.Replaced)
			}
			if got := saysIn(t, codex); !reflect.DeepEqual(got, was) {
				t.Errorf("Codex has\n%s", read(t, codex))
			}
		})
	}
}

// PI-Desktop's own can't go back while a file of its name is another
// server's. That is said, and it is back once the file is out of the way,
// with nothing of the Library's in PI-Desktop any more.
func TestAgentsOwnServerComesBackOnceItCan(t *testing.T) {
	h := sandbox(t)
	piDesktopHere(t, h)
	dir := filepath.Join(h, ".agents", "servers")
	own, inWay := filepath.Join(dir, "mine.json"), filepath.Join(dir, "github.json")
	write(t, own, `{"id": "github", "label": "Mine", "transport": "stdio", "command": "own"}`)
	ok(t)(SaveServer("", Server{Name: "github", Transport: "stdio", Command: "gh-mcp", Agents: []string{"pi-desktop"}}))
	write(t, inWay, `{"id": "other", "label": "Other", "transport": "stdio", "command": "x"}`)
	r, err := ServerAgents("github", []string{})
	if err != nil {
		t.Fatal(err)
	}
	if len(Failed(r.Problems)) == 0 {
		t.Error("nothing is said")
	}
	if got := read(t, inWay); !strings.Contains(got, `"other"`) {
		t.Errorf("the other server's file reads\n%s", got)
	}
	if err := os.Remove(inWay); err != nil {
		t.Fatal(err)
	}
	ok(t)(Sync())
	if m := readPIDesktopServer(t, inWay); m["command"] != "own" || m["label"] != "Mine" {
		t.Errorf("PI-Desktop has %v", m)
	}
}
