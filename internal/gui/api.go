// Package gui connects the native tray and the browser interface to the
// running gateway. Handler serves the WebUI assets and JSON API.
package gui

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/agentplug"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/applog"
	"github.com/yetone/magpie/internal/autostart"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/codexcat"
	"github.com/yetone/magpie/internal/desktopiso"
	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/fonts"
	"github.com/yetone/magpie/internal/fx"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/ghtoken"
	"github.com/yetone/magpie/internal/lastgood"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/mcpauth"
	"github.com/yetone/magpie/internal/netfs"
	"github.com/yetone/magpie/internal/netproxy"
	"github.com/yetone/magpie/internal/notices"
	"github.com/yetone/magpie/internal/oldname"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/sessions"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/settingsapi"
	"github.com/yetone/magpie/internal/update"
	"github.com/yetone/magpie/internal/usage"
)

// cliBehind is the terminal's magpie command when it's a copied file rather
// than the installer's link — a copy can't follow updates (#531's lesson) —
// told once, and only until the user dismisses it for this version. The
// check is a bare Lstat: telling a *stale* copy from a current one would
// mean running the old binary, and `magpie version` isn't read-only — it
// migrates the user's settings first, with the old build's migrations.
// "" when the command is the link or absent, this isn't the Mac, or the
// advice was dismissed for this version.
func cliBehind() string {
	cliBehindOnce.Do(func() {
		cli := update.CopiedCLI()
		if cli == "" {
			return
		}
		if cliQuiet() {
			return
		}
		cliBehindMu.Lock()
		cliBehindVal = appdir.Tilde(cli)
		cliBehindMu.Unlock()
	})
	cliBehindMu.Lock()
	defer cliBehindMu.Unlock()
	return cliBehindVal
}

// cliQuiet is whether the advice was dismissed for this version; the
// dismiss is kept per version, so the next app update asks once more.
// cliQuietFile holds the version it was dismissed at.
const cliQuietFile = "cli-behind-quiet"

func cliQuiet() bool {
	b, err := os.ReadFile(filepath.Join(settings.Dir(), cliQuietFile))
	return err == nil && strings.TrimSpace(string(b)) == Version
}

// setCLIQuiet dismisses the advice until the next version.
func setCLIQuiet() error {
	if err := os.MkdirAll(settings.Dir(), 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(settings.Dir(), cliQuietFile), []byte(Version+"\n"), 0o644)
}

// cliBehindRoutes serves the advice's "Hide until the next version".
func cliBehindRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/cli-behind/quiet", func(rw http.ResponseWriter, r *http.Request) {
		if err := setCLIQuiet(); err != nil {
			fail(rw, err)
			return
		}
		cliBehindMu.Lock()
		cliBehindVal = "" // kept away until the next version; the Once already ran
		cliBehindMu.Unlock()
		rw.WriteHeader(http.StatusNoContent)
	})
	// Settings' Command line: what `magpie` runs in each shell, and this
	// app's put there when asked (update.AddCLI); shell names the one whose
	// profile gets ~/.local/bin
	mux.HandleFunc("GET /api/cli", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, update.ReadCLI())
	})
	// Settings › About's Open-source licenses: the notices this binary
	// carries (notices.Text, THIRD_PARTY_NOTICES)
	mux.HandleFunc("GET /api/notices", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, map[string]string{"text": notices.Text})
	})
	mux.HandleFunc("POST /api/cli", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Shell string `json:"shell"`
			Tidy  bool   `json:"tidy"` // take Downloads and the Desktop off PATH (update.TidyCLI)
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		add := func() (*update.CLI, error) { return update.AddCLI(in.Shell) }
		if in.Tidy {
			add = update.TidyCLI
		}
		v, err := add()
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, v)
	})
}

var cliBehindOnce = new(sync.Once) // a var so tests can ask again
var cliBehindMu sync.Mutex         // the dismiss handler writes cliBehindVal while state() reads it on other goroutines
var cliBehindVal string

// Version is the build's version string, shown in Settings.
var Version = "dev"

// Windows is what the API needs from the host application.
type Windows interface {
	HidePanel()
	// ShowMain opens the full page in the browser at the requested view.
	ShowMain(view string)
	Quit()
	// OpenURL hands a link to the system browser. The error is the browser's
	// not starting, which a sign-in shows with its link (#2043).
	OpenURL(url string) error
	// OpenFolder shows a folder in the system file manager.
	OpenFolder(path string) error
	// ChooseFolder asks for a folder in the system's picker: "" when the
	// user cancels it.
	ChooseFolder(title string) (string, error)
	// Copy puts text on the system clipboard, which the page's own
	// navigator.clipboard can't always reach from inside the app.
	Copy(text string) bool
	// SetTextSize adjusts the panel and its contents to the saved zoom.
	SetTextSize(percent int)
}

type fieldJSON struct {
	Key     string         `json:"key"`
	Label   string         `json:"label"`
	Value   string         `json:"value"`
	Options []agent.Option `json:"options"`
	// List is, in place of Options, which of the state's OptionLists the
	// field offers, from 1 (shareOptions); 0 when Options is its own
	List int `json:"list,omitempty"`
	// Unserved are the user's routing groups a model field that offers
	// groups doesn't, each with why (provider.UnservedGroups): its
	// picker shows them, not to be picked
	Unserved []unservedJSON `json:"unserved,omitempty"`
	// Wire: it connects the agent and says nothing of what a new session
	// starts on (agent.Field.Wire)
	Wire          bool `json:"wire,omitempty"`
	ClientDefault bool `json:"clientDefault,omitempty"`
	// Setting is a plugin agent's own setting's row (agent.Field.Setting)
	Setting *settingJSON `json:"setting,omitempty"`
	// Gone is the user's pick a sync took off the field, its model no
	// longer given to the agent (agent.Field.Gone), for the row to say
	Gone string `json:"gone,omitempty"`
}

// settingJSON is how the Settings box draws a plugin agent's own setting:
// its words as the plugin gives them, by language too, its kind, its
// default as the field's value is written, the file and key path it is in,
// and its options.
type settingJSON struct {
	Type     string                    `json:"type"`
	Label    string                    `json:"label"`
	Labels   map[string]string         `json:"labels,omitempty"`
	Hint     string                    `json:"hint,omitempty"`
	Hints    map[string]string         `json:"hints,omitempty"`
	Default  string                    `json:"default"`
	Advanced bool                      `json:"advanced,omitempty"`
	File     string                    `json:"file"`
	Path     string                    `json:"path"`
	Options  []agentplug.SettingOption `json:"options,omitempty"`
}

// unservedJSON is a routing group a model field doesn't offer: its value
// as the field would take it, and why it isn't offered.
type unservedJSON struct {
	Value string   `json:"value"`
	Label string   `json:"label"`
	Icons []string `json:"icons,omitempty"`
	Ref   string   `json:"ref"`
	Why   string   `json:"why"`
	// Pick: the gateway serves it, only the agent's lists leave it out;
	// picked, it is put back in them (provider.ShowFor) and set
	Pick bool `json:"pick,omitempty"`
}

// chosenInJSON is agent.Agent.ChosenIn: where in the app its file is
// chosen, the file's whole path (Path is shortened with ~, which a file
// picker on Windows doesn't read), and the key typed there. Say: what is
// wrong instead (agent.Chosen.Say), Mark how the row draws it, with no file
// to choose again: the app still sends the plain word it was given before
// ("wait"), or there is no key to give ("bad").
type chosenInJSON struct {
	Where string `json:"where"`
	Path  string `json:"path"`
	Key   string `json:"key"`
	Say   string `json:"say,omitempty"`
	Mark  string `json:"mark,omitempty"`
}

// chosenInOf is c of the agent whose file is at path, as the row has it.
func chosenInOf(path string, c agent.Chosen) *chosenInJSON {
	switch {
	case c.Err != nil:
		return &chosenInJSON{Where: c.Where, Say: c.Say, Mark: "bad"}
	case c.Old:
		return &chosenInJSON{Where: c.Where, Key: c.Key, Say: c.Say, Mark: "wait"}
	}
	return &chosenInJSON{Where: c.Where, Path: path, Key: c.Key}
}

type agentJSON struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Icon         string            `json:"icon"`
	Path         string            `json:"path"`
	Website      string            `json:"website,omitempty"`
	Description  string            `json:"description,omitempty"`
	Descriptions map[string]string `json:"descriptions,omitempty"`
	Fields       []fieldJSON       `json:"fields"`
	// Own: the user's own settings of the agent's (agent.Field.Own,
	// Claude Code's permission mode), apart from Fields so no picker on
	// its row draws them: agentcompact.js folds them under Advanced
	Own []fieldJSON `json:"own,omitempty"`
	// Drift: its config no longer does what magpie set, and how to set it again
	Drift *agent.Drift `json:"drift,omitempty"`
	// Wired: magpie is in its config, which its menu's Disconnect takes out
	Wired bool `json:"wired,omitempty"`
	// Import: an app that takes magpie by its own link (Cindy), and
	// whether it has magpie already; omitted when the app has no status reader
	Import string `json:"import,omitempty"`
	Added  *bool  `json:"added,omitempty"`
	// Launch: the command that starts an agent taking the gateway only
	// from its environment (agy) on magpie, to copy
	Launch string `json:"launch,omitempty"`
	// Typed: what starts it on magpie typed in a new terminal, a function
	// magpie gave the user's shells (agy); the launch is for one open now
	Typed string `json:"typed,omitempty"`
	// Models: how many of the catalog its lists show, for an agent that
	// picks among it (agent_models.go)
	Models *modelCountJSON `json:"models,omitempty"`
	// Menu: its own model menu is the models picked here, no one model to
	// start on (agent.ListsModels): ZCode's, Cursor Private Inference's
	Menu bool `json:"menu,omitempty"`
	// MenuLive: and it takes a change as it runs (agent.MenuLive)
	MenuLive bool `json:"menuLive,omitempty"`
	// NoNames: its own list doesn't name magpie's models as Names in agents'
	// lists says (agent.NoNames), for that setting to say so
	NoNames bool `json:"noNames,omitempty"`
	// Source: what an agent not connected runs on now (agent.Source), and
	// Stale: copies of a connected one still running on the list they
	// started with (agent.Stale), for the line under its name
	Source string `json:"source,omitempty"`
	Stale  int    `json:"stale,omitempty"`
	// StaleCopies: those copies, each with what it is and when it
	// started, for the opened row to say which is left to reopen and how
	StaleCopies []agent.StaleCopy `json:"staleCopies,omitempty"`
	// Limit: what the installed version can't do with magpie (agent.Limit)
	Limit string `json:"limit,omitempty"`
	// AppRestart: its desktop app (Claude Desktop, WorkBuddy) running on
	// what it read before magpie's last change, for the row's Restart
	// (agent.AppBehind)
	AppRestart *agent.AppRun `json:"appRestart,omitempty"`
	// Isolated: Claude Desktop's Claude MegaPie app (#5671), only where it
	// can be (macOS): whether it is on, and the app
	Isolated *agent.DesktopIsolated `json:"isolated,omitempty"`
	// DirectCode is a separate Code folder connection from an older version.
	DirectCode *clientJSON `json:"directCode,omitempty"`
	// Telemetry: the agent's own telemetry to its vendor, where magpie
	// knows the switch for it (agent/telemetry.go)
	Telemetry *agent.TelemetryState `json:"telemetry,omitempty"`
	// Joined: connected with its own models still in its list (Codex
	// signed in with ChatGPT, agent.Agent.Join)
	Joined bool `json:"joined,omitempty"`
	// AppOut: magpie is Codex's provider while the ChatGPT account it is
	// signed in to is used up (agent.Agent.AppOut), which turns the Codex
	// app's ChatGPT side off until the reset
	AppOut *appOutJSON `json:"appOut,omitempty"`
	// UsedUp: Codex stays on the ChatGPT account it is signed in to, as
	// its sign-in ChatGPT keeps it, while that account's allowance is used
	// up: the row says so and when it has room again. A used-up allowance
	// is no sign-out (AGI_on_the_way on X), and nothing switches for it.
	UsedUp *appOutJSON `json:"usedUp,omitempty"`
	// AppBack: magpie gave Codex back its ChatGPT account at the reset
	// and left the Codex app on the app-server it started while magpie
	// was its provider, which shows no account or usage till it restarts
	// (provider.CodexAppBack), for the row's Restart
	AppBack bool `json:"appBack,omitempty"`
	// AppSnag: the Codex app showed its error page after magpie restarted
	// its app-server and magpie couldn't reopen it (provider.CodexAppSnagged)
	AppSnag bool `json:"appSnag,omitempty"`
	// Failover: not connected, yet its requests go through magpie for
	// account failover alone (agent.Agent.FailingOver, #1385)
	Failover bool `json:"failover,omitempty"`
	// Through: not connected, yet on magpie through this app's gateway,
	// which it reads and can't stay off alone (agent.Agent.ThroughApp:
	// agy and the Antigravity app, KorwinTeo on X)
	Through string `json:"through,omitempty"`
	// Runs: the agents whose own settings it runs on, by name, so it
	// switches with them (agent.Agent.Runs: Orca's Codex and Claude
	// Code); Along: what its Disconnect takes off magpie with it
	// (agent.Along), for its ask to say so first (eerttreeeert on X)
	Runs  []string `json:"runs,omitempty"`
	Along []string `json:"along,omitempty"`
	// MenuIn: the agent of the many it runs whose model menu has
	// magpie's models, the others' not (agent.Agent.MenuIn: Paseo's
	// Claude Code); MenuOff: it has that one turned off (#9088)
	MenuIn  string `json:"menuIn,omitempty"`
	MenuOff bool   `json:"menuOff,omitempty"`
	// MenuConnect: that agent's id while it is here and not connected
	// itself (agent.MenuNotOn), so its models answer /login until it is;
	// the row says so and connects it (BoYanZh on Discord)
	MenuConnect string `json:"menuConnect,omitempty"`
	// ChosenIn: where in the app the user chooses the file magpie writes,
	// and the key they type there (agent.Agent.ChosenIn: Infinitary's
	// connection file), for the row to say so with both to copy
	ChosenIn *chosenInJSON `json:"chosenIn,omitempty"`
	// CLIMissing: its settings are here, its CLI isn't (#843), which
	// the row says with none of its settings offered (#2177), and Install
	// another agent offers it again where magpie knows how
	CLIMissing bool               `json:"cliMissing,omitempty"`
	Native     *agent.NativeState `json:"native,omitempty"`
	Command    string             `json:"command,omitempty"`
	// SignIns: the accounts its app has been signed in to, which magpie
	// keeps and signs the app in to again (provider.AppSignIns: WorkBuddy,
	// WorkBuddy AI; Kevendryr on X). Not connected only, as Claude Code's
	// switch is: none when it is.
	SignIns []provider.AppSignIn `json:"signIns,omitempty"`
}

// clientJSON is an agent, or another client the gateway knows, as a
// request from it is drawn.
type clientJSON struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Icon string `json:"icon"`
}

// partlyRead is a provider whose list was read with some of its keys only.
type partlyRead struct {
	Name   string `json:"name"`
	Unread int    `json:"unread"` // of Keys
	Keys   int    `json:"keys"`
}

type stateJSON struct {
	Agents  []agentJSON  `json:"agents"`
	Clients []clientJSON `json:"clients"` // who a request may come from, by id
	Catalog string       `json:"catalog"`
	Notice  string       `json:"notice,omitempty"` // advice after a change, e.g. "restart Codex"
	// Connected is how the 「接入」 switch chose the model the agent starts
	// on, in the answer to agents/connect (agent.Connection)
	Connected *agent.Connection `json:"connected,omitempty"`
	// Added is the row agents/claude-folder made or found, to show
	Added string `json:"added,omitempty"`
	// CLIBehind is the terminal's magpie command, told to the user when
	// it's a copied file rather than the installer's link: a copy can't
	// follow updates (#531's lesson). "" when it's the link or absent, or
	// the advice was dismissed for this version.
	CLIBehind string `json:"cliBehind,omitempty"`
	// ConfigBlocked is the folder this user can't write that keeps magpie
	// from saving its files (a ~/.config sudo left root's), which the
	// window offers to make theirs again; "" when magpie can save
	ConfigBlocked string            `json:"configBlocked,omitempty"`
	Settings      settings.Settings `json:"settings"`
	// GatewayMode is whether magpie web's own page is in gateway mode as
	// this read finds it (stateGatewayMode); nil for the app's windows and
	// a page another magpie serves
	GatewayMode *bool `json:"gatewayMode,omitempty"`
	// GatewayWhy is why it is on (gatewaymode.Decide's), "" while off
	GatewayWhy string `json:"gatewayWhy,omitempty"`
	// FX is the dollar-to-yuan rate the cny currency choice shows costs at,
	// here too (not only in settingsJSON) so a cost drawn before the reader
	// ever opens Settings already converts, if cny was chosen last time.
	FX fxJSON `json:"fx"`
	// Unlisted are the models kept for routing groups, which the pickers
	// don't offer: a filter that finds one of them says why it isn't there
	Unlisted []unlistedJSON `json:"unlisted,omitempty"`
	// KeptToAgent are the models of the providers that only switch their
	// agent's sign-in (provider.KeptToAgent), which no picker offers: a
	// filter that finds one says why, with a way to the provider
	KeptToAgent []keptJSON `json:"keptToAgent,omitempty"`
	// Recovered are magpie's files a crash left unreadable (all zero,
	// #1505) that were read from their last good generation: the page
	// tells the user once each
	Recovered []lastgood.Note `json:"recovered,omitempty"`
	// Moved is what was moved off the name magpie, until the user has seen it
	Moved *oldname.Moved `json:"moved,omitempty"`
	// Migrate: something is still under the old name, and the user wasn't
	// asked in this run
	Migrate bool `json:"migrate,omitempty"`
	// NetFS are magpie's folders on NFS, SMB or another network
	// filesystem, where its SQLite files can be corrupted (netfs.Magpie,
	// Linux only; kitemoon_X on X): the page tells the user once
	NetFS []netfs.Mount `json:"netfs,omitempty"`
	// Last: this is the state kept from the last read (laststate.go), for
	// the page to draw while the fresh one is read
	Last bool `json:"last,omitempty"`
	// Served is how many models magpie serves, groups left out: the Get
	// started card's first step ("add a model source") is done once
	// there is one, agents found or not
	Served int `json:"served"`
	// GatewayOther is a magpie of another version serving the gateway in
	// this one's place, which the Agents page says (gateway_older.go)
	GatewayOther *gatewaySkew `json:"gatewayOther,omitempty"`
	// GatewayHeld: the program that has the gateway's port when this magpie
	// couldn't listen on it, as far as it could be read (gateway.PortHeld)
	GatewayHeld *gateway.PortHeld `json:"gatewayHeld,omitempty"`
	Gateway     string            `json:"gateway,omitempty"`
	// Fetching: a plugin's account offers the models from before its
	// sign-in or the plugins changed while they are listed again
	// (provider.PluginListsComing); the page reads again until they are
	// in, an open model picker with them (#8562)
	Fetching bool `json:"fetching,omitempty"`
	// OptionLists are the fields' option lists, each once, that a field's
	// List names (shareOptions), as indexes into Options, where each option
	// is once: with real accounts 13 agents' model pickers offered the same
	// 51KB catalog, 650KB of a 690KB state, beside a few models of their
	// own. Last of the fields: writeStateJSON writes them after the rest.
	OptionLists [][]int32       `json:"optionLists,omitempty"`
	Options     []*agent.Option `json:"options,omitempty"`
}

// unlistedJSON is a model of a provider kept for routing groups, and the
// groups ("group/<id>") it is used through, none when it is in no group.
type unlistedJSON struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Provider string   `json:"provider"`
	Icon     string   `json:"icon,omitempty"`
	Groups   []string `json:"groups"`
	// Grouped: its provider lists the models in no group, and this one is
	// left to those that have it (provider.LeftToGroups)
	Grouped bool `json:"grouped,omitempty"`
}

// unlistedModels lists provider.Unlisted for the page.
func unlistedModels() []unlistedJSON {
	es := provider.Unlisted()
	if len(es) == 0 {
		return nil
	}
	in, left := provider.MemberGroups(), provider.LeftToGroups("")
	out := make([]unlistedJSON, 0, len(es))
	set := settings.Shared() // Model IDs as names, read once for the list
	for _, e := range es {
		gs := in[e.ID]
		if gs == nil {
			gs = []string{}
		}
		out = append(out, unlistedJSON{ID: e.ID, Name: e.Shown(&set), Provider: e.Provider.Shown(), Icon: e.Provider.Icon, Groups: gs, Grouped: len(left[e.ID]) > 0})
	}
	return out
}

// keptJSON is a model of a provider kept to its agent's own sign-in, and
// that agent, as a message names it (Provider.KeptAgentName).
type keptJSON struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Provider   string `json:"provider"`
	ProviderID string `json:"providerId"`
	Icon       string `json:"icon,omitempty"`
	Agent      string `json:"agent"`
}

// keptModels lists provider.KeptToAgent for the page.
func keptModels() []keptJSON {
	var out []keptJSON
	set := settings.Shared() // Model IDs as names, read once for the list
	for _, e := range provider.KeptToAgent() {
		out = append(out, keptJSON{ID: e.ID, Name: e.Shown(&set), Provider: e.Provider.Shown(), ProviderID: e.Provider.ID, Icon: e.Provider.Icon, Agent: e.Provider.KeptAgentName()})
	}
	return out
}

// fxJSON is a USD→CNY rate as the UI shows it: the number a cost is
// multiplied by, when it was last learned (unset for Fallback, never
// learned from anywhere), and whether that's stale — the Settings page's
// currency row puts these in its tooltip.
type fxJSON struct {
	Rate  float64    `json:"rate"`
	At    *time.Time `json:"at,omitempty"`
	Stale bool       `json:"stale"`
}

// currentFX is the rate known now, never waited for: a stale one is asked
// for behind it and shown on the next look (#541: the state waited up to
// 4s on the network after each TTL, at every morning's start-up).
func currentFX() fxJSON {
	r := fx.Soon()
	out := fxJSON{Rate: r.CNYPerUSD, Stale: r.Stale()}
	if !r.At.IsZero() {
		at := r.At
		out.At = &at
	}
	return out
}

// settingsJSON is the Settings page: the two choices plus the facts it shows.
type settingsJSON struct {
	settings.Settings
	Archive archiveJSON `json:"archive"`
	Version string      `json:"version"`
	Dir     string      `json:"dir"`     // where magpie keeps its files, as shown
	Gateway string      `json:"gateway"` // the local endpoint
	// Builtins are the built-in plugins: each one's switch, whether it
	// runs and what of it is in use (builtins.go)
	Builtins []builtinJSON `json:"builtins"`
	// PublicURL is MAGPIE_PUBLIC_URL while other machines are let in
	// (shared, or MAGPIE_ADDR on the network): where they reach the
	// gateway, shown beside the local address agents here are pointed at
	// (#1551)
	PublicURL string `json:"publicURL,omitempty"`
	// PublicKind is gateway.URLKind's of PublicURL: "local" (a private
	// network's address), "internet", or "" for a name; the page names
	// it by that, not as public whatever it is
	PublicKind string `json:"publicKind,omitempty"`
	// MAGPIE_ADDR, when it sets the gateway's address over Settings' port
	AddrEnv string `json:"addrEnv,omitempty"`
	// MAGPIE_ALLOW_IPS, when it sets the allow list over Settings', and
	// the list it sets; OnNetwork: MAGPIE_ADDR listens on the network, so
	// the list is shown even while sharing is off
	AllowIPsEnv     string   `json:"allowIPsEnv,omitempty"`
	AllowIPsFromEnv []string `json:"allowIPsFromEnv,omitempty"`
	OnNetwork       bool     `json:"onNetwork,omitempty"`
	// InContainer: magpie runs in a container, where MAGPIE_ADDR on the
	// network is how its port is published at all
	InContainer bool `json:"inContainer,omitempty"`
	// Dir is the data folder beside a portable magpie (#508)
	Portable bool `json:"portable,omitempty"`
	// OldFolder: something is still under the name magpie (About)
	OldFolder bool `json:"oldFolder,omitempty"`
	// Log is the log the desktop app writes (applog), as shown; "" for a
	// magpie writing none (magpie web)
	Log string `json:"log,omitempty"`
	// Rekeyed is what an agent beyond loopback, given the sharing key,
	// couldn't be set again with when sharing changed (agent.Rekey), or
	// any agent when a key was asked of this computer's (agent.SetKeyHere)
	Rekeyed string `json:"rekeyed,omitempty"`
	// NoAccountsEnv is MAGPIE_NO_ACCOUNTS set, which keeps account
	// discovery off for this run whatever Settings has (#1535)
	NoAccountsEnv bool `json:"noAccountsEnv,omitempty"`
	// whether the page is in gateway mode and why (gatewayMode); Web says
	// it is served by magpie web, where the mode can be set
	GatewayOn  bool   `json:"gatewayOn,omitempty"`
	GatewayWhy string `json:"gatewayWhy,omitempty"`
	// GatewayPaused: the user paused the gateway (gatewaypause.go)
	GatewayPaused bool `json:"gatewayPaused,omitempty"`
	Web           bool `json:"web,omitempty"`
	// the proxy vendor requests go through now, and where it came from:
	// settings, environment, system, off or none
	// SavedProxies are the named proxies, without their passwords
	SavedProxies []savedProxyJSON `json:"proxies"`
	ProxyNow     string           `json:"proxyNow"`
	ProxySource  string           `json:"proxySource"`
	// whether magpie opens at login: the system's record, not a setting;
	// LoginAllow, the record is there but the user switched it off in
	// System Settings › Login Items, which is where it's allowed again
	Login      bool `json:"login"`
	LoginAllow bool `json:"loginAllow,omitempty"`
	// the GitHub token the library asks GitHub with, masked, and where it
	// is from ("settings", GITHUB_TOKEN or GH_TOKEN); never the token
	GitHubTokenMask string `json:"githubTokenMask,omitempty"`
	GitHubTokenFrom string `json:"githubTokenFrom,omitempty"`
	// the token set in Settings was refused by GitHub (401): it is still
	// shown, masked, while requests go without a token (#3926)
	GitHubTokenRefused bool `json:"githubTokenRefused,omitempty"`
	// where other machines reach the gateway while it is shared, or
	// MAGPIE_ADDR puts it on the network (OnNetwork)
	LANURLs []string `json:"lanURLs,omitempty"`
	// LANURLs are a container's own addresses, not the host's: the page
	// offers the one it was opened at instead, or says how to set it
	LANContainer bool `json:"lanContainer,omitempty"`
	// where other containers on this host reach the gateway while magpie
	// runs in one (gateway.ContainerHostURL)
	LANContainerHost string `json:"lanContainerHost,omitempty"`
	// those of LANURLs at an internet address, which anyone online can
	// reach, not only this network
	LANPublic []string `json:"lanPublic,omitempty"`
	// when the Codex warm-up last started an account's window
	// and the Claude warm-up
	ClaudeWarmed *time.Time `json:"claudeWarmed,omitempty"`
	// the ChatGPT accounts signed in, each of which can have a daily
	// warm-up time of its own (#957)
	CodexUsers []string `json:"codexUsers,omitempty"`
	// and the Claude accounts, which Warm up now picks from
	ClaudeUsers []string `json:"claudeUsers,omitempty"`
	// the Codexes here that kept the background compaction's table (and
	// its share) out of the config at the last sync: too old for it
	// (before 0.163.0-alpha.8), or of no known version (codex_async.go)
	CodexAsyncHeld []agent.CodexReader `json:"codexAsyncHeld,omitempty"`
	// whether the Codex app read it then, whose own experiment can turn
	// background compaction off in its threads (agent.CodexAsyncApp)
	CodexAsyncApp bool `json:"codexAsyncApp,omitempty"`
	// the keys this machine's Codex config has that Codex reads before
	// Long conversations (model_context_window,
	// model_auto_compact_token_limit; agent.CodexCompactHeld), written
	// as the row names them: "[profiles.p] key = value, ..."
	CodexCompactKeys string `json:"codexCompactKeys,omitempty"`
	// Claude Code's two prompt-cache lifetimes as it reads them
	// (agent.ClaudeCacheValue): the rows beside its compaction in its settings
	ClaudeCache []claudeCacheJSON `json:"claudeCache,omitempty"`
	// ClaudeAttribution: whether Claude Code adds its Co-Authored-By trailer
	// ("on", "off", or "custom" for the user's own text)
	ClaudeAttribution string `json:"claudeAttribution,omitempty"`
	// the magpie model Codex's config runs, when its own window is no
	// larger than Long conversations' threshold: Codex compacts it at 90%
	// of that window (codexWindowUnder)
	CodexWindow *codexRunWindow `json:"codexWindow,omitempty"`
	// FX is the dollar-to-yuan rate the cny currency choice shows costs at
	FX fxJSON `json:"fx"`
}

// loginState is whether magpie opens at login, as the system will act on
// it. A var for the tests: the real one asks the user's own system.
var loginState = autostart.Enabled

// codexRunWindow is a model and the window magpie tells Codex it has.
type codexRunWindow struct {
	Model  string `json:"model"`
	Window int    `json:"window"`
	// Size is Window as the page writes a window (contextsText): 128K, 1M;
	// "n" is its slot in the row's words, which take the struct whole
	Size string `json:"n"`
}

func tokensSize(n int) string {
	switch {
	case n%1_000_000 == 0:
		return strconv.Itoa(n/1_000_000) + "M"
	case n%1000 == 0:
		return strconv.Itoa(n/1000) + "K"
	}
	return strconv.Itoa(n)
}

// codexKeysText names Codex's config keys as the Long conversations row
// shows them, each with its profile and value (agent.CodexCompactKeysText).
func codexKeysText(hs []agent.CodexCompactHold) string { return agent.CodexCompactKeysText(hs) }

// codexWindowUnder is model's window when Long conversations' threshold
// doesn't come below it, so Codex compacts at 90% of the window instead
// (zgjfjfl on Discord, 10-31: a relay's gpt-6-A at 128K, Long
// conversations at 544K, compacting near 128K). Under Full window, or
// with a threshold set on the model or its provider, it is nil: the row
// says what the user chose. A provider's model is looked up at its
// provider alone (ServedEntryOf), a group in the catalog, since this is
// read on every settings read.
func codexWindowUnder(st settings.Settings, model string) *codexRunWindow {
	if model == "" || st.FullContext {
		return nil
	}
	e, ok := provider.ServedEntryOf(model)
	if !ok && strings.HasPrefix(model, provider.GroupPrefix) {
		e, ok = provider.EntryOf(model)
	}
	if !ok || e.Context <= 0 || provider.CompactFor(&st, e, provider.GroupFinder()) > 0 || codexcat.Working(st, e.ID, e.Context) < e.Context {
		return nil
	}
	return &codexRunWindow{Model: model, Window: e.Context, Size: tokensSize(e.Context)}
}

func settingsState() settingsJSON {
	s := settingsJSON{Settings: settings.Load(), Version: Version, Dir: appdir.Tilde(settings.Dir()), Portable: settings.Portable() != "", OldFolder: oldname.Look() != nil, Gateway: gateway.URL()}
	if os.Getenv("MAGPIE_ADDR") != "" {
		s.AddrEnv = gateway.Addr()
	}
	s.Archive = archiveFor(s.Settings)
	s.Log = appdir.Tilde(applog.Current())
	s.Builtins = builtinsState()
	s.OnNetwork = gateway.OnNetwork()
	s.InContainer = s.OnNetwork && gateway.InContainer()
	if list, env := gateway.AllowIPs(); env {
		s.AllowIPsEnv, s.AllowIPsFromEnv = os.Getenv(gateway.AllowIPsEnv), list
	}
	if s.LAN || gateway.OnNetwork() {
		s.PublicURL = gateway.PublicURL()
		s.PublicKind = gateway.URLKind(s.PublicURL)
	}
	s.Web = webPage.Load()
	s.GatewayOn, s.GatewayWhy = gatewayMode(s.Web)
	s.GatewayPaused = GatewayPaused()
	s.LANKey = "" // the retained credential belongs on disk, not in UI state
	// the GitHub token, masked, and where the library's requests take one
	// from: Settings, or the environment variable named
	own := strings.TrimSpace(s.GitHubToken)
	s.GitHubToken = ""
	if tok, from := library.GitHubToken(); tok != "" {
		s.GitHubTokenMask, s.GitHubTokenFrom = provider.Mask(tok), from
	} else if _, refused := ghtoken.SettingsRefused(); refused && own != "" {
		// a refused token set here is still the user's: shown as refused,
		// not as if none were set, while requests go without one (#3926)
		s.GitHubTokenMask, s.GitHubTokenFrom, s.GitHubTokenRefused = provider.Mask(own), "settings", true
	}
	s.FX = currentFX()
	s.ProxyNow, s.ProxySource = netproxy.Describe()
	s.Settings.Proxies, s.SavedProxies = nil, savedProxies() // passwords stay on disk
	s.NoAccountsEnv = settings.AccountDiscoveryOff() && !s.NoAccountDiscovery
	login := loginState()
	s.Login, s.LoginAllow = login != autostart.Off, login == autostart.NeedsAllowing
	if s.LAN || s.OnNetwork {
		s.LANURLs, s.LANContainer = gateway.LANURLs(), gateway.ContainerAddrs()
		s.LANContainerHost = gateway.ContainerHostURL()
		s.LANPublic = gateway.PublicURLs(s.LANURLs)
	}
	s.ClaudeWarmed = latest(provider.ClaudeWarmed())
	s.CodexUsers, s.ClaudeUsers = loginUsers("codex"), loginUsers("claude")
	s.CodexAsyncHeld, s.CodexAsyncApp = agent.CodexAsyncHeld(), agent.CodexAsyncApp()
	s.CodexCompactKeys = codexKeysText(agent.CodexCompactHeld(""))
	s.ClaudeCache = claudeCacheState()
	s.ClaudeAttribution = agent.ClaudeAttribution("")
	s.CodexWindow = codexWindowUnder(s.Settings.ForAgent("codex"), agent.CodexModel(""))
	return s
}

// latest is the latest of ts, nil when there is none.
func latest(ts map[string]time.Time) *time.Time {
	var out *time.Time
	for _, t := range ts {
		if out == nil || t.After(*out) {
			out = &t
		}
	}
	return out
}

// assetTypes are the page's own files' types. The file server takes them
// from Windows' registry, which another program may have changed — an SVG
// served as something else draws no icon.
var assetTypes = map[string]string{
	".html": "text/html; charset=utf-8", ".js": "text/javascript; charset=utf-8",
	".mjs": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8",
	".json": "application/json", ".svg": "image/svg+xml", ".png": "image/png",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".ico": "image/x-icon", ".webm": "video/webm", ".mp4": "video/mp4",
	".woff": "font/woff", ".woff2": "font/woff2", ".ttf": "font/ttf",
	".txt": "text/plain; charset=utf-8", ".map": "application/json", ".wasm": "application/wasm",
}

// assetType is the type a file of magpie's own (or a plugin page's) is
// served as, from assetTypes: "" for one it doesn't name.
func assetType(name string) string { return assetTypes[strings.ToLower(path.Ext(name))] }

// servedAs sets name's type on rw before http.ServeContent looks at the name.
// Asked for a type, the mime package reads and parses the system's whole
// table (/etc/apache2/mime.types, ~18,000 allocations) and keeps it for
// good: ~2 MB of an idle tray magpie's live heap, from its first page.
// And the system's table (Windows' registry, which another program may
// have changed) never decides how the page's own files are read.
func servedAs(rw http.ResponseWriter, name string) {
	if t := assetType(name); t != "" && rw.Header().Get("Content-Type") == "" {
		rw.Header().Set("Content-Type", t)
	}
}

// revalidated serves the page's own files to be asked for again each time,
// by their content's hash: an embedded file has no date, so they went out
// with nothing to check them by, and a cache in front of `magpie web` (a
// proxy, a CDN, a tunnel's) could keep an older version's app.js under the
// new index.html after an update: a page without what that version added,
// such as the request archive switch (Jorben on Discord). An unchanged
// file is a 304.
//
// The page itself names each of its scripts and styles with its content's
// hash (app.js?v=…), so a cache that kept a file from before these headers
// were sent, and goes on serving it whatever magpie says now, is never asked
// for it again: a Docker user behind an HTTPS proxy had v0.1.630's page run
// v0.1.582's app.js and routing.js (incognito and a hard refresh alike),
// whose first lines looked for an element the page no longer had, and the
// page was blank under its tabs.
func revalidated(next http.Handler) http.Handler {
	var cache atomic.Pointer[clientPage]
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
		if name == "" {
			name = "index.html"
		}
		if id, _, ok := strings.Cut(strings.TrimPrefix(name, "plugins/"), "/"); strings.HasPrefix(name, "plugins/") && ok && !pageShown(id) {
			http.NotFound(rw, r)
			return
		}
		servedAs(rw, name)
		if serveWords(rw, r, name) {
			return
		}
		lang := ""
		if r.URL.Path == "/" {
			// the page names its words by the language it will read in
			lang = readsIn(r)
			rw.Header().Add("Vary", "Accept-Language")
		}
		sum, page, ok := staticSum(name, lang)
		if !ok {
			next.ServeHTTP(rw, r)
			return
		}
		if r.URL.Path == "/" {
			p := cache.Load()
			if !p.current(sum) {
				p = &clientPage{source: sum}
				p.page = p.activeClients(page)
				p.sum = sha256.Sum256(p.page)
				cache.Store(p)
			}
			sum, page = p.sum, p.page
		}
		rw.Header().Set("ETag", `"`+hex.EncodeToString(sum[:12])+`"`)
		rw.Header().Set("Cache-Control", "no-cache")
		// a file asked for by the address the page names it by, its
		// content's hash, is the same at that address for good: a browser
		// keeps it and doesn't ask again, which a slow link to `magpie web`
		// feels at every load (akic404 on Discord). Another version's hash,
		// or none, is asked for again as before.
		if v := r.URL.Query().Get("v"); v != "" && v == hex.EncodeToString(sum[:6]) {
			rw.Header().Set("Cache-Control", "max-age=31536000, immutable")
		}
		if r.URL.Path == "/" {
			rw.Header().Set("Content-Type", "text/html; charset=utf-8")
			http.ServeContent(rw, r, "index.html", time.Time{}, bytes.NewReader(page))
			return
		}
		next.ServeHTTP(rw, r)
	})
}

// pageFile is a script or stylesheet of the page's own, named in it: one
// of the page's, or of a built-in plugin's under plugins/<id>/.
var pageFile = lazyre.New(`(src|href)="([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*\.(?:js|css))"`)

// versionedPage is the page with each of its own scripts and stylesheets
// named with its content's hash; boot.js, which the API writes, is named
// with the version serving the page instead: a page left open when magpie
// updates itself reloads once its version differs (servedAnew), and a
// browser may answer that reload from its memory cache with the boot.js of
// the version before, whose pageVersion then never matches and reloads for
// ever. The version in its address makes the reload ask for a new one.
// staticSum is the sha256 of a static file, or with lang of the page as
// servedPage names its files, its words in lang alone (spokenPage), and
// that page: made once in a build,
// whose files never change (staticFixed). Each load read every file
// whole and hashed it again, the page's scripts twice, ~17 MB of a page
// load with app.js alone over a megabyte (#2278). ok is false for a file
// that can't be read, which isn't kept.
func staticSum(name, lang string) (sum [32]byte, page []byte, ok bool) {
	key := name
	if lang != "" {
		key = "/" + lang
	}
	if staticFixed {
		if v, hit := staticSums.Load(key); hit {
			a := v.(staticFile)
			return a.sum, a.page, true
		}
	}
	if lang != "" {
		b, err := fs.ReadFile(staticFS(), name)
		if err != nil {
			return sum, nil, false
		}
		page = servedPage(spokenPage(b, lang))
		sum = sha256.Sum256(page)
	} else if at, known := packedSum(name); known && staticFixed {
		// a release's zip says it: the first page load unpacked all of
		// the UI's scripts to hash them, ~70 MB of allocations (#2278)
		return at, nil, true
	} else {
		// hashed as it is read: ReadFile copied each file whole, ~10 MB
		// of the UI's files on a launch's first page load
		f, err := staticFS().Open(name)
		if err != nil {
			return sum, nil, false
		}
		h := sha256.New()
		_, err = io.Copy(h, f)
		f.Close()
		if err != nil {
			return sum, nil, false
		}
		h.Sum(sum[:0])
	}
	if staticFixed {
		staticSums.Store(key, staticFile{sum, page})
	}
	return sum, page, true
}

// staticSums are staticSum's answers by name ("/ja" for the page in ja).
var staticSums sync.Map

type staticFile struct {
	sum  [32]byte
	page []byte
}

type clientPage struct {
	staticFile
	source  [32]byte
	plugins map[string]bool
}

func (p *clientPage) current(source [32]byte) bool {
	if p == nil || p.source != source {
		return false
	}
	for id, active := range p.plugins {
		if active != pageShown(id) {
			return false
		}
	}
	return true
}

var clientTag = lazyre.New(`<(?:script (?:data-)?src|link rel="stylesheet" (?:data-)?href)="([^"?]+)(?:\?[^"]*)?"(?:></script>|>)`)

func (p *clientPage) activeClients(page []byte) []byte {
	p.plugins = make(map[string]bool)
	var disabled bool
	enabled := func(id string) bool {
		active, seen := p.plugins[id]
		if !seen {
			active = pageShown(id)
			p.plugins[id] = active
		}
		return active
	}
	keep := func(name string) bool {
		if path, plugin := strings.CutPrefix(name, "plugins/"); plugin {
			id, _, _ := strings.Cut(path, "/")
			if !enabled(id) {
				disabled = true
				return false
			}
		}
		return true
	}
	out := make([]byte, 0, len(page))
	start := 0
	for _, m := range clientTag.FindAllSubmatchIndex(page, -1) {
		name := string(page[m[2]:m[3]])
		if !keep(name) {
			out = append(out, page[start:m[0]]...)
			start = m[1]
		}
	}
	page = append(out, page[start:]...)
	if !disabled {
		return page
	}
	const marker = `<script type="importmap">`
	at := bytes.Index(page, []byte(marker))
	if at < 0 {
		return page
	}
	at += len(marker)
	end := bytes.Index(page[at:], []byte("</script>"))
	if end < 0 {
		return page
	}
	var m struct {
		Imports map[string]string `json:"imports"`
	}
	if err := json.Unmarshal(page[at:at+end], &m); err != nil {
		return page
	}
	for path := range m.Imports {
		if rest, ok := strings.CutPrefix(path, "./plugins/"); ok {
			id, _, _ := strings.Cut(rest, "/")
			if !enabled(id) {
				delete(m.Imports, path)
			}
		}
	}
	b, _ := json.Marshal(m)
	return append(append(page[:at], b...), page[at+end:]...)
}

// servedPage is the page as it is served: versionedPage's, with an import
// map that names each of the UI's scripts by its content's hash too.
func servedPage(page []byte) []byte {
	page = versionedPage(page)
	m := moduleMap()
	at := bytes.Index(page, []byte("<script"))
	if m == nil || at < 0 {
		return page
	}
	tag := append(append([]byte(`<script type="importmap">`), m...), "</script>\n"...)
	return append(page[:at:at], append(tag, page[at:]...)...)
}

// moduleMap is the page's import map: every script of the UI's, a module
// it imports (import("./appearance.js")) included, by the address with its
// content's hash, which revalidated has a browser keep for good. By their
// bare names, the ~40 modules drawing Settings' rows were each asked for
// again at every load, after the settings, a round trip apiece: on a link
// to magpie web a tab's labels showed tenths of a second before their
// switches and pickers (chen on Discord). A browser without import maps
// asks for the bare names, as before.
func moduleMap() []byte {
	imports := map[string]string{}
	fs.WalkDir(staticFS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".js") {
			return nil
		}
		if sum, _, ok := staticSum(p, ""); ok {
			imports["./"+p] = "./" + p + "?v=" + hex.EncodeToString(sum[:6])
		}
		return nil
	})
	if len(imports) == 0 {
		return nil
	}
	b, err := json.Marshal(map[string]any{"imports": imports})
	if err != nil {
		return nil
	}
	return b
}

func versionedPage(page []byte) []byte {
	return pageFile.ReplaceAllFunc(page, func(m []byte) []byte {
		g := pageFile.FindSubmatch(m)
		if string(g[2]) == "boot.js" {
			return []byte(fmt.Sprintf(`%s="boot.js?v=%s"`, g[1], url.QueryEscape(Version)))
		}
		sum, _, ok := staticSum(string(g[2]), "")
		if !ok {
			return m
		}
		return []byte(fmt.Sprintf(`%s="%s?v=%s"`, g[1], g[2], hex.EncodeToString(sum[:6])))
	})
}

// Handler serves the embedded UI and the JSON API.
// Pages can outlive a gateway restart or open while the gateway is paused.
func Handler(w Windows, gw *gateway.Server) http.Handler {
	tab, desktop := w.(desktopTab)
	mux := http.NewServeMux()
	page := devPage(revalidated(http.FileServer(http.FS(staticFS()))))
	mux.Handle("/", page)
	devRoutes(mux)
	pluginPageRoutes(mux, isWeb(w), gw)
	appearanceRoutes(mux)
	// the app's page closed or hidden: what its pages keep goes soon
	// (awayPage); a write of nothing, so held's Changed passes it by
	mux.HandleFunc("POST /api/page-away", func(rw http.ResponseWriter, r *http.Request) {
		awayPage()
		rw.WriteHeader(http.StatusNoContent)
	})
	// boot.js hands the page the saved language and theme before it paints:
	// they came only with the settings, so the tabs showed English first
	mux.HandleFunc("GET /boot.js", func(rw http.ResponseWriter, r *http.Request) {
		s := settings.Load()
		boot := map[string]any{"lang": s.Lang, "theme": s.Theme, "textSize": s.TextSize, "web": isWeb(w)}
		// and the version that served the page: a browser's page reloads
		// once another answers in its place (visamzh on X), as after its
		// own restart to update (backAsNew)
		boot["version"] = Version
		if desktop {
			boot["desktop"] = true
			boot["desktopOS"] = runtime.GOOS
			if problem := appPageServer.state("").Error; problem != "" {
				boot["sharingError"] = problem
			}
		}
		// and the clock the system shows, 12 or 24 hours, which no webview
		// tells the page (iXerol on X); a browser tab keeps its own
		if !isWeb(w) {
			if hc := systemHourCycle(); hc != "" {
				boot["hourCycle"] = hc
			}
			if loc := systemLocale(); loc != "" {
				boot["locale"] = loc
			}
		}
		if s.Colorblind {
			boot["colorblind"] = true
		}
		if s.ReduceMotion {
			boot["reduceMotion"] = true
		}
		if s.NoBird {
			boot["noBird"] = true
		}
		// and Routing's names left plain words, so the first drawing has
		// no underline to take back (routing/client.js nameLinks)
		if s.NoNameLinks {
			boot["noNameLinks"] = true
		}
		// and the sidebar's groups folded, Plugins' among them, so their
		// pages are away from the first paint (layout.js)
		if f := navFolded(s); len(f) > 0 {
			boot["navFolded"] = f
		}
		// a browser tab keeps its own font choice (fonts.js)
		if !isWeb(w) {
			boot["uiFont"], boot["codeFont"] = s.UIFont, s.CodeFont
		}
		// and whether it is a gateway's page alone (gatewaymode.go), so the
		// pages left out never show
		if on, why := gatewayMode(ownWeb(w)); on {
			boot["gateway"] = true
			boot["gatewayWhy"] = why
		}
		// and the built-in plugins it leaves out (builtins.go), gone
		// before the first paint rather than after the settings come
		list := builtinsState()
		boot["featuresOff"] = builtinsOff(list)
		// and the settings of those the page draws (kernel.js)
		boot["pluginConfig"] = builtinConfig(list)
		boot["look"] = s.Contrast
		b, _ := json.Marshal(boot)
		rw.Header().Set("Content-Type", "text/javascript; charset=utf-8")
		rw.Header().Set("Cache-Control", "no-store")
		out := append(append([]byte("window.bootPrefs = "), b...), ";\n"...)
		if css := lookCSS(s); css != "" {
			c, _ := json.Marshal(css)
			out = append(out, `(function(){var e=document.createElement("style");e.id="lookCSS";e.textContent=`...)
			out = append(append(out, c...), ";document.head.appendChild(e)})();\n"...)
		}
		rw.Write(out)
	})
	fontRoutes(mux, isWeb(w), !fonts.Available, fonts.List)
	mux.HandleFunc("GET /api/state", func(rw http.ResponseWriter, r *http.Request) {
		provider.FetchNewSoon(8 * time.Second)
		// ?last=1: the state kept from the last read, at once (#1519);
		// null when none is kept
		if r.URL.Query().Get("last") == "1" {
			if s, ok := lastKnown(); ok {
				writeJSON(rw, s)
			} else {
				writeJSON(rw, nil)
			}
			return
		}
		s := state()
		s.GatewayMode, s.GatewayWhy = stateGatewayMode(ownWeb(w), len(s.Agents))
		if sum, ok := writeStateJSON(rw, s); ok {
			keepStateSummed(s, sum)
		}
	})
	mux.HandleFunc("POST /api/set", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Agent, Field, Value string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		a, err := agent.Find(in.Agent)
		if err != nil {
			fail(rw, err)
			return
		}
		if agent.DesktopCodeFolder(a) {
			fail(rw, errDesktopCodeManaged)
			return
		}
		f := a.Field(in.Field)
		if f == nil {
			http.Error(rw, "unknown field", http.StatusBadRequest)
			return
		}
		wired := a.Wired()
		linked := agent.LinkedOf(a)
		if err := a.Pick(f.Key, strings.TrimSpace(in.Value)); err != nil {
			fail(rw, err)
			return
		}
		// moved to its other wiring (Codex's applies to): the notice is
		// that one's
		if f.Rewire != nil {
			if now, err := agent.Find(in.Agent); err == nil {
				a = now
			}
		}
		if !wired {
			resumeOnWire(a)
		}
		s := state()
		if a.Notice != nil && (!f.Live || !wired && a.Wired()) {
			s.Notice = a.Notice()
		}
		withLinked(&s, linked)
		writeJSON(rw, s)
	})
	// reapply sets again what magpie set on an agent something else
	// rewrote; keep takes the agent as it is now
	// what drifted, per agent: cheap enough to ask while the window is up,
	// so a config rewritten elsewhere shows without a reload
	mux.HandleFunc("GET /api/drift", func(rw http.ResponseWriter, r *http.Request) {
		out := map[string]*agent.Drift{}
		for _, a := range agent.DetectedIn(heldAgents()) {
			if d := a.DriftShown(); d != nil {
				out[a.ID] = d
			}
		}
		writeJSON(rw, out)
	})
	// the agents' CLIs: their versions and the newest (#202), as far as
	// they're known within a moment — the rest are asked on meanwhile, and
	// pending says to ask again soon
	// the Agents page's refresh: looks for the agents on this machine again,
	// the answers kept a while because asking was slow forgotten (#844)
	mux.HandleFunc("POST /api/agents/rescan", func(rw http.ResponseWriter, r *http.Request) {
		agent.Rescan()
		writeJSON(rw, state())
	})
	mux.HandleFunc("GET /api/agents/cli", func(rw http.ResponseWriter, r *http.Request) {
		clis, pending := agent.CLIs(3 * time.Second)
		writeJSON(rw, map[string]any{"agents": clis, "pending": pending})
	})
	// the updates of agents' CLIs running now, by agent id: the command,
	// the last line it printed and for how long, which a row being
	// updated asks every second (pota on Discord)
	mux.HandleFunc("GET /api/agents/cli/running", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, agent.UpdatesRunning())
	})
	// the agents magpie knows that aren't here, with their vendors' install
	// commands to copy and the package manager found on this machine (#4122)
	mux.HandleFunc("GET /api/agents/install", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, agent.Installs())
	})
	// Aside's explicit offline model write. Normal model changes require its runtime.
	mux.HandleFunc("POST /api/agents/stage/{id}", func(rw http.ResponseWriter, r *http.Request) {
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		var in struct{ Field, Value string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if a.Native == nil || a.Native.Stage == nil {
			fail(rw, fmt.Errorf("this agent does not support staged model settings"))
			return
		}
		value, err := a.Spell(in.Field, in.Value)
		if err != nil {
			fail(rw, err)
			return
		}
		if err := a.Native.Stage(in.Field, value); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	// updates one the way it was installed; what it is afterwards comes
	// back with an error too
	mux.HandleFunc("POST /api/agents/cli/{id}", func(rw http.ResponseWriter, r *http.Request) {
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		c, err := a.UpdateCLI()
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, c)
	})
	// uninstalls the agent's CLI with the package manager that installed
	// it (haha1897 on X), magpie taken out of its config once it is gone;
	// Sessions and other user data stay on disk.
	mux.HandleFunc("POST /api/agents/uninstall/{id}", func(rw http.ResponseWriter, r *http.Request) {
		if isWeb(w) {
			http.Error(rw, "an agent is uninstalled on the computer it runs on", http.StatusForbidden)
			return
		}
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		res, err := a.UninstallCLI()
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, res)
	})
	// quits the agent's desktop app and opens it again, so it reads what
	// magpie wrote: the row's Restart, after the user said yes to it
	// Claude Desktop's Claude MegaPie app on or off (#5671): the app made or
	// taken away, and a Desktop on magpie moved into its folder or back
	mux.HandleFunc("POST /api/settings/desktop-isolated", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		home, _ := os.UserHomeDir()
		if _, err := agent.SetDesktopIsolated(home, in.On); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	// its Code tab's Claude Code on a folder of its own, or back on
	// ~/.claude (#6459): the app made again with the folder or without
	mux.HandleFunc("POST /api/settings/desktop-isolated-claude", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		home, _ := os.UserHomeDir()
		if err := agent.SetDesktopIsolatedClaude(home, in.On); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	// an agent's own telemetry off, or back (agent/telemetry.go)
	mux.HandleFunc("POST /api/agents/telemetry/{id}", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Off bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		if err := a.SetTelemetry(in.Off); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	mux.HandleFunc("POST /api/agents/restart/{id}", func(rw http.ResponseWriter, r *http.Request) {
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 2*time.Minute)
		defer cancel()
		if err := a.RestartApp(ctx); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	// its app signed in to another of the accounts it has been, or one of
	// them forgotten (provider.SwitchAppSignIn: WorkBuddy's own sign-in)
	mux.HandleFunc("POST /api/agents/signin/{id}", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Action, UID string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		var err error
		switch in.Action {
		case "switch":
			err = provider.SwitchAppSignIn(r.PathValue("id"), in.UID)
		case "forget":
			err = provider.ForgetAppSignIn(r.PathValue("id"), in.UID)
		default:
			http.NotFound(rw, r)
			return
		}
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	// what disconnecting an agent changes in its files, line by line, for
	// the dialog asking it (agent.DisconnectPreview); its files when the
	// preview can't be had
	mux.HandleFunc("GET /api/agents/preview/{id}", func(rw http.ResponseWriter, r *http.Request) {
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		exe, err := os.Executable()
		if err != nil {
			fail(rw, err)
			return
		}
		if a.Native != nil {
			plan, err := a.Native.Disconnect()
			if err != nil {
				writeJSON(rw, map[string]any{"error": err.Error()})
				return
			}
			writeJSON(rw, map[string]any{"changes": plan.Preview(), "revision": plan.Revision(a.ID)})
			return
		}
		changes, err := agent.DisconnectPreview(a, exe)
		out := map[string]any{"changes": changes}
		if err != nil {
			out["error"] = err.Error()
		}
		writeJSON(rw, out)
	})
	mux.HandleFunc("POST /api/agents/disconnect-offline/{id}", func(rw http.ResponseWriter, r *http.Request) {
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		if a.Native == nil || a.Native.ExecuteOffline == nil {
			fail(rw, fmt.Errorf("this agent does not support offline disconnect"))
			return
		}
		var in struct {
			Revision string `json:"revision"`
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		plan, err := a.Native.Disconnect()
		if err != nil {
			fail(rw, err)
			return
		}
		if in.Revision == "" || in.Revision != plan.Revision(a.ID) {
			fail(rw, fmt.Errorf("Disconnect preview changed; preview it again"))
			return
		}
		if err := a.Native.ExecuteOffline(plan); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	// another Claude Code: a config folder of its own, ~/.claude-<name>,
	// listed as its own row (claude#<name>). A new one is connected as the
	// claude row is, so it starts on magpie as Claude Code does here; one
	// already there is left as the user has it.
	mux.HandleFunc("POST /api/agents/claude-folder", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		id, created, err := agent.NewClaudeFolder(in.Name)
		if err != nil {
			fail(rw, err)
			return
		}
		var how *agent.Connection
		if created {
			a, err := agent.Find(id)
			if err != nil {
				fail(rw, err)
				return
			}
			if main, err := agent.Find("claude"); err == nil && main.Wired() {
				c, err := a.ConnectHow()
				if err != nil {
					fail(rw, err)
					return
				}
				how = &c
				resumeOnWire(a)
			}
		}
		s := state()
		s.Connected, s.Added = how, id
		writeJSON(rw, s)
	})
	mux.HandleFunc("POST /api/agents/{action}/{id}", func(rw http.ResponseWriter, r *http.Request) {
		a, err := agent.Find(r.PathValue("id"))
		if err != nil {
			fail(rw, err)
			return
		}
		if agent.DesktopCodeFolder(a) && r.PathValue("action") != "disconnect" {
			fail(rw, errDesktopCodeManaged)
			return
		}
		var how *agent.Connection
		var linked agent.Linked
		if act := r.PathValue("action"); act == "connect" || act == "disconnect" {
			linked = agent.LinkedOf(a)
		}
		switch r.PathValue("action") {
		case "reapply":
			err = a.Reapply()
		case "keep":
			a.Keep()
		case "connect":
			var c agent.Connection
			c, err = a.ConnectHow()
			how = &c
			if err == nil {
				resumeOnWire(a)
			}
		case "disconnect":
			// the user's own: what magpie made for it goes too (Leave)
			err = a.Leave()
		default:
			http.NotFound(rw, r)
			return
		}
		if err != nil {
			fail(rw, err)
			return
		}
		s := state()
		if a.Notice != nil {
			s.Notice = a.Notice()
		}
		withLinked(&s, linked)
		s.Connected = how
		writeJSON(rw, s)
	})
	mux.HandleFunc("POST /api/sync", func(rw http.ResponseWriter, r *http.Request) {
		lists, err := provider.RefreshAll(r.Context())
		var unread []string
		var partly []partlyRead
		for _, l := range lists {
			if l.Unread > 0 {
				log.Printf("refresh: %s: %d of %d keys not read: %v", l.ID, l.Unread, l.Keys, l.Err)
				partly = append(partly, partlyRead{l.Name, l.Unread, l.Keys})
			} else if l.Err != nil {
				log.Printf("refresh: %s: %v", l.ID, l.Err)
				unread = append(unread, l.Name)
			}
		}
		if err != nil {
			if len(unread) == len(lists) { // nothing was read: no network, say
				fail(rw, err)
				return
			}
			log.Println("refresh:", err)
			unread = append([]string{"models.dev"}, unread...)
		}
		writeJSON(rw, struct {
			stateJSON
			// Unread names what wasn't read: a provider keeps the list it
			// had, and models.dev's catalog stays the last one
			Unread []string `json:"unread,omitempty"`
			// Partly names the providers of which some keys weren't
			Partly []partlyRead `json:"partly,omitempty"`
		}{state(), unread, partly})
	})
	providerRoutes(mux, w)
	providerGroupRoutes(mux)
	importRoutes(mux)
	usageRoutes(mux, w)
	sharingRoutes(mux, w)
	backupRoutes(mux, w)
	dataFolderRoutes(mux, w)
	restartRoutes(mux, w)
	uninstallRoutes(mux, w)
	archiveRoutes(mux)
	libraryRoutes(mux, w)
	mux.HandleFunc("GET /api/update", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, restartState())
	})
	cliBehindRoutes(mux)
	configRepairRoutes(mux, !isWeb(w))
	gatewayFixRoutes(mux)
	gatewayPauseRoutes(mux)
	gatewayModeRoutes(mux)
	if desktop || !isWeb(w) {
		appPageRoutes(mux, desktop)
	}
	builtinRoutes(mux)
	mux.HandleFunc("GET /api/settings", func(rw http.ResponseWriter, r *http.Request) {
		access.MigrateLegacyLANKeyBestEffort()
		writeJSON(rw, settingsState())
	})
	mux.HandleFunc("POST /api/settings", func(rw http.ResponseWriter, r *http.Request) {
		// read, checked and saved as `magpie settings set` saves (#4745)
		body, err := io.ReadAll(r.Body)
		if err != nil {
			fail(rw, err)
			return
		}
		in, cur, err := settingsapi.Apply(body, isWeb(w))
		if err != nil {
			fail(rw, err)
			return
		}
		if notify := trayEvents().Fonts; notify != nil && (!sameFont(in.UIFont, cur.UIFont) || !sameFont(in.CodeFont, cur.CodeFont)) {
			notify()
		}
		// the bird showing requests in flight, or not, from now
		if notify := trayEvents().Activity; notify != nil && in.TrayNoActivity != cur.TrayNoActivity {
			notify()
		}
		// the cards the menu bar shows, any of them (TrayUsage is only the first),
		// how often, with their logos or not (Claude's or Anthropic's), beside the bird or not, as
		// Windows' icon or not, and
		// with their Pace numbers or not, with magpie's totals' cost or not,
		// which of each subscription's windows, and the language the tooltip
		// is in (yi_time), and the currency its totals' cost is in
		if notify := trayEvents().Usage; notify != nil && (!slices.Equal(settings.Load().TrayUsages, cur.TrayUsages) ||
			in.TrayNoLogos != cur.TrayNoLogos || in.TrayNoBird != cur.TrayNoBird || in.TrayNoNumber != cur.TrayNoNumber ||
			in.TrayNoCost != cur.TrayNoCost || !maps.EqualFunc(in.TrayWindows, cur.TrayWindows, slices.Equal) || in.Lang != cur.Lang || in.ChineseUnits != cur.ChineseUnits ||
			in.Currency != cur.Currency) {
			notify()
		}
		// the tray menu follows the page's language (#301)
		if notify := trayEvents().Menu; notify != nil && in.Lang != cur.Lang {
			notify()
		}
		writeJSON(rw, settingsState())
	})
	// when allowances are read: whenever magpie needs them, or only when
	// the user asks (#1518); claude is Claude's alone (WhiCCX on X). One
	// left out stays as it is.
	mux.HandleFunc("POST /api/settings/quota-reads", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Reads  *string `json:"reads"`
			Claude *string `json:"claude"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		if in.Reads != nil {
			s.QuotaReads = *in.Reads
		}
		if in.Claude != nil {
			s.ClaudeReads = *in.Claude
		}
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// every agent's own telemetry off, over each agent's row (OipsAnthony
	// on X): saved, the agents' files follow at once; an agent that
	// couldn't is named in refused, the switch saved all the same
	mux.HandleFunc("POST /api/settings/agent-telemetry", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Off bool `json:"off"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		var out struct {
			settingsJSON
			Refused string `json:"refused,omitempty"`
		}
		if err := agent.SetTelemetryAll(in.Off); err != nil {
			if settings.Shared().AgentTelemetryOff != in.Off {
				fail(rw, err)
				return
			}
			out.Refused = err.Error()
		}
		out.settingsJSON = settingsState()
		writeJSON(rw, out)
	})
	// whether agents' sign-ins are read and served as subscriptions
	// (#1535): saved, the accounts read before are forgotten at once
	mux.HandleFunc("POST /api/settings/account-discovery", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Off bool `json:"off"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		s.NoAccountDiscovery = in.Off
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		provider.ForgetAccounts()
		writeJSON(rw, settingsState())
	})
	mux.HandleFunc("POST /api/settings/plain-names", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Mode string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetSuffixMode(in.Mode); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether the gateway's /v1/models lists each model by its id without
	// the provider as well (settings.BareModelIDs, love1sbug on X), or
	// with only, by that id alone (BareModelIDsOnly, qQianye on X)
	mux.HandleFunc("POST /api/settings/bare-ids", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On, Only bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetBareIDs(in.On, in.Only); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// the load over which a model its plugin says is busy goes behind
	// the others (settings.BusyLoad, axelburks on Discord): 0 for off
	mux.HandleFunc("POST /api/settings/busy-load", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ At int }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		if s.BusyLoad != in.At {
			s.BusyLoad = in.At
			if err := settings.Save(s); err != nil {
				fail(rw, err)
				return
			}
		}
		writeJSON(rw, settingsState())
	})
	// the Agents page's Get started card put away, or back (GuideHidden)
	mux.HandleFunc("POST /api/settings/guide", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Hidden bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		s.GuideHidden = in.Hidden
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether the names on Routing and Routing groups open their settings
	// (NoNameLinks; chen on Discord, 12-15): Settings › General › Advanced
	mux.HandleFunc("POST /api/settings/name-links", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On *bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if in.On == nil {
			http.Error(rw, `send "on"`, http.StatusBadRequest)
			return
		}
		s, err := settings.LoadChecked()
		if err != nil {
			fail(rw, err)
			return
		}
		s.NoNameLinks = !*in.On
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether a plain open of magpie shows its window (OpenInTray; Alex on
	// Discord): Settings › General › Advanced › Show window when magpie
	// opens, read at the app's next start (plainOpenInTray)
	mux.HandleFunc("POST /api/settings/open-window", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On *bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if in.On == nil {
			http.Error(rw, `send "on"`, http.StatusBadRequest)
			return
		}
		s, err := settings.LoadChecked()
		if err != nil {
			fail(rw, err)
			return
		}
		s.OpenInTray = !*in.On
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether Claude Desktop lists a model of 1M or more once, by its 1M id
	// (settings.DesktopLongest, #1272): it reads the list as it starts
	mux.HandleFunc("POST /api/settings/desktop-longest", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		was := s.DesktopLongest
		s.DesktopLongest = in.On
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		// a model listed by its 1M id leaves the window Claude Code is
		// told for Desktop's others, or joins it (#1458)
		if was != in.On {
			catalog.Touched()
		}
		writeJSON(rw, settingsState())
	})
	// whether Codex and Claude Code are told a model's whole context window
	// or the working one (settings.FullContext): their lists are written
	// again
	mux.HandleFunc("POST /api/settings/full-context", func(rw http.ResponseWriter, r *http.Request) {
		// At, when given, is a threshold to compact at instead, in
		// tokens: 0 is the working window again (#876)
		// Default, with On, is Default window: each model's listed one
		// (settings.DefaultWindow)
		var in struct {
			On, Default bool
			At          *int
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		var err error
		if in.On && in.Default {
			err = provider.SetDefaultWindow()
		} else {
			err = provider.SetFullContext(in.On)
		}
		if err == nil && !in.On && in.At != nil {
			err = provider.SetCompactAt(*in.At)
		}
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// the longest context window any model is told (settings.ContextCap):
	// At 0 takes the cap away; a model's or provider's own window stays
	mux.HandleFunc("POST /api/settings/context-cap", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ At int }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetContextCap(in.At); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether that longest context also holds a window the user set
	// (settings.ContextCapAll)
	mux.HandleFunc("POST /api/settings/context-cap-mode", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ All bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetContextCapAll(in.All); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// an agent's own Long conversations (settings.AgentCompacts): Own
	// false follows the one for every agent again
	mux.HandleFunc("POST /api/settings/agent-compact", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Agent              string
			Own, Full, Default bool
			At                 int
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		var c *settings.AgentCompact
		if in.Own {
			c = &settings.AgentCompact{At: in.At, Full: in.Full, Default: in.Default}
		}
		if err := provider.SetAgentCompact(in.Agent, c); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// where in its window an agent compacts, a percent
	// (settings.AgentCompactPcts): 0 is the agent's own default
	mux.HandleFunc("POST /api/settings/agent-compact-pct", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Agent string
			Pct   int
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetAgentCompactPct(in.Agent, in.Pct); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// the windows one agent is told, apart from every other's
	// (settings.AgentContexts): Contexts replaces them, none takes them away
	mux.HandleFunc("POST /api/settings/agent-contexts", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Agent    string
			Contexts map[string]int
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		a, err := agent.Find(in.Agent)
		if err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetAgentContexts(a.ListsFor(), in.Contexts); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// an agent's own Provider in model names (settings.AgentSuffix): Mode
	// "" follows the one for every agent again
	mux.HandleFunc("POST /api/settings/agent-suffix", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Agent, Mode string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		a, err := agent.Find(in.Agent)
		if err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetAgentSuffix(a.ListsFor(), in.Mode); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// takes out of Codex's config the keys it reads before Long
	// conversations (agent.CodexCompactHeld), on the user's click
	mux.HandleFunc("POST /api/settings/codex-compact-held/drop", func(rw http.ResponseWriter, r *http.Request) {
		if err := agent.DropCodexCompactHolds(""); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// Codex's background compaction (#2490): on or off, and the share of
	// a model's window it starts at (0: Codex's own, 65), written into the
	// config Codex is routed through
	mux.HandleFunc("POST /api/settings/codex-async-compact", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			On      bool
			Percent *int
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		pct := settings.Shared().CodexAsyncCompactPercent
		if in.Percent != nil {
			pct = *in.Percent
		}
		if err := provider.SetCodexAsyncCompact(in.On, pct); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// Settings › Proxy's Test (#2076): the address Cloudflare sees a request
	// from through the proxy in force, and without it
	mux.HandleFunc("POST /api/proxy/check", handleProxyCheck)
	mux.HandleFunc("POST /api/egress/check", handleEgressCheck)
	proxyRoutes(mux)
	// the model each account was answered by (servedcheck.go)
	mux.HandleFunc("POST /api/served/stats", handleServedStats)
	mux.HandleFunc("POST /api/served/check", handleServedCheck)
	// the service tier every request of Codex's goes at (JackyFill on X):
	// "" as Codex asks it, "default" with none, "priority" or "ultrafast"
	mux.HandleFunc("POST /api/settings/codex-service-tier", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Tier string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetCodexServiceTier(in.Tier); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// the Codex client magpie presents to the ChatGPT backend: "" (Codex
	// CLI) or "desktop" (ouhthuo on X)
	mux.HandleFunc("POST /api/settings/codex-client", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Client string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetCodexClient(in.Client); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// OpenAI's Daybreak on a ChatGPT account's requests: "" as each asks,
	// "on" or "off" (IcyLiqu1d on X)
	mux.HandleFunc("POST /api/settings/codex-daybreak", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Daybreak string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetCodexDaybreak(in.Daybreak); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	mux.HandleFunc("POST /api/warm-now", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Agent, User string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.WarmNow(r.Context(), in.Agent, in.User); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, map[string]bool{"ok": true})
	})
	// Warm up all: each of a Codex or Claude agent's accounts in use and not
	// in a window already warmed at once, and what each came to
	mux.HandleFunc("POST /api/warm-all", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Agent string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		rs, err := provider.WarmAll(r.Context(), in.Agent)
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, map[string]any{"results": rs})
	})
	// a Claude account's own daily warm-up time, the same (DD on Discord)
	mux.HandleFunc("POST /api/settings/claude-warm-at", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ User, At, Zone string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetClaudeWarmAt(in.User, in.At, in.Zone); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether a Codex account spends one of its resets by itself once its
	// week is used up, the Usage card's toggle, set on its own
	// a Codex account's auto-use of its resets: at both times, or with When
	// ("week" or "expiring") at that one alone, the other kept (#2078)
	mux.HandleFunc("POST /api/settings/codex-auto-reset", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			User string
			On   bool
			When string
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if strings.TrimSpace(in.User) == "" {
			fail(rw, fmt.Errorf("which ChatGPT account?"))
			return
		}
		set := func() error { return provider.SetCodexAutoReset(in.User, in.On) }
		if in.When != "" {
			set = func() error { return provider.SetCodexAutoResetCase(in.User, in.When, in.On) }
		}
		if err := set(); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// how long before a Codex reset about to run out unused it is spent,
	// for every account with "before one expires" on; 0 is the default
	mux.HandleFunc("POST /api/settings/codex-reset-lead", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Minutes int }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetCodexResetLead(in.Minutes); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// which Codex resets are spent by themselves, by the days they have
	// left: at least Least and at most Most, 0 for no bound (both 0 is
	// every one, the default)
	mux.HandleFunc("POST /api/settings/codex-reset-days", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Least, Most int }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetCodexResetDays(in.Least, in.Most); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// how many hours before a used-up week renews no Codex reset is spent
	// by itself for it, 0 for never (the default; Steve055s on X)
	mux.HandleFunc("POST /api/settings/codex-reset-wait", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Hours int }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := provider.SetCodexResetWait(in.Hours); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether a Codex account spends its credits once its allowance is
	// used up, the Usage card's toggle, set on its own, and with Last
	// whether only after everything else (left as it is when not sent)
	mux.HandleFunc("POST /api/settings/codex-credits", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			User  string
			On    bool
			Last  *bool
			First *bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if strings.TrimSpace(in.User) == "" {
			fail(rw, fmt.Errorf("which ChatGPT account?"))
			return
		}
		// on alone keeps first or last as it was; either said sets it,
		// and one account has one of them
		mode := provider.CreditsOff
		if in.On {
			mode = provider.CreditsOn
			switch was := provider.CodexCreditsMode(in.User); {
			case in.Last != nil && *in.Last:
				mode = provider.CreditsLast
			case in.First != nil && *in.First:
				mode = provider.CreditsFirst
			case in.Last == nil && in.First == nil && (was == provider.CreditsLast || was == provider.CreditsFirst):
				mode = was
			}
		}
		if err := provider.SetCodexCreditsMode(in.User, mode); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// whether a plugin's account spends its vendor's wallet past its plan
	// (Open Design's), the Usage card's Use wallet balance, off unless
	// turned on (provider.SetSpendsWallet)
	mux.HandleFunc("POST /api/settings/plugin-wallet", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Wallet string
			User   string
			On     bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if !provider.WalletPastPlan(in.Wallet) || strings.TrimSpace(in.User) == "" {
			fail(rw, fmt.Errorf("which account?"))
			return
		}
		if err := provider.SetSpendsWallet(in.Wallet, in.User, in.On); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// and a switch a plugin declares for its provider (auth.options, #2038),
	// by the plugin's own provider id, handed to the running host at once
	mux.HandleFunc("POST /api/settings/plugin-option", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Provider string
			Key      string
			On       bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if in.Provider == "" || !pluginOptionKey.MatchString(in.Key) {
			fail(rw, errors.New("no provider or no such option"))
			return
		}
		s := settings.Load()
		s.PluginOptions = maps.Clone(s.PluginOptions)
		if s.PluginOptions == nil {
			s.PluginOptions = map[string]map[string]bool{}
		}
		own := maps.Clone(s.PluginOptions[in.Provider])
		if own == nil {
			own = map[string]bool{}
		}
		own[in.Key] = in.On
		s.PluginOptions[in.Provider] = own
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		// best effort: a host that misses it reads them when it next starts
		ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
		_ = plugin.SetProviderOptions(ctx)
		cancel()
		writeJSON(rw, settingsState())
	})
	mux.HandleFunc("POST /api/settings/text-size", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Size int }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		s.TextSize = in.Size
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		if w != nil {
			w.SetTextSize(in.Size)
		}
		writeJSON(rw, settingsState())
	})
	// the Agents page's order and what it folds away, in magpie's settings
	mux.HandleFunc("POST /api/agents/arrange", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Order, Hidden, Shown []string }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		s.AgentOrder, s.AgentsHidden, s.AgentsShown = in.Order, in.Hidden, in.Shown
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// the Usage page's order of its cards, which the tray panel's Allowances
	// tab follows, cards hidden in Overview, a provider whose cards
	// it shows inside another's (Bound; To "" shows them on their own
	// again), and a name and icon for a client magpie doesn't know (Look,
	// from a request's details; Name "" takes them away), in magpie's
	// settings; one not sent stays as it is
	mux.HandleFunc("POST /api/usage/arrange", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Order       *[]string
			CardsHidden *[]string
			Bound       *struct{ From, To string }
			Look        *struct{ Client, Name, Icon string }
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		s := settings.Load()
		if in.Look != nil {
			m, err := lookClient(s.ClientLooks, in.Look.Client, in.Look.Name, in.Look.Icon)
			if err != nil {
				fail(rw, err)
				return
			}
			s.ClientLooks = m
		}
		if in.Bound != nil {
			m, err := bindUsage(s.UsageBound, in.Bound.From, in.Bound.To)
			if err != nil {
				fail(rw, err)
				return
			}
			s.UsageBound = m
		}
		if in.Order != nil {
			s.UsageOrder = *in.Order
		}
		if in.CardsHidden != nil {
			s.UsageCardsHidden = *in.CardsHidden
		}
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		// the menu bar leaves out what the Overview hides (trayShown): it
		// follows a card hidden or shown again at once
		if notify := trayEvents().Usage; notify != nil && in.CardsHidden != nil {
			notify()
		}
		writeJSON(rw, settingsState())
	})
	mux.HandleFunc("POST /api/settings/login", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		if err := autostart.Set(in.On); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// a key asked of this computer's own callers too (mrchi110108 on X),
	// or no longer: every agent magpie connected is set again with the key
	// it sends now
	mux.HandleFunc("POST /api/settings/localkey", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ On bool }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		rekeyed, err := agent.SetKeyHere(in.On)
		if err != nil {
			fail(rw, err)
			return
		}
		if err := library.KeyHereChanged(); err != nil {
			rekeyed = errors.Join(rekeyed, err)
		}
		out := settingsState()
		if rekeyed != nil {
			out.Rekeyed = rekeyed.Error()
		}
		writeJSON(rw, out)
	})
	// the gateway's port (Magic_zero on Discord), set on its own: it moves
	// the gateway and every agent connected to it
	mux.HandleFunc("POST /api/settings/port", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Port int }
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		res, err := setPort(in.Port)
		if err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, map[string]any{"settings": settingsState(), "port": res})
	})
	// the GitHub token the library's requests to GitHub carry: set, or
	// taken away with ""
	mux.HandleFunc("POST /api/settings/github-token", func(rw http.ResponseWriter, r *http.Request) {
		var in struct {
			Token string `json:"token"`
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
			fail(rw, err)
			return
		}
		tok := strings.TrimSpace(in.Token)
		if strings.ContainsFunc(tok, func(c rune) bool { return c <= ' ' || c == 0x7f }) {
			fail(rw, fmt.Errorf("a GitHub token is one word, without spaces"))
			return
		}
		s := settings.Load()
		s.GitHubToken = tok
		if err := settings.Save(s); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, settingsState())
	})
	// the config folder only: the page names no path, so it can't open others
	mux.HandleFunc("POST /api/settings/reveal", func(rw http.ResponseWriter, r *http.Request) {
		if err := w.OpenFolder(settings.Dir()); err != nil {
			fail(rw, err)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	})
	// the app's log folder (applog), from Settings › About's Log row; the
	// page names no path here either
	mux.HandleFunc("POST /api/settings/log/reveal", func(rw http.ResponseWriter, r *http.Request) {
		path := applog.Current()
		if path == "" {
			fail(rw, errors.New("this MegaPie writes no log file"))
			return
		}
		if err := w.OpenFolder(filepath.Dir(path)); err != nil {
			fail(rw, err)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	})
	// the folder of the reports saved of requests held too long before
	// routing (gateway.HeldDir), from such a request's row on Routing
	mux.HandleFunc("POST /api/gateway/held/reveal", func(rw http.ResponseWriter, r *http.Request) {
		dir := gateway.HeldDir()
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fail(rw, err)
			return
		}
		if err := w.OpenFolder(dir); err != nil {
			fail(rw, err)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	})
	// the agents a quit would cut off, for its question (quitask.go)
	mux.HandleFunc("GET /api/quit", func(rw http.ResponseWriter, r *http.Request) {
		writeJSON(rw, map[string]any{"agents": quitAgents()})
	})
	// the question's Disconnect and quit: the agents put back as Put
	// agents back when quitting puts them, for this quit (quitDisconnect)
	mux.HandleFunc("POST /api/quit/disconnect", func(rw http.ResponseWriter, r *http.Request) {
		if err := quitDisconnect(); err != nil {
			fail(rw, err)
			return
		}
		writeJSON(rw, state())
	})
	mux.HandleFunc("POST /api/window/{action}", func(rw http.ResponseWriter, r *http.Request) {
		switch r.PathValue("action") {
		case "hide":
			w.HidePanel()
		case "main":
			w.ShowMain(mainView(r.URL.Query()))
		case "ask-uninstall":
			if !desktop {
				http.NotFound(rw, r)
				return
			}
			w.ShowMain(UninstallView)
		case "quit":
			// the question's "Don't ask again" (noAsk=1, zhujiu on
			// Discord) is saved before the quit; a save that fails keeps
			// magpie open, saying why
			if r.URL.Query().Get("noAsk") == "1" {
				if err := settings.SetQuitNoAsk(true); err != nil {
					fail(rw, err)
					return
				}
			}
			// the user's Quit asks first while agents are connected
			// (quitask.go); the question's own Quit is now=1
			host := w
			if desktop {
				host = tab.Windows
			}
			if a, ok := host.(quitAsker); ok && r.URL.Query().Get("now") == "" {
				go a.AskQuit()
			} else {
				w.Quit()
			}
		default:
			http.NotFound(rw, r)
			return
		}
		rw.WriteHeader(http.StatusNoContent)
	})
	agentModelsAPI(mux)
	agentsOffAPI(mux)
	remoteAgentsAPI(mux)
	ramAPI(mux)
	speedsAPI(mux)
	modelPriceRoutes(mux)
	if !isWeb(w) || ownWeb(w) {
		devListen(mux)
	}
	return noFramedAPI(held(libraryAccess(mux)))
}

// noFramedAPI turns away a request for /api that no page of the window's
// own makes (apiFramed): a plugin's page in its frame among them.
func noFramedAPI(h http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if apiFramed(r) {
			http.Error(rw, "MegaPie's API answers MegaPie's own window only", http.StatusForbidden)
			return
		}
		h.ServeHTTP(rw, r)
	})
}

// held has a page's reads share one build of the catalog, which every row
// resolving its model rebuilt (provider.Hold): /api/state took 4s with a
// few hundred models. A write shares it too: a save answers with the whole
// state it wrote — every group's members, every model's facts — and that
// was a build per look-up, seconds on a slow disk. The write's own
// catalog.Touched drops what is held as it happens, so the answer is never
// what was read before it, and the request leaves nothing held for the next.
func held(h http.Handler) http.Handler {
	return http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		api := strings.HasPrefix(r.URL.Path, "/api/")
		if api {
			defer provider.Hold()()
			// and the files read, not looked at again for each look-up
			defer filememo.Hold()()
		}
		if strings.HasPrefix(r.URL.Path, "/api/usage") {
			// a page waits on the session files: the warm-up reading
			// them reads at full speed meanwhile
			defer sessions.Ask()()
			// and what the read threw away goes back once the page rests
			defer readingPage()()
			// and collected under GOGC 10 while it runs: a poll's reads
			// allocated ~330 MB to keep ~105 MB, and at the default 100 the
			// heap grew to twice what it kept before a collection, ~320 MB
			// in Activity Monitor during a poll. No memory limit: held as
			// close as what Go held, every poll collected over and over,
			// 5x the CPU.
			defer tightenGC()()
		}
		if r.Method != http.MethodGet && r.Method != http.MethodHead && r.URL.Path != "/api/page-away" && r.URL.Path != "/api/egress/check" && r.URL.Path != "/api/page" {
			// anything that may have written drops what was held, once it
			// has answered with it (a page's word of input writes nothing,
			// nor does a way-out lookup, which Claude's editor makes as it
			// opens and whose result the providers' rows read live: #8072,
			// nor the Plugins page's opening counted, which no list reads:
			// #7605).
			// A GET writes nothing, under /api or not: the page's own
			// files, icons and logos each dropped every provider's, agent's
			// and catalog's lists, ~90 a page open, and the next read
			// built them all again (#2278)
			defer provider.Changed()
			if api {
				// and one from magpie's own window (noFramedAPI), not a
				// plugin's page, is the user's own change, which a list
				// named for the Codex app reaches the running app for at
				// once (ashh on Discord: a provider added or dragged
				// waited for a restart)
				provider.UserAsked()
			}
		}
		h.ServeHTTP(rw, r)
	})
}

// stateSettings is s without the credentials Settings' own read keeps on
// disk (settingsState), for /api/state, which is polled, and the start's
// read of the last one (lastKnown), which puts today's settings in it
func stateSettings(s settings.Settings) settings.Settings {
	s.Proxies, s.LANKey, s.GitHubToken = nil, "", ""
	return s
}

// agentNames are as' names, in order.
func agentNames(as []*agent.Agent) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.Name)
	}
	return out
}

// menuConnect keeps a row's MenuConnect only while that agent is here and
// not connected, as agent.MenuNotOn judges it, from the Wired its own row
// was read with rather than reading its config again on every poll
func menuConnect(rows []agentJSON) {
	wired := make(map[string]bool, len(rows))
	for _, r := range rows {
		wired[r.ID] = r.Wired
	}
	for i, r := range rows {
		if on, here := wired[r.MenuConnect]; !here || on {
			rows[i].MenuConnect = ""
		}
	}
}

// withLinked adds to s's notice what the change to a switched in the
// agents linked to it (agent.Linked: Orca with the Codex it runs)
func withLinked(s *stateJSON, l agent.Linked) {
	if said := l.Said(); said != "" {
		s.Notice = strings.TrimSpace(s.Notice + " " + said)
	}
}

var errDesktopCodeManaged = errors.New("Claude MegaPie manages the Code tab. No separate setup is needed.")

func clientState(clients []*agent.Agent) stateJSON {
	s := stateJSON{Agents: []agentJSON{}, Settings: stateSettings(settings.Shared())}
	s.Clients = make([]clientJSON, 0, len(clients))
	for _, a := range clients {
		s.Clients = append(s.Clients, clientJSON{ID: a.ID, Name: a.Name, Icon: a.Icon})
	}
	// state() is asked for after nearly every click, so the rate — a
	// network fetch once every TTL — is only worth its rare latency when
	// cny is actually chosen; usd never looks at it
	if s.Settings.Currency != "usd" {
		s.FX = currentFX()
	}
	return s
}

func (s *stateJSON) readNotices() {
	s.Recovered = lastgood.Recovered()
	s.Moved = oldname.Unseen()
	s.Migrate = s.Moved == nil && oldname.Offer()
	s.NetFS = netfsMounts()
}

func state() stateJSON {
	all := heldAgents()
	s := clientState(agent.ClientsIn(all))
	s.Catalog = catalog.Source()
	s.Unlisted = unlistedModels()
	s.KeptToAgent = keptModels()
	s.Fetching = provider.PluginListsComing()
	s.CLIBehind = cliBehind()
	s.ConfigBlocked = configBlocked()
	s.Gateway = gateway.URL()
	if served.Load() == nil {
		s.GatewayOther = gatewayOther.Load()
		s.GatewayHeld = gateway.LastHeld()
	}
	for _, e := range provider.Served() {
		if e.Group == "" {
			s.Served++
		}
	}
	detected := agent.DetectedIn(all)
	var directCode *clientJSON
	if i := slices.IndexFunc(all, agent.DesktopCodeFolder); i >= 0 && all[i].Wired() {
		code := all[i]
		if slices.ContainsFunc(detected, func(a *agent.Agent) bool { return a.ID == "claude-desktop" }) {
			directCode = &clientJSON{ID: code.ID, Name: code.Name, Icon: code.Icon}
		} else {
			// Keep Disconnect reachable if Claude Desktop has been uninstalled.
			detected = append(detected, code)
		}
	}
	ranBy := agent.RanBy(detected)
	for _, a := range detected {
		if a.Follow != nil {
			_ = a.Follow()
		}
		vals := a.Values()
		ab := a.About()
		aj := agentJSON{
			ID: a.ID, Name: a.Name, Icon: a.Icon, Path: appdir.Tilde(a.Path),
			Website: ab.Website, Description: ab.Description, Descriptions: ab.Descriptions,
			Fields: agentFields(a, vals), Own: ownFields(a, vals),
		}
		aj.Models = agentModelCount(a, aj.Fields)
		aj.Menu, aj.MenuLive = a.ListsModels, a.MenuLive
		aj.NoNames = a.NoNames
		aj.Drift = a.Drift()
		aj.Wired = a.Wired()
		if a.Limit != nil {
			aj.Limit = a.Limit()
		}
		if aj.Wired {
			aj.StaleCopies = a.StaleCopies()
			aj.Stale = len(aj.StaleCopies)
			aj.Joined = a.Joined != nil && a.Joined()
			if a.AppOut != nil && a.AppOut() {
				aj.AppOut = codexAppOut()
			} else if a.ID == "codex" {
				aj.AppBack = provider.CodexAppBack()
				// on its ChatGPT sign-in (ChatGPT, joined or beside it)
				// with the account used up: said, never switched
				if vals["login"] == "" && (aj.Joined || a.Beside != nil && a.Beside()) && provider.CodexUsedUpKnown() {
					aj.UsedUp = codexUsedUp()
				}
			}
		} else {
			aj.Source = a.Source()
			aj.Failover = a.FailingOver != nil && a.FailingOver()
			if a.ThroughApp != nil {
				aj.Through = a.ThroughApp()
			}
		}
		if a.Runs != nil {
			aj.Runs = agentNames(a.Runs())
		}
		if a.MenuIn != nil && aj.Wired {
			aj.MenuIn, aj.MenuOff = a.MenuIn()
			aj.MenuConnect = agent.MenuOfHere(a) // kept below only if that one isn't connected
		}
		if aj.Wired {
			aj.Along = agentNames(agent.Along(a, ranBy))
		}
		if a.ID == "codex" {
			aj.AppSnag = provider.CodexAppSnagged()
		}
		aj.AppRestart = a.AppBehind()
		if a.ID == "claude-desktop" {
			if iso, ok := agent.DesktopIsolatedHere(); ok {
				aj.Isolated = &iso
				aj.DirectCode = directCode
				// while Claude MegaPie is on, the row's switch wires it
				// alone (desktopSets) and the user's own Desktop stays
				// signed in with Anthropic: the row is Claude MegaPie's.
				// Named Claude Desktop, it read as if their own Desktop
				// had been connected (xMopf7RF on X, 0.1.4111)
				if iso.On {
					aj.Name = desktopiso.Name
				}
			}
		}
		if a.Telemetry != nil {
			// Settings › Privacy & Security's switch for every agent reaches one
			// found since as it is seen
			all := agent.TelemetryAllOff()
			var allErr error
			if all {
				allErr = agent.KeepTelemetryOff(a)
			}
			st, err := a.Telemetry.Get()
			st.All = all
			if allErr != nil && err == nil {
				st.AllError = allErr.Error()
			}
			if err != nil {
				st.Error = err.Error()
			}
			aj.Telemetry = &st
		}
		if a.ChosenIn != nil && aj.Wired {
			aj.ChosenIn = chosenInOf(a.Path, a.ChosenIn())
		}
		if a.Import != nil {
			aj.Import = a.Import()
			if a.Added != nil {
				if added, known := a.Added(); known {
					aj.Added = &added
				}
			}
		}
		if a.Launch != nil {
			aj.Launch = a.Launch()
		}
		if a.Typed != nil && aj.Launch != "" {
			aj.Typed = a.Typed()
		}
		aj.CLIMissing = a.CLIMissing()
		// as agentCommand makes it, Launch asked once
		aj.Command = agentLine(a, aj.Launch, runtime.GOOS)
		if !aj.Wired {
			aj.SignIns = provider.AppSignIns(a.ID)
		}
		if a.Native != nil {
			native := a.Native.Read()
			aj.Native = &native
		}
		s.Agents = append(s.Agents, aj)
	}
	menuConnect(s.Agents)
	s.readNotices()
	return s
}

// signInOpened is a sign-in as it starts, with why its page didn't open in
// the browser: the window then shows the link to open by hand, instead of
// waiting on a page that never opened until the sign-in times out (#2043).
type signInOpened struct {
	provider.SignInState
	OpenError string `json:"openError,omitempty"`
	// LinkOnly is a sign-in whose page magpie didn't open, as the user
	// asked (settings.SignInLinkOnly): the window says to copy its link
	LinkOnly bool `json:"linkOnly,omitempty"`
}

// openSignIn opens an account sign-in's page, unless the user keeps those
// pages to a browser of their own (settings.SignInLinkOnly), and says how
// it went for signInOpened. linkOnly is this sign-in alone kept to its link
// (the window's "Sign in on another computer"), whatever the setting.
func openSignIn(w Windows, st provider.SignInState, linkOnly bool) signInOpened {
	if linkOnly || settings.Shared().SignInLinkOnly {
		return signInOpened{SignInState: st, LinkOnly: true}
	}
	var failed string
	if w != nil && !st.Opened {
		failed = openError(w, st.URL)
	}
	return signInOpened{SignInState: st, OpenError: failed}
}

// mcpSignInOpened is signInOpened for a sign-in to an MCP server.
type mcpSignInOpened struct {
	mcpauth.State
	OpenError string `json:"openError,omitempty"`
	LinkOnly  bool   `json:"linkOnly,omitempty"`
}

// openMCPSignIn is openSignIn for a sign-in to an MCP server: kept to its
// link when the user keeps sign-in pages to a browser of their own
// (settings.SignInLinkOnly), as an account's is. It opened the page in the
// default browser whatever the setting (hkxhkxhkx on X).
func openMCPSignIn(w Windows, st mcpauth.State) mcpSignInOpened {
	if settings.Shared().SignInLinkOnly {
		return mcpSignInOpened{State: st, LinkOnly: true}
	}
	if u, err := url.Parse(st.URL); st.URL != "" && (err != nil || !mcpauth.WebURL(u)) {
		// the server named it: only a web page is handed to the system
		return mcpSignInOpened{State: st, OpenError: "not a web page"}
	}
	return mcpSignInOpened{State: st, OpenError: openError(w, st.URL)}
}

// openError opens url in the browser, and says why it didn't open: "" when
// it did, or when there is no url.
func openError(w Windows, url string) string {
	if url == "" {
		return ""
	}
	if err := w.OpenURL(url); err != nil {
		return err.Error()
	}
	return ""
}

func writeJSON(rw http.ResponseWriter, v any) {
	rw.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(rw).Encode(v)
}

// joinPIDs is pids as "12, 34", for an error's map of strings.
func joinPIDs(pids []int) string {
	s := make([]string, len(pids))
	for i, p := range pids {
		s[i] = strconv.Itoa(p)
	}
	return strings.Join(s, ", ")
}

// agyUnlistedSaid is a refused agy switch when the processes couldn't be
// listed, in an i18n.js key.
const agyUnlistedSaid = "MegaPie couldn't tell whether agy or the Antigravity app is running, so nothing was changed. Try again"

// leftSaid is a change to an agent's files that didn't finish
// (edit.LeftError), in an i18n.js key.
const leftSaid = "The change didn't finish ({detail}): another app saved {file} meanwhile, so MegaPie left it as it is. Try again"

// agyTurnSaid is a refused agy switch while a turn is under way, in an
// i18n.js key.
const agyTurnSaid = "agy or the Antigravity app is in the middle of a turn; switch once it has finished"

// agyRunningSaid is a refused agy switch in an i18n.js key, its pids in
// {pids} (the plugin's among them) and {plugin}. The plugin's agy alone
// needs no quitting: it ends by itself.
func agyRunningSaid(r provider.AgyRunning) string {
	agy := len(r.PIDs) > 0 || len(r.Plugin) > 0 && r.App
	switch {
	case r.App && agy:
		return "Quit the Antigravity app and agy (pid {pids}) first: while they run they keep the account they started on and write it back over a switch. Nothing was changed"
	case r.App:
		return "Quit the Antigravity app first: while it runs it keeps the account it started on and writes it back over a switch. Nothing was changed"
	case len(r.PIDs) > 0:
		return "Quit agy (pid {pids}) first: while it runs it keeps the account it started on and writes it back over a switch. Nothing was changed"
	}
	return "The Antigravity CLI plugin's agy (pid {plugin}) is still on agy's account; it ends by itself within ten minutes, then switch. Nothing was changed"
}

func fail(rw http.ResponseWriter, err error) {
	rw.Header().Set("Content-Type", "application/json")
	// a plugin's options over their limit, a documented one a plugin's
	// page can tell from any other refusal (#5688)
	var bigOptions *plugin.OptionsTooLargeError
	if errors.As(err, &bigOptions) {
		rw.WriteHeader(http.StatusRequestEntityTooLarge)
	} else {
		rw.WriteHeader(http.StatusBadRequest)
	}
	out := map[string]string{"error": err.Error()}
	if bigOptions != nil {
		out["code"], out["said"], out["limit"] = "options_too_large", optionsTooLargeSaid, sizeName(plugin.MaxOptions)
	}
	// a request cut off at its route's limit: said in the reader's
	// language, not Go's "http: request body too large"
	var cut *http.MaxBytesError
	if errors.As(err, &cut) {
		out["code"], out["said"], out["limit"] = "too_large", tooLargeSaid, sizeName(cut.Limit)
	}
	// a plugin version an advisory calls malware, or one that couldn't be
	// checked, said in the reader's language (Stephen_Liam_ on X)
	var mal *plugin.MalwareError
	if errors.As(err, &mal) {
		out["code"], out["said"], out["name"], out["v"], out["url"] = "malware", malwareSaid, mal.Package, mal.Version, mal.URL
	}
	var unchecked *plugin.AdvisoryUnknownError
	if errors.As(err, &unchecked) {
		out["code"], out["said"], out["name"], out["v"] = "advisory_unknown", advisoryUnknownSaid, unchecked.Package, unchecked.Version
		// which source didn't answer and the way it was asked: "npm or
		// GitHub can be reached" alone left a reader whose network works
		// with nothing to go by (gstory on Discord)
		out["detail"] = redactProxyErr(unchecked.Err.Error())
		// the same in parts, for the page to say in the reader's language
		if rs := unchecked.Reasons(); len(rs) > 0 {
			b, _ := json.Marshal(rs)
			out["reasons"] = string(b)
		}
	}
	// npm didn't say what the plugin's newest version is, nor the community
	// repo in its place
	var newest *plugin.NewestUnknownError
	if errors.As(err, &newest) {
		out["code"], out["said"], out["name"] = "npm_unreached", npmUnreachedSaid, newest.Package
		out["detail"] = redactProxyErr(newest.Err.Error())
		out["error"] = redactProxyErr(out["error"])
	}
	// plugins whose registry or repository sent nothing: which ones, and
	// what to try, in the reader's language (#11353)
	if ls := noAnswerLines(err); ls != nil {
		b, _ := json.Marshal(ls)
		out["code"], out["lines"] = "no_answer", string(b)
		out["error"] = redactProxyErr(out["error"])
	}
	// a routing group a setting is on, or a provider a setting is on a model
	// of: which settings, for the page to name as it shows them (#11568)
	var inUse *provider.InUse
	if errors.As(err, &inUse) {
		b, _ := json.Marshal(inUse.Of)
		out["used"] = string(b)
	}
	var unavailable *agent.RuntimeUnavailableError
	if errors.As(err, &unavailable) {
		out["code"] = "runtime_unavailable"
		out["offline"] = string(unavailable.Offline)
	}
	// an app's import link that nothing here opens, or that opens a
	// program which is gone, said in the reader's language
	var noHandler *agent.NoLinkHandlerError
	if errors.As(err, &noHandler) {
		out["code"], out["app"], out["exe"], out["said"] = "no_link_handler", noHandler.App, noHandler.Exe, linkSaid[noHandler.Exe != ""]
	}
	// a save refused because a folder on the way to magpie's own isn't the
	// user's: the window offers to make it theirs again
	if permissionDenied(err) {
		if b := configBlocked(); b != "" {
			out["code"], out["blocked"] = "config_blocked", b
		}
	}
	// a proxy's failure magpie can explain (netproxy.Why), said in the
	// reader's language, Go's words beside it
	var why *netproxy.Why
	if errors.As(err, &why) {
		out["code"], out["why"], out["addr"], out["was"], out["now"] = "proxy_why", why.Why, why.Addr, why.Was, why.Now
		if why.Err != nil {
			out["detail"] = redactProxyErr(why.Err.Error())
		}
	}
	// a remote MCP server whose sign-in magpie never got an answer from:
	// the network, said in the reader's language with the way it went,
	// not Go's words alone (CHENGJIAHEGOXIS on X)
	var unreachable *mcpauth.UnreachableError
	if errors.As(err, &unreachable) {
		out["code"], out["host"], out["proxy"] = "unreachable", unreachable.Host, unreachable.Proxy
		out["detail"] = redactProxyErr(unreachable.Err.Error())
		out["error"] = redactProxyErr(out["error"])
		out["said"] = unreachableSaid[unreachable.Proxy != ""]
	}
	var other *mcpauth.OtherResourceError
	if errors.As(err, &other) {
		out["code"], out["said"], out["host"], out["resource"] = "other_resource", otherResourceSaid, other.Host, other.Resource
	}
	// a switch of agy's sign-in refused while agy or the Antigravity app
	// runs on it (#1908): what runs, said in the reader's language
	var agyRunning *provider.AgyRunning
	if errors.As(err, &agyRunning) {
		out["code"], out["said"], out["pids"], out["plugin"] = "agy_running", agyRunningSaid(*agyRunning), joinPIDs(append(slices.Clone(agyRunning.PIDs), agyRunning.Plugin...)), joinPIDs(agyRunning.Plugin)
	}
	// a Take over of a project's own skill turned down (git keeps it,
	// the library has another by its name): why, in the reader's language
	var refused *library.TakeOverRefused
	if errors.As(err, &refused) {
		out["code"], out["said"], out["name"] = "take_over", refused.Said, refused.Name
	}
	var agyTurn *provider.AgyTurnError
	if errors.As(err, &agyTurn) {
		out["code"], out["said"] = "agy_turn", agyTurnSaid
	}
	var agyUnlisted *provider.AgyUnlistedError
	if errors.As(err, &agyUnlisted) {
		out["code"], out["said"] = "agy_unlisted", agyUnlistedSaid
	}
	// Orca's Disconnect, refused while it is on through the user's own
	// Codex and Claude Code (eerttreeeert on X), said in the reader's
	// language
	var follows *agent.FollowsError
	if errors.As(err, &follows) {
		out["code"], out["said"], out["app"], out["agents"] = "follows", agent.FollowsSaid(len(follows.Agents)), follows.App, strings.Join(follows.Agents, ", ")
		if len(follows.Agents) > 0 {
			out["agent"] = follows.Agents[0]
		}
	}
	// a change to an agent's files that stopped part way, over one the
	// agent saved meanwhile (#11288), said in the reader's language
	var half *edit.LeftError
	if errors.As(err, &half) && half.Err == nil && out["code"] == "" {
		out["code"], out["said"], out["file"] = "left", leftSaid, appdir.Tilde(half.Path)
		home, _ := os.UserHomeDir()
		out["detail"] = strings.ReplaceAll(half.Cause.Error(), home+string(filepath.Separator), "~"+string(filepath.Separator))
	}
	var noModels *agent.NoModelsError
	if errors.As(err, &noModels) {
		out["code"] = "no_models"
		out["agent"] = noModels.Agent
	}
	// magpie has models, and none is left in the agent's lists (#1989)
	var allHidden *agent.AllHiddenError
	if errors.As(err, &allHidden) && !allHidden.Kept {
		out["code"] = "all_hidden"
		out["agent"] = allHidden.Agent
	}
	var signedIn *provider.SignedInError
	if errors.As(err, &signedIn) {
		out["code"], out["agent"], out["user"] = "signed_in", signedIn.Agent, signedIn.User
		if signedIn.Only {
			out["code"] = "signed_in_only"
		}
	}
	if code, said := libGone(err); code != "" {
		out["code"], out["said"] = code, said
	}
	// a skill's download that broke partway, or that the reader stopped
	// (library/download.go), said in the reader's language
	var partway *library.PartwayError
	if errors.As(err, &partway) {
		out["code"], out["said"], out["detail"] = "download_partway", library.PartwaySaid, partway.Err.Error()
	} else if errors.Is(err, library.ErrCancelled) {
		out["code"], out["said"] = "download_cancelled", "Download cancelled"
	}
	// an agent's npm update that needed an administrator
	// and didn't get one, said in the reader's language
	var admin *agent.AdminError
	if errors.As(err, &admin) {
		out["code"], out["agent"], out["prefix"], out["command"], out["via"] = "needs_admin", admin.Agent, admin.Prefix, admin.Command, admin.Via
		if admin.Canceled {
			out["canceled"] = "1"
		} else if admin.Err != nil {
			out["reason"] = admin.Err.Error()
		}
	}
	// an agent's uninstall whose command failed: what it printed, for
	// the sheet to show
	var un *agent.UninstallError
	if errors.As(err, &un) {
		out["code"], out["command"], out["output"] = "uninstall_failed", un.Command, un.Output
	}
	// an update whose command failed or left the CLI as it was: what it
	// printed, for the row's Details
	var up *agent.UpdateError
	if errors.As(err, &up) {
		out["code"], out["command"], out["output"] = "update_failed", up.Command, up.Output
	}
	// a bun this Windows or processor can't run at all: said, with what
	// to do, in the reader's language (zgcwkj on Discord)
	var bun *plugin.BunUnstartableError
	if errors.As(err, &bun) {
		out["code"], out["bun"], out["bunWhy"] = "bun_unstartable", bun.Bun, bun.Why
		out["said"] = bunSaid[bun.Why]
	}
	// a proxy's web page inside the text: its title, said in the reader's
	// language, never the markup
	if what, ok := webPageSaid(out["error"]); ok && out["said"] == "" {
		out["error"], out["said"], out["what"] = "A proxy in front of MegaPie answered, not MegaPie ("+what+")", "A proxy in front of MegaPie answered, not MegaPie ({what})", what
	}
	_ = json.NewEncoder(rw).Encode(out)
}

// loginUsers is agent's accounts signed in, by name, each once.
func loginUsers(agent string) []string {
	var out []string
	for _, l := range provider.Logins(agent) {
		if l.User != "" && !slices.ContainsFunc(out, func(u string) bool { return strings.EqualFold(u, l.User) }) {
			out = append(out, l.User)
		}
	}
	return out
}

// bindUsage is the user's UsageBound with from's cards shown inside to's
// on the Overview, or on their own again when to is "". One level only: a
// provider is not bound to itself, to one bound on, nor while others are
// shown inside its own card.
func bindUsage(m map[string]string, from, to string) (map[string]string, error) {
	from, to = strings.TrimSpace(from), strings.TrimSpace(to)
	if from == "" {
		return nil, fmt.Errorf("no provider to bind")
	}
	out := maps.Clone(m)
	if out == nil {
		out = map[string]string{}
	}
	if to == "" {
		delete(out, from)
		return out, nil
	}
	if to == from {
		return nil, fmt.Errorf("%s can't be shown inside its own card", from)
	}
	if on, ok := out[to]; ok {
		return nil, fmt.Errorf("%s is shown inside %s already", to, on)
	}
	for k, v := range out {
		if v == from {
			return nil, fmt.Errorf("%s shows %s inside its card", from, k)
		}
	}
	out[from] = to
	return out, nil
}

// lookClient is ClientLooks with client given name and icon, or with its
// look taken away for an empty name. A client magpie names itself (a
// known agent, magpie) takes no look, so a name the user gave can never
// stand over a real agent's. "other" takes one: it is every caller magpie
// couldn't tell apart, and a user whose only such caller is one app of
// theirs names it by that (TJHHHH on Discord); its records stay "other".
// The name is cut at 48 characters; the icon is a picture magpie keeps
// (provider.StoreIcon's "file:…") or none.
func lookClient(m map[string]settings.ClientLook, client, name, icon string) (map[string]settings.ClientLook, error) {
	client, name, icon = strings.TrimSpace(client), strings.Join(strings.Fields(name), " "), strings.TrimSpace(icon)
	if client == "" {
		return nil, fmt.Errorf("no client to name")
	}
	if usage.IsAgent(client) || usage.IsAgent(strings.ToLower(client)) || usage.AgentOf(client) == "magpie" || strings.HasPrefix(strings.ToLower(client), "magpie") || strings.HasPrefix(strings.ToLower(client), "megapie") {
		return nil, fmt.Errorf("%s is named by MegaPie", client)
	}
	out := maps.Clone(m)
	if out == nil {
		out = map[string]settings.ClientLook{}
	}
	if name == "" {
		delete(out, client)
		return out, nil
	}
	if r := []rune(name); len(r) > 48 {
		name = strings.TrimSpace(string(r[:48]))
	}
	if icon != "" {
		f := ""
		if name, ok := strings.CutPrefix(icon, "file:"); ok {
			f = provider.IconFile(name)
		}
		if _, err := os.Stat(f); f == "" || err != nil {
			return nil, fmt.Errorf("not an icon MegaPie keeps: %s", icon)
		}
	}
	out[client] = settings.ClientLook{Name: name, Icon: icon}
	return out, nil
}

// bunSaid is what the page says for a bun that can't start, by why: an
// i18n.js key the page's api() puts through t(), kept here so app.js
// carries one line for it, not both sentences
var bunSaid = map[string]string{
	"windows": "Bun, which runs plugins, can't start on this version of Windows: it needs Windows 10 version 1809 or later, or Windows Server 2019 or later. Update Windows to use plugins, or set MAGPIE_BUN to a bun that runs here.",
	"cpu":     "Bun, which runs plugins, can't start on this computer's processor: it needs an x64 processor with SSE4.2 (Intel or AMD from 2008 on; in a virtual machine, a CPU type that passes it through). Run MegaPie on such a processor to use plugins, or set MAGPIE_BUN to a bun that runs here.",
}

// unreachableSaid is what the page says for a remote MCP server magpie
// got no answer from when starting its sign-in, by whether the request
// went through a proxy: an i18n.js key like bunSaid's, with {host},
// {proxy} and {detail} filled from the reply
var unreachableSaid = map[bool]string{
	false: "MegaPie got no answer from {host}, going direct with no proxy, so the sign-in couldn't start. The server's sign-in isn't the problem: the network between this computer and {host} is. Give MegaPie a proxy in Settings › Network and sharing, or try another network, then click Sign in again ({detail})",
	true:  "MegaPie got no answer from {host} through the proxy {proxy}, so the sign-in couldn't start. The server's sign-in isn't the problem: the way to {host} is. Check that the proxy reaches {host}, or pick another in Settings › Network and sharing, then click Sign in again ({detail})",
}

const otherResourceSaid = "The sign-in offered by {host} belongs to {resource}. MegaPie stopped the sign-in. Check the server address with the provider."

// optionsTooLargeSaid and tooLargeSaid are what the page says for a
// plugin's options over plugin.MaxOptions and for a request over its
// route's limit: i18n.js keys like bunSaid's, with {limit} from the reply
const (
	optionsTooLargeSaid = "A plugin's options can be at most {limit}, and these are more"
	tooLargeSaid        = "This is more than MegaPie takes at once ({limit} at most)"
)

// malwareSaid and advisoryUnknownSaid are what the page says for a plugin
// version refused as malware and for one the advisories couldn't be read
// for: i18n.js keys, with {name}, {v} and {detail} from the reply
const (
	malwareSaid         = "{name} v{v} is flagged as malware, so MegaPie won't install it or switch it on. Treat a computer that installed or ran it as compromised: change its keys and passwords from another computer"
	advisoryUnknownSaid = "Couldn't check {name} v{v} against the malware advisories, so it wasn't installed. Try again when npm or GitHub can be reached ({detail})"
)

// npmUnreachedSaid is what the page says for a plugin not installed
// because npm didn't answer: an i18n.js key, a failed move's too
// (provider.installFailed)
const npmUnreachedSaid = "MegaPie couldn't reach npm to install the plugin. Check the network or proxy, then try again."

// noAnswerSaid is what the page says for plugins not installed or updated
// because the host they come from sent nothing, by whether that is a git
// repository's (plugin.NoAnswerError; i18n.js keys).
var noAnswerSaid = map[bool]string{
	false: "{names} couldn't be downloaded: {host} didn't answer. Check the network or proxy, or change the npm registry under Discover, then try again.",
	true:  "{names} couldn't be downloaded: {host} didn't answer. Check the network or proxy, then try again.",
}

// noAnswerLines is err as the lines the page says one under another: a
// sentence of noAnswerSaid with its names and host, or an error's own
// words. nil when no host was silent.
func noAnswerLines(err error) []map[string]string {
	errs := []error{err}
	if many, ok := err.(interface{ Unwrap() []error }); ok {
		errs = many.Unwrap()
	}
	var out []map[string]string
	silent := false
	for _, e := range errs {
		var na *plugin.NoAnswerError
		if !errors.As(e, &na) {
			out = append(out, map[string]string{"error": redactProxyErr(e.Error())})
			continue
		}
		silent = true
		out = append(out, map[string]string{"said": noAnswerSaid[na.Git], "names": strings.Join(na.Plugins, ", "), "host": na.Host})
	}
	if !silent {
		return nil
	}
	return out
}

// sizeName is n bytes as a limit is said: 64 KiB, 1 MiB.
func sizeName(n int64) string {
	switch {
	case n >= 1<<20 && n%(1<<20) == 0:
		return strconv.FormatInt(n>>20, 10) + " MiB"
	case n >= 1<<20:
		return strconv.FormatFloat(float64(n)/(1<<20), 'f', 1, 64) + " MiB"
	case n >= 1<<10:
		return strconv.FormatInt(n>>10, 10) + " KiB"
	}
	return strconv.FormatInt(n, 10) + " bytes"
}

// linkSaid is what the page says for an app's import link that nothing
// here opens, by whether it names a program that is gone: an i18n.js key
// like bunSaid's, with {app} and {exe} filled from the reply
var linkSaid = map[bool]string{
	false: "Nothing on this computer opens {app}'s links, so {app} didn't open: open {app} once or install it again, then click Add MegaPie again",
	true:  "Nothing on this computer opens {app}'s links, so {app} didn't open: open {app} once or install it again, then click Add MegaPie again ({exe})",
}

// appOutJSON is Codex on magpie while its ChatGPT account is used up: the
// account, when it has room again (zero when the reading doesn't say), and
// whether a Codex app is left on the account, its app-server not
// restarted (provider.CodexAppStuck), for the user to reopen it.
type appOutJSON struct {
	User  string     `json:"user,omitempty"`
	Until *time.Time `json:"until,omitempty"`
	Stuck bool       `json:"stuck,omitempty"`
}

func codexAppOut() *appOutJSON {
	o := codexUsedUp()
	o.Stuck = provider.CodexAppStuck()
	return o
}

// codexUsedUp is the ChatGPT account Codex is signed in to, used up, and
// when it has room again, as last read.
func codexUsedUp() *appOutJSON {
	o := &appOutJSON{}
	for _, l := range provider.Logins("codex") {
		if l.Active {
			o.User = l.User
		}
	}
	if u := provider.CodexOutUntil(); !u.IsZero() {
		o.Until = &u
	}
	return o
}
