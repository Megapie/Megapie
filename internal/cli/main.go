// Package cli is magpie's command line: every command, the app and the
// tray it opens (the root's main.go only calls Main).
package cli

import (
	"context"
	"errors"
	"github.com/yetone/magpie/internal/applink"
	"github.com/yetone/magpie/internal/coderun"
	"github.com/yetone/magpie/internal/oldname"
	fmt "github.com/yetone/magpie/internal/termsafe/termfmt"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/charmbracelet/lipgloss"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/applog"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/ccswitchlink"
	"github.com/yetone/magpie/internal/claudetui"
	"github.com/yetone/magpie/internal/codexrelay"
	"github.com/yetone/magpie/internal/configclean"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/mcpbridge"
	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/notices"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/proc"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/termsafe"
	"github.com/yetone/magpie/internal/tuitools"
	// the settings MCP server's tools (gateway.SettingsMCP)
	_ "github.com/yetone/magpie/internal/settingsmcp"
	"github.com/yetone/magpie/internal/shortcut"
	"github.com/yetone/magpie/internal/tuihelper"
	"github.com/yetone/magpie/internal/update"
	stats "github.com/yetone/magpie/internal/usage"
)

// version is the root main package's, set at build time
// (-ldflags "-X main.version=…") and handed over by Main.
var version = "dev"

func mainUsage() string { return usage }

func printVersion() {
	name := "MegaPie"
	if filepath.Base(os.Args[0]) == "magpie" {
		name = "magpie"
	}
	fmt.Println(name, version)
}

const usage = `MegaPie — one place to pick every agent's model

  megapie                         start the tray app and open the browser unless disabled
  megapie tray                     start in the menu bar only
  megapie panel                    open the menu bar icon's quick panel, or close it
  megapie autostart [on|off]       open MegaPie (in the menu bar) when you log in, or say whether it does
  megapie web [--addr host:port] [--lan] [--no-open] [--gateway] [--tls-cert <file> --tls-key <file>]
                                  serve the management page and gateway (no desktop needed: WSL, a server over SSH)
                                  a new key each run, signed in until the next; MAGPIE_WEB_KEY (16+ letters, digits, - . _ ~) keeps one, signed in for 400 days
                                  behind a reverse proxy, MAGPIE_WEB_URL=https://<the page there> prints the link through it
                                  --gateway: gateway mode, no Agents (on by itself with no agents here; Settings › General turns it off)
                                  --tls-cert/--tls-key: the page and the gateway over https:// to other computers
  megapie ls                       list detected agents and their settings
  megapie <agent>                  show its current settings
  megapie <agent> <model>          set an agent's model   e.g. megapie claude deepseek/deepseek-chat
  megapie <agent> <field>          show one field   e.g. megapie codex effort
  megapie <agent> <field> <value>  set another field   e.g. megapie codex effort high
  megapie <agent> disconnect       take MegaPie out and restore the agent's previous settings
  megapie codex default            let Codex choose its model without disconnecting
  megapie <agent> default          other agents disconnect if connected, otherwise reset their model
  megapie <agent> <field> default  that field back to the agent's own default
  megapie <agent> fast <provider/model> [on|off|ultra]
                                  send its requests for that model in the vendor's fast mode (ultra: Ultrafast), as the bolt in its model list does
  megapie <command> --help         what a command or an agent takes; -h or --help anywhere does nothing else

  megapie backup [--no-keys] [file]    providers, keys, settings, agent models and usage history in one file, sealed with a passphrase
  megapie restore [--no-agents] <file> put a backup in on this machine; its usage history is merged with the one here
                                                     it names the plugins that aren't here yet and asks before installing them; --plugins on restore installs them without asking, --no-plugins none
                                                     --no-usage on either: the usage history left out
                                                     --sign-ins on backup: the subscriptions' and plugins' sign-ins too, sealed (off unless given); --no-sign-ins on restore leaves them out
                                                     --move-sign-ins on backup: the sign-ins that work on one computer at a time move into the file too; this computer stops using them
                                                     --agent-settings on backup: Claude Code's, Codex's, Pi's and omp's own settings, without MegaPie's keys or any secret (off unless given); --no-agent-settings on restore leaves them out
  megapie library [sync|instructions|mcp|skill|plugin|project]   manage shared instructions, MCP servers, skills and plugins (alias: lib)
  megapie uninstall [--yes]                           disconnect every agent, putting back what each had, then remove MegaPie's service and files
                                                     --keep-data: all but deleting MegaPie's settings, providers and usage
  megapie data [move <folder>|move --home]            where MegaPie keeps its files and cache, and moving them to another disk (a link is left where they were)


  megapie providers                list your providers: host, key, models, who uses them
  megapie presets                  the vendors MegaPie knows: add one with just a key
  megapie provider add <preset> <key|-> e.g. megapie provider add deepseek sk-…
  megapie provider add <name> k=v…      a custom vendor (megapie provider for the fields)
  megapie provider key|models|test|rm <id>
  megapie provider fallback <id> <provider/model>…   use these when it's out of quota or down
  megapie import [-y] <link>       add the provider a megapie://import?… link describes
  megapie models [<agent>]         every model agents can pick, as provider/model; an agent's, and why others aren't
  megapie model name <provider/model> <name>|--reset       the name a model goes by, everywhere
  megapie model efforts <provider/model> <l>,<l>|--reset   the reasoning levels a model offers (megapie model help)
  megapie model api <provider/model> chat|responses|anthropic|gemini|auto   the API a model is asked on
  megapie visible [<agent> <family|provider|group>,… | all | --only-picked | --show-new | --provider-picks]
                                  which models an agent is shown: families (megapie provider set <id> family=…),
                                  or only the models ticked for it, a new one off until it is ticked
  megapie accounts [agent] [--json]  every subscription MegaPie knows, with each one's allowance used and when it resets
  megapie accounts add <agent>     sign in to one more Claude, ChatGPT or Google (Gemini CLI, Antigravity) subscription
  megapie accounts add copilot [--host <name>.ghe.com]   one more Copilot account, on github.com or an enterprise's GHE.com
  megapie accounts discovery [on|off]   read agents' sign-ins (default on; MAGPIE_NO_ACCOUNTS=1 disables too)
  megapie accounts import <codex|claude|antigravity|factory|<plugin>> <file>... [--yes]   bring in accounts from other tools' files (Codex's auth.json, Cockpit Tools, CLIProxyAPI, Sub2API, claude-swap, a plugin's own); the tool a ChatGPT or Claude file came from is signed out of it
  megapie accounts export <codex|claude> [<email>...] [--format sub2api|cliproxyapi] [--to <folder>] [--yes]   write accounts as a file Sub2API, CLIProxyAPI or MegaPie imports (0600; holds live sign-ins)
  megapie accounts import codex <file>... --access-only   keep each ChatGPT account with its access token only: never renewed, so the tool it came from stays signed in
  megapie accounts access-only codex <email> [on|off]   keep a ChatGPT account access token only, or let MegaPie renew its sign-in again

  megapie accounts switch <agent> <email|name>   sign the agent in to another of them, by its email or the name you gave it
  megapie accounts switch <claude|codex> next   to the next account in order with room, or the one with the most left
  megapie accounts refresh         renew the saved ChatGPT and Claude sign-ins now (the gateway does it every 8 days)
  megapie accounts project <gemini|antigravity> <email> <project>   the Google Cloud project a Google account's requests go to
  megapie accounts alias <agent> <email> [<name>|--clear]   a name of your own for an account, shown on its card, in the menu bar and in megapie quota
  megapie accounts switch-only codex [on|off]   only switch Codex's own sign-in to an account with room; its requests go straight to OpenAI, never through MegaPie
  megapie accounts switch-only claude [on|off]  only switch Claude Code's own sign-in to an account with room; MegaPie serves no requests on the Claude accounts
  megapie accounts switch-only agy-cli [on|off] picking an Antigravity CLI account signs agy and the Antigravity app in to it; MegaPie serves no requests on them
  megapie accounts auto-switch agy-cli [on|off] with switch-only on, sign agy in to the next account with room when the one it is on runs low (off by default)
  megapie accounts auto-switch <codex|claude> [on|off]  with switch-only on, sign the agent in to the next account with room when the one it is on runs low (on till turned off)
  megapie accounts apart claude [on|off]        keep every Claude account in MegaPie's own folders; Claude Code's sign-in here is never read or switched
  megapie accounts signin <workbuddy|workbuddy-ai> [switch|forget <name>]   the accounts the WorkBuddy app has been signed in to; switch signs the app in to one again, with no request through MegaPie
  megapie claude-code [install [--yes]|remove]   the Claude Code a Claude subscription runs; install downloads Anthropic's own build, checked against its manifest, for a server or container without one
  megapie plugin [add <package>|rm|update|on|off|login <provider>|logout <provider>]
                                  OpenCode provider plugins and pi packages: subscriptions signed in to, and served, through a plugin
  megapie plugin move|migrate <subscription>   run a built-in subscription's accounts on its community plugin

  megapie serve [--web[=host:port]] [--tls-cert <file> --tls-key <file>]
                                  run the gateway alone (the app runs it too); --web serves megapie web's page too, from the same process (127.0.0.1:3430 unless told);
                                  with a certificate and key (PEM; MAGPIE_TLS_CERT, MAGPIE_TLS_KEY) other computers reach both over https://
  megapie daemon [install|uninstall|start|stop|restart|status]
                                  megapie serve as a service of yours, from boot or login and started again when it stops (systemd --user on Linux, launchd on the Mac)
  megapie daemon install [--web] [--lan] [--addr host:port] [--no-web] [--tls-cert <file> --tls-key <file>|--no-tls]
                                  --web: the service serves megapie web's page too, with a key kept across restarts; installed again, it keeps what it served
  megapie daemon web [on|off] [--lan] [--addr host:port]
                                  the service's page: its link, or turn it on or off
  megapie healthcheck [--addr host:port]
                                  exit 0 when the gateway answers (a container's HEALTHCHECK). It looks where
                                  --addr says, else at MAGPIE_ADDR, else where the running MegaPie wrote down
                                  that it listens, else at the port in Settings' Gateway address
  megapie status [--json] [--addr host:port]
                                  which MegaPie serves the gateway: its role (app, tray, web, serve), pid,
                                  version and listen address, also in <config folder>/gateway.json
  megapie lan [on|off]             share the gateway with other computers on this network, or keep it on this computer (127.0.0.1)
  megapie https [on|off|trust|untrust|import <files>|remove|ca]
                                  MegaPie at https://: trust makes this computer trust https://localhost; other
                                  computers get your certificate or one MegaPie's own CA signs
  megapie heap [<file>]            a Go heap profile of the running MegaPie, with its memory numbers, for a report of it using too much memory
  megapie cpu [<file>] [--seconds N]   a Go CPU profile of the running MegaPie over 30s (5..120) while you use it, for a report of it using too much CPU
  megapie goroutines [<file>]      every goroutine of the running MegaPie, its stack and how long it waited, for a report of it stuck at something
  megapie doctor [--json] [--accounts]
                                  what doesn't work here and why: the gateway, each provider's address, accounts and keys, models, connected
                                  agents, reasoning levels, the usage log; changes nothing, asks no model, and names no account unless told to
  megapie log [--path] [-n N] [-f]  where MegaPie's logs are, to send with a report: the app's (app.log), the service's; -n prints the app log's last N lines, -f follows it
  megapie gateway-key list|add <name> [--read-only]|rotate <id> [--key -]|remove <id>   manage the keys clients use to call a shared gateway
  megapie gateway-key limit <id> [list|off|reset [n]|remove <n>|[add] day|week|month|<N>d|<N>h|account --tokens N --cost USD --cache-reads --model openai/*]   a key's own limits, and what it used; --model counts only those models; account --account <provider>/<account> --window <name> follows that window, --stop-at 80 stops the key at 80% of it
  megapie gateway-key models <id> [all|none|<provider>/<model>|<provider>/* ...]   allow all models, block model calls or select specific models
  megapie gateway-key accounts <id> [all|<provider>/<account>|<provider>/!<account>|@<group>|!@<group> ...]   the accounts a key may use, or keeps out
  megapie groups                   list same-model groups
  megapie group help               enable, disable or change a group
  megapie gateway-key groups [add <name> <account>...|set <group> <account>...|rename <group> <name>|remove <group>]   named account groups a key's accounts can name
  megapie gateway-key quotas <id> [on|off]   whether a key held to a budget, models or accounts is told the quotas of what it may use
  megapie gateway-key kinds <id> [all|chat]   whether a key's /v1/models lists its image, video, embedding and rerank models too
  megapie gateway-key levels <id> [<lowest> <highest>|any]   the thinking levels a key's requests go at, any for an open end; one above the highest goes at the highest, one below the lowest at the lowest
  megapie gateway-key concurrency <id> [<n>|off] [no-queue|queue]   at most n of a key's requests at once; the rest wait their turn, or with no-queue are turned away at once
  megapie gateway-key sessions <id> [<n>|off]   at most n of a key's conversations at once; a new one past them is turned away until one has been idle 30 minutes
  megapie gateway-key mcp <id> [all|none|<server>|<server>/<tool> ...]   select servers or tools for remote calls. The all option allows all servers locally and disables remote access
  megapie gateway-key key-group <id> [<name>|none]   put a key in a group: the keys of a group share their models, accounts, MCP servers, limits and request settings, and each counts its own usage
  megapie gateway-key access <id> [read-only|full]   read-only: the key reads quotas and usage (GET /, /v1/magpie/quotas, /v1/magpie/usage) and uses no model, MCP server or write
  megapie gateway-key admin <id> [off|local|any]   let the key manage providers, accounts and gateway keys through /v1/magpie/admin/ (local: from this computer only)
  megapie gateway-key usage <id> [on|off]   let the MegaPie on another computer that has the key show this computer's usage and routing: every request's time, model, tokens and cost, no text and no account names
  megapie gateway-key move <id> <place>   put a key at a place in the list (from 1), the order list and the app show them in
  megapie gateway-key issue --ttl 1h [--name n] [--models a,b] [--accounts a,b] [--tokens N] [--cost USD] [--read-only] [--from <id>] [--json]
                                         a short-lived key (1m to 30 days) that stops working by itself; --from holds it to a key that issues keys; prints the key
  megapie gateway-key issuer <id> [on|off]   let a key issue short-lived keys under itself (POST /v1/magpie/keys with it), each held to its models, accounts, limits and life
  megapie mcp settings             share model settings with a local agent over stdio
  megapie tools [<name>]           the tools MegaPie's MCP servers give agents, with their parameters
  megapie tool <name> [--<param> <value>…] [<words>] [--json]   call one through the running MegaPie
  megapie usage [today|7d|30d|all] tokens and cost per agent, model and subscription account (30d)
  megapie usage --csv [today|7d|30d|all]   every request as CSV: the model asked for, sent and served, tokens, cost, time, status, account
  megapie usage [--csv] [--agent <id>] [--key <gateway key>] [--model <id>] [--provider <id>] [--account <name>]   only the calls every filter given keeps
  megapie usage [--csv] --last <dur>|--days <n>   the same for a window ending now (24h, 90m, 1.5 days), not from a midnight
  megapie route <route id> [--json] [--accounts]
                                  why a request went where it did: who it could go to and in what order, each try and rest, where the time went
  megapie quota [<provider>] [--json]  what is left of every subscription, plan and key balance
  megapie quota wait <provider|account> [--timeout <d>] [--quiet]
                                  block until that subscription (any of its accounts) or account has allowance again
  megapie quota history [<provider|account>] [--days N] [--json]
                                  each window's readings over time, kept 45 days
  megapie statusline [<provider|account>]   one line for Claude Code's status line: the session's model and each account's windows
  megapie sync                     refresh the model catalog and vendor model lists
  megapie agents                   list every supported agent
  megapie agents uninstall <agent> [--sessions] [--yes]
                                  uninstall an agent's CLI with the package manager that installed it
  megapie agent config <agent> --gateway <url> (--key-env <NAME>|--key <key>|-) [--model <m>] [--models <a,b>] [--version <v>] [--json]
                                  an agent's config files for a computer MegaPie isn't on (codex, claude, opencode, dsh),
                                  printed with their paths under its HOME; nothing is written here
  megapie settings [list|get <key>|set <key> <value>|reset <key>] [--json]
                                  every setting the window's Settings page saves, read and set as it saves them (megapie settings help)
  megapie licenses                 the third-party notices of what MegaPie is built with

agents: claude (cc), codex, gemini, opencode (oc), mimocode, deveco, pi, goose, cursor, zed, copilot, crush, aside
`

var (
	bold  = lipgloss.NewStyle().Bold(true)
	muted = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#8B8F98", Dark: "#7C8290"})
	faint = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#C4C7CE", Dark: "#4A4F5A"})
	green = lipgloss.NewStyle().Foreground(lipgloss.AdaptiveColor{Light: "#0F9D58", Dark: "#7EE2A8"})
)

// Main runs magpie with os.Args, at the version the build was stamped with.
func Main(v string) {
	version, catalog.Build = v, v
	log.SetOutput(applog.Stderr())
	if coderun.Helping() {
		// internal: a run_code script, in a process of its own; it reads
		// and writes no file of magpie's
		os.Exit(coderun.Main())
	}
	if len(os.Args) > 1 && os.Args[1] == tuihelper.Command {
		// internal: a plugin's terminal for an agent's interactive mode. It
		// runs before magpie reads its environment: the plugin starts it
		// with the agent's HOME (an account's own), where magpie has no
		// folders and makes none
		if err := tuihelper.Run(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "MegaPie:", termsafe.Text(err.Error()))
			os.Exit(1)
		}
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == tuitools.Command {
		// internal: the tool server an agent a plugin drives starts (the
		// MCP server tui-helper names). Like the helper, it runs with the
		// agent's HOME, where magpie makes nothing
		if err := tuitools.RunMCP(os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, "MegaPie:", termsafe.Text(err.Error()))
			os.Exit(1)
		}
		os.Exit(0)
	}
	// before anything reads or writes a file: no home, or a relative one,
	// would put the agents' configs and magpie's keys under the working
	// folder. What needs no file still answers (magpie version in a
	// container or a script without HOME): run makes magpie's folders first.
	ignored, err := appdir.CheckEnv()
	if err != nil {
		if len(os.Args) > 1 {
			switch os.Args[1] {
			case "-v", "--version", "version":
				printVersion()
				return
			case "-h", "--help", "help":
				fmt.Print(mainUsage())
				return
			case "licenses":
				fmt.Print(notices.Text)
				return
			}
		}
		fmt.Fprintln(os.Stderr, "MegaPie:", err)
		os.Exit(1)
	}
	// moved to a disk that isn't connected: never an empty magpie in its place
	unreachableStop(os.Args[1:])
	slices.Sort(ignored)
	for _, v := range ignored {
		fmt.Fprintf(os.Stderr, "MegaPie: ignoring %s: not an absolute path (the programs MegaPie starts still get it)\n", v)
	}
	if provider.TookOpenedURL(os.Args[1:]) {
		// Claude Code, signing in for magpie, handed over the page to open
		return
	}
	endProbesOnSignal()
	gateway.Version = version
	plugin.MagpieVersion = version
	netproxy.Install()
	err = run(os.Args[1:])
	proc.EndProbes() // a CLI still being asked something isn't left to init

	if err != nil {
		// a command with exit codes of its own (quota wait) says which
		code := 1
		var e exitError
		if errors.As(err, &e) {
			code = e.code
		}
		if msg := err.Error(); msg != "" {
			fmt.Fprintln(os.Stderr, "MegaPie:", termsafe.Text(msg))
		}
		exit(code)
	}
	exit(0)
}

// exit ends magpie with code, every plugin host it started ended and
// waited for first: a host whose stdin closes leaves only once its calls
// are answered, and one still asking a browser-backed plugin for its
// models outlived the command that started it, its Chrome profiles held
// (#7146).
func exit(code int) {
	endHosts()
	provider.FlushQuotaHistory()                    // readings a command noted, not yet written
	provider.FlushServed()                          // and the answers a gateway it ran noted
	provider.FlushClientShapes()                    // and the headers its agents' requests went with
	applog.Ended(fmt.Sprintf("exit code %d", code)) // the app's run, when this is one
	endProcess(code)
}

// syncAgentsOnChange sets what a catalog change (a provider or group
// saved, a vendor's list fetched anew) does: the model lists agents keep
// in files of their own are brought up to date behind the save, which
// answers without waiting for every agent's files to be written (on
// Windows, half a second for each one another program holds open).
func syncAgentsOnChange() { catalog.Changed = agent.SyncCatalogSoon }

// startUp brings the files magpie and its agents keep up to what this
// magpie reads, before a command that may read them; a var so a test can
// tell it ran.
var startUp = func() {
	// started by an update, the magpie it replaces goes first: the moves
	// below write the files it may still be writing
	update.AwaitPredecessor()
	makeDirs()
	settings.Migrate()
	if err := configclean.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "MegaPie: %v\n", err)
	}
	if _, err := pluginrt.Settle(); err != nil {
		fmt.Fprintf(os.Stderr, "MegaPie: plugins.yml: %v\n", err)
	}
	// the folder is there now: no other account may open it
	appdir.KeepPrivate()
	// nor put another program in this one's place
	update.KeepProgram()
	if _, err := pluginrt.Refresh(); err != nil {
		fmt.Fprintf(os.Stderr, "MegaPie: plugins.yml: %v\n", err)
	}
	// a vendor's keys saved a provider each ("NVIDIA #001"…) are one
	// provider with those keys, before anything lists them
	if _, err := provider.FoldCopies(); err != nil {
		fmt.Fprintf(os.Stderr, "MegaPie: providers.json: %v\n", err)
	}
	// what was picked by a provider's id before it was renamed or folded
	// names it by the one it has now (#8934)
	if err := provider.HealRenamed(); err != nil {
		fmt.Fprintf(os.Stderr, "MegaPie: renamed providers: %v\n", err)
	}
	// the providers and settings read once for every agent's fields, which
	// the moves below look at (a write among them reads them again)
	release := provider.Hold()
	oldname.Agents()
	agent.RenameLegacy()
	agent.MoveCursorEfforts()
	agent.MoveAntigravityEfforts()
	agent.MoveOffAccountIDs()
	release()
}

// servesPages is whether magpie run with args serves plugins' pages,
// and so runs the services they talk to (plugin.ServePages): the app,
// tray, web and serve do; a command that does its work and
// ends doesn't.
func servesPages(args []string) bool {
	if len(args) == 0 || applink.Is(args[0]) {
		return hasGUI
	}
	switch args[0] {
	case "web", "serve", "tray", "app", "gui", "panel", "-Embedding":
		return true
	}
	return false
}

func run(args []string) error {
	if !hasGUI && len(args) == 0 {
		fmt.Print(mainUsage())
		return nil
	}
	// a command that saved a provider or a group ends with the agents'
	// files written, which its save no longer waits for; and a test's run
	// leaves catalog.Changed as it found it
	was := catalog.Changed
	// a command that does its work and ends asks no plugin for its list
	// in the background: that ask started a plugin host the command left
	// behind as it exited, beside the running gateway's (#7146)
	pages := servesPages(args)
	listed := plugin.ListInBackground(pages)
	// nor does it leave a new catalog's prices to be asked behind it
	aside := stats.PricesAside(pages)
	defer func() {
		agent.SyncCatalogSettled()
		if !pages {
			for _, p := range library.Settled() {
				fmt.Fprintln(os.Stderr, amber.Render("!"), p.Agent, muted.Render(p.What+":"), p.Error)
			}
		}
		catalog.Changed = was
		plugin.ListInBackground(listed)
		stats.PricesAside(aside)
	}()
	// claude-megapie (claude_launch_cli.go): every argument after run is
	// claude's, --help too
	if ok, err := claudeLaunchCmd(args); ok {
		return err
	}
	// what a shell's agy, or another agent's function, runs
	// (start_cli.go): every argument after run is the agent's, --help
	// too, and nothing is moved or started first
	if ok, err := startCmd(args); ok {
		return err
	}
	// Claude Magpie.app (claude_desktop_launch_cli.go), --help too
	if ok, err := claudeDesktopLaunchCmd(args); ok {
		return err
	}
	// before anything is read, moved or started: --help on any command
	// prints its usage and does nothing else
	if helpAsked(args) {
		fmt.Println(strings.TrimRight(helpFor(args), "\n"))
		return nil
	}
	// nor is a flag no command takes ever read as a name, a key or a
	// model: `magpie gateway-key add --readonly` made a full-access key
	// named "--readonly" (#8932)
	if f := strayFlag(args); f != "" {
		return fmt.Errorf("unknown flag %s: nothing was changed\n\n%s", f, strings.TrimRight(helpFor(args), "\n"))
	}
	// nor is anything for the version or the notices: startUp read the
	// providers, which started a plugin host beside the running gateway's
	// (#7146)
	if len(args) > 0 {
		switch args[0] {
		case "-v", "--version", "version":
			printVersion()
			return nil
		case "help":
			fmt.Print(mainUsage())
			return nil
		case "licenses":
			fmt.Print(notices.Text)
			return nil
		}
	}
	// a ccswitch:// link an older magpie's claim on CC Switch's scheme
	// handed over (Windows, Linux): CC Switch opens it and has its scheme
	// back (ccswitchlink), and nothing here is read, moved or started
	if len(args) > 0 && ccswitchlink.Is(args[0]) {
		return ccswitchlink.Forward(args[0])
	}
	if len(args) > 0 && args[0] == "healthcheck" {
		return healthcheck(args[1:]) // every few seconds in a container: nothing else
	}
	if len(args) > 0 && args[0] == "heap" {
		// the running magpie's heap profile: asks it, and moves nothing here
		return heapCmd(args[1:])
	}
	if len(args) > 0 && args[0] == "lan" {
		// Share on local network: the setting, which the serving gateway
		// follows, nothing else
		return lanCmd(args[1:])
	}
	if len(args) > 0 && args[0] == "https" {
		// HTTPS: the setting, the certificate, magpie's CA and this
		// computer's trust of its local CA (behind the system's prompt),
		// nothing else
		return httpsCmd(args[1:])
	}
	if len(args) > 0 && args[0] == "cpu" {
		// the running magpie's CPU profile: asks it, and moves nothing here
		return cpuCmd(args[1:])
	}
	if len(args) > 0 && args[0] == "goroutines" {
		// the running magpie's goroutines: asks it, and moves nothing here
		return goroutinesCmd(args[1:])
	}
	if len(args) > 0 && args[0] == "doctor" {
		// what the running magpie finds of its own setup: asks it, and
		// changes no file
		return doctorCmd(args[1:])
	}
	if len(args) > 0 && (args[0] == "log" || args[0] == "logs") {
		// where magpie's logs are, and the app log's last lines: reads
		// files, and moves nothing
		return logCmd(args[1:])
	}
	if len(args) == 2 && args[0] == agent.DryRunArg {
		// an agent disconnected on a copy of its files under a temporary
		// home, for the Agents page to show what disconnecting changes
		// (agent.DisconnectPreview)
		return agent.DryRun(args[1])
	}
	if len(args) > 1 && (args[0] == "accounts" || args[0] == "account") && args[1] == "discovery" {
		return accountsDiscoveryCmd(args[2:])
	}
	// what an agent starts for each session or message talks to the
	// running gateway and nothing else: the moves below list every
	// provider and account, which starts the plugin host and asks claude,
	// cursor-agent and devin who is signed in — five processes and a
	// Claude /usage for each Claude Code session's image MCP (#3318)
	if len(args) > 0 {
		switch args[0] {
		case "mcp":
			if !sections.On("mcp") {
				return errors.New("Library MCP is disabled")
			}
			// One P: an MCP server an agent starts relays its lines to the
			// gateway and waits on it, not on a core. Each agent session
			// starts five or more, and on a P a core (GOMAXPROCS's
			// default) each kept idle Ps' threads: on a test Mac with 18
			// cores an idle one ran 13-15 threads and 18-19 MB of
			// footprint, on one P 6-7 threads and 16 MB.
			runtime.GOMAXPROCS(1)
			if len(args) > 1 && args[1] == "settings" {
				return mcpbridge.RunSettings(args[2:])
			}
			if len(args) > 1 && args[1] == "hub" {
				return mcpbridge.RunHub(args[2:])
			}
			return errors.New("usage: megapie mcp settings|hub")
		case "claude-mcp-helper": // internal: stdio MCP subprocess spawned by Claude Code
			return tuitools.RunMCP(args[1:])
		case claudetui.Command: // internal: Claude Code's interactive mode for the bridge
			// it ends its Claude Code and removes its files on SIGINT,
			// SIGTERM and SIGHUP itself: magpie dying of the signal first
			// left them behind
			leaveSignals()
			return claudetui.Run(args[1:])
		case claudetui.StatusCommand: // internal: the status line of the bridge's Claude Code
			return claudetui.RunStatus(args[1:])
		case "statusline":
			return statuslineCmd(args)
		case "tools":
			return toolsCmd(args[1:])
		case "tool":
			return toolCmd(args[1:])
		case codexrelay.Command: // internal: what a quitting magpie leaves for Codex's open threads
			return codexrelay.Main(args[1:], gateway.CodexRelay())
		case "data": // where magpie's files are, and moving them: before anything is made in them
			return dataCmd(args[1:])
		case "uninstall":
			// what the app starts as it quits from Settings › Uninstall
			// magpie: nothing is made again before its folders go
			if len(args) > 1 && args[1] == "--data-after" {
				return uninstallData(args[2:])
			}
		}
	}
	// magpie serve beside another magpie serving the gateway (the app, a
	// service, the copy an update left) waits for the port before it moves
	// or starts anything, rather than doing it all to fail to bind (#4938)
	if len(args) > 0 && args[0] == "serve" && plainServe(args[1:]) {
		from := serveProgram()
		awaitGatewayFree(gatewayFreeEvery)
		if from.updatedWaiting() {
			return nil
		}
	}
	// a command that serves no pages starts a plugin host beside the
	// app's, whose page services it leaves to the app (#5187)
	plugin.ServePages(servesPages(args))
	// the app started again to move magpie's folders (Settings › General)
	if servesPages(args) {
		renamePending()
		movePending()
	}
	agent.MarkWritten() // before startUp, which writes agents' configs as it moves them
	startUp()
	if servesPages(args) {
		if err := appdir.LinkOldNames(); err != nil {
			fmt.Fprintln(os.Stderr, "MegaPie: no link for plugins that look under magpie:", err)
		}
		go oldname.Sessions()
	}
	// a provider added, edited or removed, or a list fetched anew, reaches
	// the model lists agents keep in files of their own, behind the save
	// that changed it (agent.SyncCatalogSoon)
	syncAgentsOnChange()
	if len(args) == 0 {
		return runOpened()
	}
	// a megapie:// or magpie:// link the system handed over (Windows, Linux): the app
	// opens it for the user to confirm
	if applink.Is(args[0]) {
		if !hasGUI {
			return importCmd(args)
		}
		return runGUI(false, args[0])
	}
	// how this process was started, for the Routing page of another magpie on
	// this computer to name the one that serves the gateway (#2606)
	switch args[0] {
	case "web", "serve", "tray":
		gateway.Serves = args[0]
	case "app", "gui", "panel", "-Embedding":
		gateway.Serves = "app"
	}
	switch args[0] {
	case "web":
		return webCmd(args[1:])
	case "app", "gui":
		// `magpie gui settings`: the window on that tab, as a restart to
		// update from it comes back (update.RelaunchArgs)
		if len(args) > 1 {
			return runWindow(args[1])
		}
		return runGUI(true, "")
	case "tray":
		return runGUI(false, "")
	case "-Embedding":
		// Windows starting magpie for a click on one of its notifications
		// (a usage alert, #368) left in the Action Center after it quit:
		// the window, on the Usage page
		return runWindow("usage")
	case "panel":
		return runPanel()
	case "autostart":
		return autostartCmd(args[1:])
	case "daemon":
		return daemonCmd(args[1:])
	case "-h", "--help", "help":
		fmt.Print(mainUsage())
		return nil
	case "ls", "list":
		// in the order the app lists them; those hidden there come last, dimmed
		shown, hidden := settings.Arrange(settings.Load(), agent.Detected(), func(a *agent.Agent) string { return a.ID })
		return list(append(shown, hidden...), true, len(shown))
	case "agents":
		if len(args) > 1 && args[1] == "uninstall" {
			return agentUninstallCmd(args[2:])
		}
		if len(args) > 1 {
			return agentConfigCmd(args[1:])
		}
		return list(agent.All(), false, -1)
	case "agent":
		if len(args) > 1 && args[1] == "uninstall" {
			return agentUninstallCmd(args[2:])
		}
		return agentConfigCmd(args[1:])
	case "sync":
		return refreshLive(context.Background())
	case "import":
		return importCmd(args[1:])
	case "providers":
		return providers()
	case "presets":
		return presets()
	case "provider":
		return providerCmd(args)
	case "models":
		return models(args[1:])
	case "model":
		return modelCmd(args[1:])
	case "visible":
		return visibleCmd(args[1:])
	case "groups":
		return groups()
	case "group":
		return groupCmd(args)
	case "serve":
		return serveCmd(args[1:])
	case "gateway-key":
		return gatewayKeys(args)
	case "accounts", "account":
		return accountsCmd(args)
	case "usage":
		return usageCmd(args)
	case "route":
		return routeCmd(args[1:])
	case "quota", "quotas":
		return quotaCmd(args)
	case "status":
		return statusCmd(args[1:])
	case "library", "lib":
		return libraryCmd(args)
	case "backup":
		return backupCmd(args[1:])
	case "restore":
		return restoreCmd(args[1:])
	case "uninstall":
		// Windows' Installed apps: the app's window asks (shortcut.UninstallArgs)
		if hasGUI && slices.Equal(args, shortcut.UninstallArgs) {
			gateway.Serves = "app"
			return runUninstallWindow()
		}
		return uninstallCmd(args[1:])
	case "plugin", "plugins":
		return pluginCmd(args)
	case "claude-code":
		return claudeCodeCmd(args[1:])
	case "settings":
		return settingsCmd(args[1:])
	}

	// the agent of a plugin that is gone (deleted on disk) is no agent
	// here, but what magpie stashed of its file puts it back (#3810)
	explicitDisconnect := len(args) == 2 && strings.EqualFold(args[1], "disconnect")
	if explicitDisconnect || (len(args) == 2 && strings.EqualFold(args[1], "default")) {
		if g, ok, err := agent.RestoreGone(args[0]); ok {
			return goneDefault(args[0], g, err)
		}
	}
	a, err := agent.Find(args[0])
	if err != nil {
		return err
	}
	// no agent form takes a flag: one is never set as a model or a value
	// (`magpie snow --verbose` would take magpie out of Snow, #1457)
	if f := flagArg(args[1:]); f != "" {
		return fmt.Errorf("unknown flag %s: nothing was changed\n\n%s", f, strings.TrimRight(agentHelp(a), "\n"))
	}
	if agentFastForm(a, args[1:]) {
		return agentFast(a, args[2:])
	}
	if explicitDisconnect {
		if len(a.Fields) == 0 && a.Import != nil {
			return fmt.Errorf("remove MegaPie in %s", a.Name)
		}
		if !a.Connected() {
			fmt.Printf("%s is already disconnected from MegaPie\n", a.Name)
			return nil
		}
		return disconnect(a)
	}
	if len(a.Fields) == 0 && a.Import != nil {
		// `magpie cindy`: it takes magpie through its own link, confirmed there
		if len(args) > 1 {
			link := a.Import()
			if link == "" {
				// Lody takes only a gateway on this computer's loopback
				return fmt.Errorf("%s takes MegaPie only at a loopback address, and the gateway is at %s: nothing was opened", a.Name, gateway.URL())
			}
			// handed over only when something here opens it, or nothing
			// opens and nothing says so (sungt, 10-29)
			openApp := func(u string) error { return appLink(u, func(u string) error { openInBrowser(u); return nil }) }
			handOver := openApp
			if a.ID == "lody" {
				// Lody on Linux is run with the link (agent.OpenLody)
				handOver = func(u string) error { return agent.OpenLody(u, openApp) }
			}
			if err := handOver(link); err != nil {
				return fmt.Errorf("%w. Open %s once or install it again, then run this again", err, a.Name)
			}
			fmt.Println(green.Render("✓"), bold.Render(a.Name), muted.Render("opened to add MegaPie — confirm it there"))
			fmt.Println(muted.Render("  " + link))
			return nil
		}
	}
	switch len(args) {
	case 1:
		return list([]*agent.Agent{a}, true, -1)
	case 2:
		// default is magpie's word in any case, as an agent's name and a
		// field's are: magpie codex DEFAULT wrote model = "DEFAULT"
		if strings.EqualFold(args[1], "default") {
			if !a.Fields[0].ClientDefault && a.Wired() {
				return disconnect(a)
			}
			return set(a, a.Fields[0].Key, "")
		}
		// `magpie codex model`: a field's name alone asks what it is set to,
		// where it was set as the model (model = "model"). Claude Code's
		// opus is a model's name as well as a tier's, and stays the model
		if f := a.Field(args[1]); f != nil && !modelAlias(a, args[1]) {
			return showField(a, f)
		}
		// `magpie codex xhigh`: a bare value that belongs to a non-model field
		// (effort levels, for instance) is routed there; anything else is a model.
		if f := fieldForValue(a, args[1]); f != nil {
			return set(a, f.Key, args[1])
		}
		// a field-like word that is no field and no model in the agent's list
		// is refused, not written as its model: `magpie codex provider`
		// wrote model = "provider" (#10923, JJasonSun). A model id of the
		// user's own has a digit, a dash or a slash (claude-opus-4-5,
		// deepseek-chat) and is still set; so is any word after the
		// field's name, magpie codex model <word>
		if m := a.Fields[0]; m.Key == "model" && fieldNameLike(args[1]) && !modelAlias(a, args[1]) && !a.Offers(m.Key, args[1]) {
			return fmt.Errorf("%s is no field of %s's and no model in its list: nothing was changed\n  megapie models %s lists the models MegaPie gives it; megapie %s model %s sets it as the model anyway", args[1], a.Name, a.ID, a.ID, args[1])
		}
		return set(a, a.Fields[0].Key, args[1])
	case 3:
		value := args[2]
		if strings.EqualFold(value, "default") {
			value = ""
		}
		return set(a, args[1], value)
	}
	return fmt.Errorf("too many arguments\n\n%s", usage)
}

func set(a *agent.Agent, key, value string) error {
	f := a.Field(key)
	if f == nil {
		var keys []string
		for _, f := range a.Fields {
			keys = append(keys, f.Key)
		}
		return fmt.Errorf("%s has no field %q (fields: %s)", a.Name, key, strings.Join(keys, ", "))
	}
	// Claude Code's opus is a model's name as well as a tier's.
	if g := a.Field(value); value != "" && g != nil && !modelAlias(a, value) {
		return fieldAsValue(a, f, g, value)
	}
	value, err := a.Spell(f.Key, value)
	if err != nil {
		return err
	}
	before := f.Get()
	wired := a.Wired()
	linked := agent.LinkedOf(a)
	// a magpie model picked on an agent not connected yet connects it
	// first, as the Agents page's picker does (#1900): the agent is wired
	// in, and Disconnect puts back what it had before
	if err := a.Pick(f.Key, value); err != nil {
		return err
	}
	// what the config reads now, not what was asked: an agent may name the
	// model under a provider of its own (OpenCode's magpie-relay/…), and a
	// value it had already is said to be so
	now := f.Get()
	shown := now
	if value == "" || now == "" {
		shown = muted.Render("default")
	}
	if now == before {
		shown += " " + muted.Render("(unchanged)")
	}
	fmt.Println(green.Render("✓"), bold.Render(a.Name), muted.Render(f.Label), shown)
	// a value that is the agent's own, not one of magpie's, takes magpie
	// out: said, as Disconnect is, with the way back (#2000: magpie claude
	// sonnet put Claude Code back on its DeepSeek endpoint, which refused
	// Sonnet, and only "✓ Claude Code model sonnet" was printed)
	if wired && now != "" && !a.Wired() {
		fmt.Println(muted.Render(fmt.Sprintf("  disconnected from MegaPie: %s is %s's own, sent to the endpoint it had before MegaPie; megapie %s <model> with one of MegaPie's models connects it again", now, a.Name, a.ID)))
	}
	// a setting in the agent's own file (Codex's account name, Desktop's
	// display name) is read at its next start, as the Agents page says;
	// the agent's Notice is about connecting it (Desktop's told a display
	// name set before a connect to sign in with Anthropic again)
	if f.Own && f.Setting != nil && f.Setting.File != "" {
		fmt.Println(muted.Render("  ↻ takes effect when " + a.Name + " next starts"))
	} else if a.Notice != nil && (!f.Live || !wired && a.Wired()) {
		if n := a.Notice(); n != "" {
			fmt.Println(muted.Render("  ↻ " + n))
		}
	}
	// Paseo connected while its Claude Code isn't: its menu's models
	// answer /login (agent.MenuNotOn, BoYanZh on Discord)
	if id := agent.MenuOfHere(a); id != "" {
		if b, err := agent.Find(id); err == nil {
			if said := agent.MenuNotOnSaid(a, []*agent.Agent{b}); said != "" {
				fmt.Println(muted.Render("  " + said + " (megapie " + id + " <model> connects it)"))
			}
		}
	}
	saidLinked(linked)
	return nil
}

// modelAlias says whether a word names the agent's model, in any case,
// though a field goes by it too: Claude Code's opus, a tier's name as well
func modelAlias(a *agent.Agent, w string) bool {
	return slices.ContainsFunc(a.ModelAliases, func(m string) bool { return strings.EqualFold(m, w) })
}

// fieldAsValue refuses a field name used as a value and suggests the command.
func fieldAsValue(a *agent.Agent, f, g *agent.Field, value string) error {
	for _, name := range []string{f.Key + " " + value, f.Key + "_" + value} {
		if h := a.Field(name); h != nil {
			return fmt.Errorf("%q is one field of %s's: megapie %s %s shows it", h.Label, a.Name, a.ID, h.Key)
		}
	}
	if g.Options != nil {
		if o := g.Options(a.Values()); len(o) == 1 && o[0].Value == "on" {
			return fmt.Errorf("%q is a switch of %s's, not a value for its %s: megapie %s %s on", value, a.Name, f.Label, a.ID, g.Key)
		}
	}
	return fmt.Errorf("%q is a field of %s's, not a value for its %s: megapie %s %s shows it", value, a.Name, f.Label, a.ID, g.Key)
}

// showField is `magpie <agent> <field>`: what the field is set to, as set
// prints it
func showField(a *agent.Agent, f *agent.Field) error {
	v := f.Get()
	if v == "" {
		v = muted.Render("default")
	}
	fmt.Println(bold.Render(a.Name), muted.Render(f.Label), v)
	return nil
}

// disconnect is `magpie <agent> default` on an agent magpie is wired into:
// the Agents page's Disconnect, which puts back what the user had before
// magpie — Claude Code's own model, its endpoint — where a field's default
// leaves the agent as installed (__jingling on X: magpie claude default
// took the model they had set away with magpie's)
func disconnect(a *agent.Agent) error {
	before := a.Values()
	linked := agent.LinkedOf(a)
	if err := a.Leave(); err != nil {
		return err
	}
	now := a.Values()
	for _, f := range a.Fields {
		if before[f.Key] == now[f.Key] {
			continue
		}
		shown := now[f.Key]
		if shown == "" {
			shown = muted.Render("default")
		}
		fmt.Println(green.Render("✓"), bold.Render(a.Name), muted.Render(f.Label), shown)
	}
	fmt.Println(muted.Render("  disconnected from MegaPie, back to what it had before"))
	if a.Notice != nil {
		if n := a.Notice(); n != "" {
			fmt.Println(muted.Render("  ↻ " + n))
		}
	}
	saidLinked(linked)
	return nil
}

// saidLinked prints what a change switched in the agents linked to the
// one changed (agent.Linked: Orca with the Codex it runs), so neither
// moves unsaid (eerttreeeert on X)
func saidLinked(l agent.Linked) {
	if said := l.Said(); said != "" {
		fmt.Println(muted.Render("  ↻ " + said))
	}
}

// goneDefault says what `magpie <id> default` did for the agent of a
// plugin that is gone.
func goneDefault(id string, g agent.Gone, err error) error {
	for _, p := range g.Put {
		fmt.Println(green.Render("✓"), bold.Render(id), muted.Render(p))
	}
	for _, p := range g.Off {
		fmt.Println(green.Render("✓"), bold.Render(id), muted.Render(p+": MegaPie was out of it already"))
	}
	if len(g.Put) > 0 {
		fmt.Println(muted.Render("  its plugin is gone; disconnected from MegaPie, back to what it had before"))
	}
	if g.PluginOff != "" {
		fmt.Println(green.Render("✓"), bold.Render(g.PluginOff), muted.Render("is not on MegaPie: its plugin is off, and MegaPie put back what it had when the plugin was turned off"))
	}
	if err != nil {
		return fmt.Errorf("%s's plugin is gone, and MegaPie couldn't put its config back: %w", id, err)
	}
	return nil
}

// A field name may contain underscores. An unlisted model with such a
// name can still be set explicitly with the model command.
func fieldNameLike(w string) bool {
	return w != "" && !strings.ContainsFunc(w, func(r rune) bool { return r != '_' && !unicode.IsLetter(r) })
}

func fieldForValue(a *agent.Agent, v string) *agent.Field {
	vals := a.Values()
	// the agent's suffix after a model (omp's ":max") aside: a role on the
	// same model at that level offers it as typed, and would take it. A list
	// of models no picker offers: it is for the model
	if a.SplitSuffix != nil {
		m, _, one := a.SplitSuffix(v)
		if !one {
			return nil
		}
		v = m
	}
	// a model stays with the model, even where other fields offer it too
	// (Claude Code's opus/sonnet/haiku/fable)
	for _, o := range a.Fields[0].Options(vals) {
		if o.Value == v {
			return nil
		}
	}
	for i := 1; i < len(a.Fields); i++ {
		if a.Fields[i].Options == nil {
			continue
		}
		for _, o := range a.Fields[i].Options(vals) {
			if o.Value == v {
				return &a.Fields[i]
			}
		}
	}
	return nil
}

// list prints the agents; those from dimFrom on (when not -1) are the ones
// hidden in the app, and are dimmed.
func list(agents []*agent.Agent, detectedOnly bool, dimFrom int) error {
	if len(agents) == 0 {
		return fmt.Errorf("no agents on this computer · an agent on another computer connects with megapie agent config <agent> --gateway <url> --key-env <NAME>")
	}
	type row struct{ name, vals, path string }
	var rows []row
	nameW, valW := 0, 0
	for i, a := range agents {
		r := row{name: a.Name, path: appdir.Tilde(a.Path)}
		if !detectedOnly && !a.Detected() {
			r.name = faint.Render(a.Name)
			r.vals = faint.Render("not detected")
			r.path = ""
		} else if a.CLIMissing() {
			// its folder left by an uninstall (#2173): what it holds is
			// read by nothing
			r.name = faint.Render(a.Name)
			r.vals = faint.Render("CLI not found")
		} else {
			vals := a.Values()
			dim := dimFrom >= 0 && i >= dimFrom
			label, value := muted, lipgloss.NewStyle()
			if dim {
				label, value = faint, faint
			}
			var parts []string
			for _, f := range a.Fields {
				v := vals[f.Key]
				if v == "" && f.Quiet {
					continue
				}
				if v == "" {
					v = faint.Render("—")
				} else {
					v = value.Render(v)
				}
				if f.Label == "model" {
					parts = append(parts, v)
				} else {
					parts = append(parts, label.Render(f.Label)+" "+v)
				}
			}
			r.name = bold.Render(a.Name)
			if dim {
				r.name = faint.Render(a.Name) + " " + faint.Render("hidden")
			}
			r.vals = strings.Join(parts, label.Render("  ·  "))
			// through magpie for account failover while not connected (#1385)
			// and on magpie through another app's gateway (agent.ThroughSaid)
			said := a.FailoverSaid()
			if said == "" {
				said = a.ThroughSaid()
			}
			// Paseo's Claude Code not on magpie: its menu's models answer
			// /login (agent.MenuNotOn, BoYanZh on Discord)
			if said == "" {
				said = agent.MenuNotOnSaid(a, agents)
			}
			if said != "" {
				r.vals += label.Render("  ·  " + said)
			}
			if a.Import != nil {
				// unknown reads as not added here: the line only offers the
				// command, never says magpie is missing
				added := false
				if a.Added != nil {
					added, _ = a.Added()
				}
				if added {
					r.vals = value.Render("MegaPie added")
				} else {
					r.vals = label.Render("megapie "+a.ID+" add") + faint.Render("  to add MegaPie")
				}
			}
		}
		nameW = max(nameW, lipgloss.Width(r.name))
		valW = max(valW, lipgloss.Width(r.vals))
		rows = append(rows, r)
	}
	for _, r := range rows {
		fmt.Printf("  %s  %s  %s\n", pad(r.name, nameW), pad(r.vals, valW), faint.Render(r.path))
	}
	return nil
}

func pad(s string, w int) string {
	if n := w - lipgloss.Width(s); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}
