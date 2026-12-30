package agent

import (
	"net"
	"os"
	"path/filepath"
	"strings"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/gateway"
)

// place is where an agent lives: its home as magpie opens it, how a path
// there is spelt in the agent's own config, and the gateway as it reaches
// it. here(home) is this machine's.
type place struct {
	home  string
	id    string              // the agent's id when not its own: its stash keys go under it
	spell func(string) string // a path under home as the agent names it; nil: as is
	sys   func(string) string // a path of the agent's system (/etc/…) as magpie opens it; nil: as is
	base  func() string       // the gateway's URL from the agent; nil: gateway.URL
	// version is the agent's CLI's there; "" when not known (one on this
	// machine is asked itself)
	version string
	// dir is the agent's config folder when magpie keeps one of its own
	// for it (claude-megapie's launch file, claude_launch.go); "": its own
	dir string
	// gen: a place made for a headless generation (gen.go), whose files
	// go to another computer
	gen bool
	// held is what the change going on there does to the stash, kept until
	// its file is written (once); nil with none
	held *heldStash
	// drafts are the files that change is made in, their text in memory
	// (edit.Once) to their path
	drafts map[string]string
}

func here(home string) place { return place{home: home} }

// join is filepath.Join(home, elem...).
func (p place) join(elem ...string) string {
	return filepath.Join(append([]string{p.home}, elem...)...)
}

// getenv is this machine's variable for this machine's agent; "" for one
// on another computer (gen.go).
func (p place) getenv(k string) string {
	if p.spell != nil {
		return ""
	}
	return appdir.Getenv(k)
}

// codexHome is Codex's folder at the place: $CODEX_HOME on this machine
// (appdir.CodexHome), ~/.codex on another computer.
func (p place) codexHome() string {
	if p.spell != nil {
		return p.join(".codex")
	}
	return appdir.CodexHomeIn(p.home)
}

// claudeDir is Claude Code's folder at the place: $CLAUDE_CONFIG_DIR on
// this machine (appdir.ClaudeDir), ~/.claude on another computer.
func (p place) claudeDir() string {
	if p.dir != "" {
		return p.dir
	}
	if p.spell != nil {
		return p.join(".claude")
	}
	return appdir.ClaudeDirIn(p.home)
}

// hermesHome is Hermes Agent's folder at the place: $HERMES_HOME, else
// %LOCALAPPDATA%\hermes on Windows and ~/.hermes elsewhere, on this machine
// (appdir.HermesHome); ~/.hermes on another computer.
func (p place) hermesHome() string {
	if p.spell != nil {
		return p.join(".hermes")
	}
	return appdir.HermesHomeIn(p.home)
}

// hermesDefault is Hermes's default folder at the place, whatever
// HERMES_HOME says: the root of its profiles.
func (p place) hermesDefault() string {
	if p.spell != nil {
		return p.join(".hermes")
	}
	return appdir.HermesDefaultIn(p.home)
}

// exists is whether there is a file or folder at path, as an agent looks
// for the one it reads.
func (p place) exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// isDir is isDir at the place.
func (p place) isDir(path string) bool { return isDir(path) }

func (p place) gw() string {
	if p.base != nil {
		return p.base()
	}
	return gateway.URL()
}

func (p place) v1() string { return p.gw() + "/v1" }

// codexURL is where Codex's built-in OpenAI provider reaches magpie: with
// the local key first in the path while one is asked here (keyPathAt), as
// it sends its ChatGPT sign-in as its bearer.
func (p place) codexURL() string { return p.gw() + keyPathAt(p.gw()) + gateway.CodexPath }

// host is the gateway's host as the agent reaches it.
func (p place) host() string {
	if p.base == nil {
		return "127.0.0.1"
	}
	h, _, err := net.SplitHostPort(strings.TrimPrefix(p.base(), "http://"))
	if err != nil {
		return "127.0.0.1"
	}
	return h
}

// native is a path under home as the agent names it in its config.
func (p place) native(path string) string {
	if p.spell == nil {
		return path
	}
	return p.spell(path)
}

// key is a stash key of this machine's agent ("codex.model") as this
// place's agent's.
func (p place) key(k string) string {
	if p.id == "" {
		return k
	}
	_, rest, _ := strings.Cut(k, ".")
	return p.id + "." + rest
}

// ListsFor is whose model lists an agent's are (provider.CatalogFor): its
// own id's. A named omp profile (omp#work) shares omp's: it is another omp,
// not another agent with a catalog of its own.
func (a *Agent) ListsFor() string {
	id, _, _ := strings.Cut(a.ID, "#")
	return id
}
