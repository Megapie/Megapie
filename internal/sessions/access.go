package sessions

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync/atomic"

	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/settings"
)

// ErrNotRead: the session's agent is one magpie may not read.
var ErrNotRead = errors.New("MegaPie is not allowed to read this agent's sessions")

// Reads controls transcript access. Usage readers only extract call metadata.
func Reads(agent string) bool {
	return false
}

// Legacy settings and cached listings never enable agent history.
var readsNone = &settings.SessionReads{Asked: true}

var OwnOff atomic.Pointer[func() bool]

// ownOff is whether OwnOff is set and says so.
func ownOff() bool {
	f := OwnOff.Load()
	return f != nil && (*f)()
}

func currentReads() *settings.SessionReads { return readsNone }

// allowed is fs without the files of agents magpie may not read.
func allowed(fs []file) []file {
	r := currentReads()
	k := slices.IndexFunc(fs, func(f file) bool { return !r.Reads(f.agent) })
	if k < 0 {
		return fs
	}
	out := slices.Clone(fs[:k])
	for _, f := range fs[k+1:] {
		if r.Reads(f.agent) {
			out = append(out, f)
		}
	}
	return out
}

// Unread are the agents with a session store on this computer (Found) magpie
// may not read.
func Unread() []string {
	return slices.DeleteFunc(Found(), Reads)
}

// Found is the agents with a session store on this computer, by a look at
// their folders only (nothing in them is read): those the consent lists.
func Found() []string {
	// gateway mode reads none of them, so it asks about none (OwnOff)
	if ownOff() {
		return nil
	}
	exists := func(p string) bool {
		if p == "" {
			return false
		}
		_, err := os.Stat(p)
		return err == nil
	}
	var out []string
	add := func(agent string, paths ...string) {
		for _, p := range paths {
			if exists(p) {
				out = append(out, agent)
				return
			}
		}
	}
	var claude []string
	for _, d := range ClaudeDirs() {
		claude = append(claude, filepath.Join(d, "projects"))
	}
	orcaCodex, orcaClaude := orcaFolders()
	add("claude", append(claude, orcaClaude...)...)
	var desktop []string
	for _, d := range callDesktopDirs() {
		desktop = append(desktop, filepath.Join(d, "local-agent-mode-sessions"), filepath.Join(d, "claude-code-sessions"))
	}
	add("claude-desktop", desktop...)
	var codex []string
	for _, h := range CodexDirs() {
		codex = append(codex, filepath.Join(h, "sessions"), filepath.Join(h, "archived_sessions"))
	}
	add("codex", append(codex, orcaCodex...)...)
	add("opencode", OpenCodeDir())
	add("pi", PiDir())
	add("raft", filepath.Join(SlockDir(), "agents"))
	cindy := cindySessionDirs()
	for _, d := range cindySessionDirs() {
		cindy = append(cindy, cindyRunsDir(d))
	}
	for _, h := range cindyCodexDirs() {
		cindy = append(cindy, filepath.Join(h, "sessions"), filepath.Join(h, "archived_sessions"))
	}
	for _, d := range cindyAgyDirs() {
		cindy = append(cindy, filepath.Join(d, "brain"))
	}
	add("cindy", cindy...)
	add("stepcode", filepath.Join(StepCodeDir(), "sessions"), stepcodeSessionDir())
	add("zcode", zcodeDB())
	add("dsh", filepath.Join(DshDir(), "sessions"))
	add("cline", ClineSessionDir())
	add("qoder", filepath.Join(QoderDir("qoder"), "projects"))
	add("qoder-cn", filepath.Join(QoderDir("qoder-cn"), "projects"))
	add("grok", filepath.Join(GrokDir(), "sessions"))
	add("workbuddy", filepath.Join(WorkBuddyDir(), "projects"))
	add("workbuddy-ai", filepath.Join(WorkBuddyAIDir(), "projects"))
	add("codebuddy", filepath.Join(CodeBuddyDir(), "projects"))
	add("omp", filepath.Join(OmpDir(), "sessions"))
	add("droid", filepath.Join(FactoryDir(), "sessions"))
	add("cursor", filepath.Join(CursorDir(), "chats"), filepath.Join(cursorDataDir(), "projects"), cursorEditorDB())
	add("hermes", HermesDirs()...)
	add("alma", almaDB())
	add("openmausbot", ombDB())
	add("catpaw", catpawDB())
	add("dim", dimDB())
	add("liveagent", liveagentSessions())
	add("kirocrew", kiroCrewSessions())
	add("minimax-code", minimaxSessions())
	kimi := []string{kimiSessions()}
	for _, sh := range kimiWorkShares() {
		kimi = append(kimi, filepath.Join(kimiWorkRuntime(sh), "home", "sessions"))
	}
	add("kimi", kimi...)
	var agy []string
	for _, d := range agyDataDirs() {
		agy = append(agy, filepath.Join(d, "brain"))
	}
	add("agy", agy...)
	add("antigravity", antigravityConversations(), filepath.Join(AntigravityInsidersDir(), "conversations"))
	add("gemini", geminiTmpDir())
	var devin []string
	for _, d := range DevinCLIDirs() {
		devin = append(devin, filepath.Join(d, "sessions.db"), filepath.Join(d, "sessions"))
	}
	add("devin", devin...)
	return out
}

// geminiTmpDir is where Gemini CLI keeps its chats.
func geminiTmpDir() string {
	home, _ := os.UserHomeDir()
	if custom := appdir.Getenv("GEMINI_CLI_HOME"); custom != "" {
		home = custom
	}
	return filepath.Join(home, ".gemini", "tmp")
}
