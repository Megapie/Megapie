package cli

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/claudecode"
	"github.com/yetone/magpie/internal/gateway"

	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
)

const claudeCodeUsage = "usage: megapie claude-code                  which Claude Code the Claude subscription runs\n" +
	"       megapie claude-code install [--yes]  download Anthropic's own build of Claude Code for MegaPie (a server or container without one)\n" +
	"       megapie claude-code runs             list running Claude Code processes and their automatic memory limit"

// claudeCodeCmd: magpie claude-code [install [--yes]]. A Claude
// subscription is answered by Claude Code, and signed in to through it; a
// server or a container has none (Jorben on Discord), so magpie downloads
// Anthropic's build when asked, as Anthropic's installer does.
func claudeCodeCmd(args []string) error {
	if len(args) == 0 {
		return claudeCodeStatus()
	}
	switch args[0] {
	case "install":
		yes := false
		for _, a := range args[1:] {
			switch a {
			case "--yes", "-y":
				yes = true
			default:
				return fmt.Errorf("megapie claude-code install: unknown %q\n%s", a, claudeCodeUsage)
			}
		}
		return installClaudeCode(yes)
	case "runs":
		return claudeCodeRuns(args[1:])
	case "-h", "--help", "help":
		fmt.Println(claudeCodeUsage)
		return nil
	}
	return fmt.Errorf("megapie claude-code: unknown %q\n%s", args[0], claudeCodeUsage)
}

func claudeCodeRuns(args []string) error {
	switch {
	case len(args) == 1 && (args[0] == "-h" || args[0] == "--help"):
		fmt.Println(claudeCodeUsage)
		return nil
	case len(args) > 0:
		return fmt.Errorf("megapie claude-code runs takes no arguments\n%s", claudeCodeUsage)
	}
	auto, why := gateway.ClaudeMemRuns()
	if auto > 0 {
		fmt.Println(green.Render("●"), auto, "Claude Code processes may run at once", muted.Render("· "+why))
	} else {
		fmt.Println(green.Render("●"), "No process limit. The available memory is unknown.")
	}
	printClaudeRuns()
	return nil
}

// printClaudeRuns lists the Claude Code processes the running magpie has
// for Claude subscriptions (gateway.ClaudeRunsPath), and what they are:
// each conversation on a Claude account, a subagent's too, is answered by
// a real Claude Code with magpie's MCP helper beside it, kept for its next
// turn. A task manager shows them as Claude Code's version and "magpie"
// (@Candydidi3 on X asked why magpie started so many).
func printClaudeRuns() {
	base := claudeCode.gateway()
	runs, err := fetchClaudeRuns(base)
	fmt.Println()
	if err != nil {
		fmt.Println(muted.Render("  " + err.Error()))
		return
	}
	n := len(runs.Runs)
	others := max(runs.Live-n, 0)
	head := fmt.Sprintf("%d Claude Code running for Claude subscription conversations", n)
	if n == 0 {
		head = "no Claude Code running for Claude subscription conversations"
	}
	if others > 0 {
		head += fmt.Sprintf(", %d more for a test, warm-up or usage read", others)
	}
	fmt.Println(head)
	now := time.Now()
	for _, r := range runs.Runs {
		fmt.Println(claudeRunLine(r, now))
	}
	for _, l := range []string{
		"Each conversation on a Claude account (each subagent too) is answered by Claude Code, which a task",
		"manager names by its version (2.1.x), with a \"megapie claude-mcp-helper\" beside it for your agent's tools.",
		fmt.Sprintf("One whose turn is over is kept up to %s for its next (%d at most), so that turn reads the prompt", runSpan(runs.IdleFor), runs.IdleMost),
		"cache instead of writing it again. MegaPie ends each by itself; quitting MegaPie ends them all.",
	} {
		fmt.Println(muted.Render("  " + l))
	}
}

// claudeRunLine is a run's line in the list: its pid, model, what it waits
// for and since when, until when it is kept, its memory and account.
func claudeRunLine(r gateway.ClaudeRun, now time.Time) string {
	state := map[string]string{"answering": "answering", "idle": "kept for its next turn", "tools": "waiting on your agent's tools"}[r.State]
	if state == "" {
		state = r.State
	}
	line := fmt.Sprintf("  pid %-7d %-22s %s %s", r.PID, r.Model, state, runSpan(now.Sub(r.Since)))
	var tail []string
	if r.State != "answering" && !r.Ends.IsZero() && r.Ends.After(now) {
		tail = append(tail, "ends in "+runSpan(r.Ends.Sub(now)))
	}
	if r.RSS > 0 {
		tail = append(tail, bytesSize(uint64(r.RSS)))
	}
	if r.Account != "" {
		tail = append(tail, shownAccount("claude", r.Account))
	}
	if len(tail) > 0 {
		line += muted.Render(" · " + strings.Join(tail, " · "))
	}
	return line
}

// runSpan says a duration the way the run list does: 45s, 12m, 1h5m.
func runSpan(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(int(d/time.Second), 0))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	}
	h, m := int(d/time.Hour), int(d%time.Hour/time.Minute)
	if m == 0 {
		return fmt.Sprintf("%dh", h)
	}
	return fmt.Sprintf("%dh%dm", h, m)
}

func fetchClaudeRuns(base string) (gateway.ClaudeRuns, error) {
	var out gateway.ClaudeRuns
	c := gateway.SelfClient(10 * time.Second)
	res, err := c.Get(base + gateway.ClaudeRunsPath)
	if err != nil {
		return out, fmt.Errorf("no MegaPie answers at %s, so none of its Claude Code is running", base)
	}
	defer res.Body.Close()
	body, err := io.ReadAll(io.LimitReader(res.Body, 4<<20))
	switch {
	case err != nil:
		return out, fmt.Errorf("the list of Claude Code processes from %s was cut off: %v", base, err)
	case res.StatusCode == http.StatusNotFound:
		return out, fmt.Errorf("the MegaPie at %s is older than this one and doesn't list its Claude Code processes: update it", base)
	case res.StatusCode != http.StatusOK:
		return out, fmt.Errorf("the MegaPie at %s answered %s: %s", base, res.Status, strings.TrimSpace(string(body)))
	}
	if json.Unmarshal(body, &out) != nil || out.Object != "claude-runs" {
		return out, fmt.Errorf("what %s answered is not a list of Claude Code processes: is it MegaPie?", base)
	}
	return out, nil
}

// claudeCode is what the command reads of the machine; tests stand in for it.
var claudeCode = struct {
	own        func() string
	runs       func() string // the one the Claude subscription's runs start
	downloaded func() (string, string)
	latest     func(context.Context) (claudecode.Release, error)
	install    func(context.Context, claudecode.Release, func(int64)) (string, error)
	gateway    func() string // the running magpie's gateway, asked for its runs
}{
	own:        claudecode.Own,
	runs:       claudecode.ForRuns,
	downloaded: claudecode.Downloaded,
	latest:     claudecode.Latest,
	install:    claudecode.Install,
	gateway:    gateway.URL,
}

func claudeCodeStatus() error {
	own := claudeCode.own()
	path, v := claudeCode.downloaded()
	switch {
	case own != "" && path != "" && claudeCode.runs() == path:
		// the machine's own loads no tap (claudecode.ForRuns)
		fmt.Println(green.Render("●"), "Claude Code", v, muted.Render(path), muted.Render("· downloaded by MegaPie, which the Claude subscription runs"))
		fmt.Println(muted.Render("  this machine's own (" + own + ") loads no tap for MegaPie (#9445): replies would come whole, and auto mode's review wouldn't come back"))
	case own != "":
		fmt.Println(green.Render("●"), "Claude Code", muted.Render(own), muted.Render("· this machine's own, which the Claude subscription runs"))
		if path != "" {
			fmt.Println(muted.Render("  MegaPie's download (" + v + ", " + path + ") isn't used while it is here"))
		}
	case path != "" && claudecode.DownloadOff():
		fmt.Println(amber.Render("○"), "no Claude Code of yours here: MegaPie's download ("+v+") isn't run while downloading it is off")
		fmt.Println(muted.Render("  install it with `" + claudecode.InstallCommand() + "`"))
	case path != "":
		fmt.Println(green.Render("●"), "Claude Code", v, muted.Render(path), muted.Render("· downloaded by MegaPie"))
		if held := claudecode.HeldBack(v); held != "" {
			// held back from newer releases (#9445), said so a version
			// older than Claude Code's newest isn't read as magpie not
			// keeping it current (wallance on Discord)
			fmt.Println(muted.Render("  MegaPie keeps it at " + v + ": newer releases, up to " + held + ", load no tap for MegaPie (#9445), so replies would come whole"))
		} else {
			fmt.Println(muted.Render("  MegaPie keeps it at the newest release while it runs (DISABLE_AUTOUPDATER=1 holds it)"))
		}
	case claudecode.DownloadOff():
		fmt.Println(amber.Render("○"), "no Claude Code here: a Claude subscription can't be signed in to or answered")
		fmt.Println(muted.Render("  install it with `" + claudecode.InstallCommand() + "`"))
	default:
		fmt.Println(amber.Render("○"), "no Claude Code here: a Claude subscription can't be signed in to or answered")
		fmt.Println(muted.Render("  install it (https://code.claude.com/docs), or megapie claude-code install downloads Anthropic's own build for MegaPie"))
	}
	return nil
}

func installClaudeCode(yes bool) error {
	if claudecode.DownloadOff() {
		return fmt.Errorf("%w; install Claude Code with `%s`", claudecode.ErrDownloadOff, claudecode.InstallCommand())
	}
	ctx, stop := interruptContext()
	defer stop()
	lctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	r, err := claudeCode.latest(lctx)
	cancel()
	if err != nil {
		return fmt.Errorf("asking for Claude Code's newest release: %w", err)
	}
	if path, v := claudeCode.downloaded(); v == r.Version {
		fmt.Println(green.Render("✓"), "Claude Code", v, "is downloaded already", muted.Render("("+path+")"))
		return nil
	}
	fmt.Println("Claude Code", bold.Render(r.Version), muted.Render("("+r.Platform+", "+mb(r.Size)+")"))
	fmt.Println(muted.Render("  from  " + r.URL))
	fmt.Println(muted.Render("  to    " + claudecode.Root()))
	fmt.Println(muted.Render("  Anthropic's own build, as its installer downloads it; its SHA-256 is checked against Anthropic's manifest"))
	fmt.Println(muted.Render("  it is Anthropic's software, under Anthropic's terms; MegaPie runs it for the Claude subscription only"))
	if own := claudeCode.own(); own != "" {
		fmt.Println(amber.Render("!"), "this machine has a Claude Code of its own,", own+": it is the one run while it is there, unless it loads no tap for MegaPie (#9445)")
	}
	if !yes {
		fmt.Print("Download it? [y/N] ")
		var answer string
		fmt.Scanln(&answer)
		if a := strings.ToLower(strings.TrimSpace(answer)); a != "y" && a != "yes" {
			return fmt.Errorf("download canceled")
		}
	}
	last := time.Time{}
	tty := isTerminal(os.Stdout)
	path, err := claudeCode.install(ctx, r, func(done int64) {
		if !tty || time.Since(last) < 200*time.Millisecond && done < r.Size {
			return
		}
		last = time.Now()
		io.WriteString(os.Stdout, "\r  "+mb(done)+" of "+mb(r.Size))
	})
	if tty {
		fmt.Println()
	}
	if err != nil {
		return fmt.Errorf("downloading Claude Code %s: %w", r.Version, err)
	}
	if got := filepath.Base(filepath.Dir(path)); got != r.Version {
		// it doesn't load magpie's tap, so its replies would come whole
		// (claudecode's preload.go): the release before it is kept
		fmt.Println(amber.Render("!"), "Claude Code", r.Version, "doesn't load MegaPie's tap, so its replies would come whole and safeguards wouldn't be set (#9445): kept", got, "in its place")
		r.Version = got
	}
	fmt.Println(green.Render("✓"), "Claude Code", r.Version, "downloaded and checked", muted.Render("("+path+")"))
	fmt.Println(muted.Render("  add a Claude account: megapie accounts add claude"))
	return nil
}

func mb(n int64) string { return fmt.Sprintf("%.0f MB", float64(n)/(1<<20)) }

func isTerminal(f *os.File) bool {
	st, err := f.Stat()
	return err == nil && st.Mode()&os.ModeCharDevice != 0
}
