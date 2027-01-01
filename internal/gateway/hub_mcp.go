package gateway

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/tooldefaults"
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// The MCP hub (#2679): with the Library's switch on, magpie is the one MCP
// server an agent is given, at HubMCPPath<agent>, and it hands each call
// on to the Library server behind it, as Composio does. Its tools are
// those of the Library servers ticked for that agent, each named
// <server>__<tool>; the servers themselves (a command started once for
// every agent, a URL reached with magpie's sign-in) are the library's to
// run (library/mcp_hub.go). It is guarded as
// magpie's other MCP servers are (serveMCP), and each call is held to the
// calling gateway key's limit (reserveFor). Tools only, for now: no
// resources or prompts.

// HubMCPPath is where the hub is served, the agent's id after it.
const HubMCPPath = "/mcp/magpie/hub/"

// HubProjectSep separates an agent ID from the project key used for skill lookup.
const HubProjectSep = "~"

// HubAgentOf is the agent's id of a hub address's agent, without a
// project's key.
func HubAgentOf(agent string) string {
	id, _, _ := strings.Cut(agent, HubProjectSep)
	return id
}

// HubMCPAll is the hub for any other app (Cursor, VS Code, a script): one
// address with every server in the Library, ticked for an agent or not.
// It is the agent "" to Hub.
const HubMCPAll = "/mcp/magpie/hub"

// HubTool is one tool a Library server lists, as the hub gives it.
type HubTool struct {
	Server string // the Library server's name
	Tool   string // the tool's name on that server
	// Spec is the tool as the server listed it: its description,
	// inputSchema and the rest go to the agent as they are, its name
	// replaced
	Spec map[string]json.RawMessage
	// Roots: the server writes into the agent's project (magpie-image),
	// so a call is made with the agent's folders (HubCaller)
	Roots bool
	// Client: the server wants the caller's name (_meta["magpie/client"],
	// without workspace roots): another magpie's MCP router bridge, or a
	// custom server that opted in with PassClient (#10906)
	Client bool
	// Wait is how long a call of it waits for the server: the call
	// timeout the server has in the Library, 0 for hubCallWait
	Wait time.Duration
}

// HubCaller is who a call of a Roots tool is for: the folders the agent
// said are its, as file URIs (none for an agent on another machine, whose
// folders aren't here), and its User-Agent's product, the name the
// server's own requests go under.
//
// Session identifies a caller behind another router.
//
// Base is the address a caller on another computer reaches the gateway
// at (mcpBase: MAGPIE_PUBLIC_URL, else the Host it called), "" for
// one on this computer: Magpie Artifacts' links are made at it, as a
// link to 127.0.0.1 opens nowhere but here (#7890). It names an address
// in an answer and decides nothing.
type HubCaller struct {
	Roots   []string
	Client  string
	Session string
	Base    string
}

// The _meta keys a call of magpie's image server carries its caller in:
// the roots, a list of file URIs (an empty one when the agent has none
// here), and the client; and the one its result says the model it drew
// with in (provider/model), for the hub's row of the call.
const (
	HubRootsMeta  = "magpie/roots"
	HubClientMeta = "magpie/client"
	HubModelMeta  = "magpie/model"
	// HubSessionMeta identifies the caller of a remote router.
	HubSessionMeta = "magpie/session"
	// HubBaseMeta is the _meta key a call of Magpie Artifacts carries
	// HubCaller.Base in, for a caller on another computer
	HubBaseMeta = "magpie/base"
)

type hubCallerKey struct{}

// WithHubCaller is ctx carrying caller c.
func WithHubCaller(ctx context.Context, c HubCaller) context.Context {
	return context.WithValue(ctx, hubCallerKey{}, c)
}

// HubCallerOf is the caller a hub call's ctx carries.
func HubCallerOf(ctx context.Context) HubCaller {
	c, _ := ctx.Value(hubCallerKey{}).(HubCaller)
	return c
}

// HubPrimitives is an optional extension implemented by MCP hubs that forward
// MCP resource and prompt RPCs (resources/list, resources/read, prompts/list,
// prompts/get) in addition to tool calls.
type HubPrimitives interface {
	Request(ctx context.Context, agentID, server, method string, params json.RawMessage) (json.RawMessage, error)
}

// Library provides the MCP services configured for this gateway.
type Library interface {
	ServeRun(http.ResponseWriter, *http.Request, string)
	ToolDefaults(string) *tooldefaults.Server
	// Changes closes when tools change in this process. Changes made by
	// other processes are observable through Version.
	Changes() <-chan struct{}

	// On is whether the Library's switch is on: off, the hub lists no
	// tool and runs none
	On() bool
	ForAgent(agent string) HubView
	// Stop ends every server the hub started
	Stop()
	// Maintain releases servers and idle sessions while the gateway serves.
	Maintain(context.Context)
	// Version changes whenever a list the hub gives may have: a server
	// added, edited, removed or ticked, the switch, a server's tools
	// listed other than before. The hub's event stream (hubEvents) tells
	// its clients their tools changed when it does.
	Version() string
}

// HubView binds discovery and dispatch to one agent's assignments for one RPC.
type HubView interface {
	Servers() []HubServer
	Tools(ctx context.Context, servers ...string) []HubTool
	Call(ctx context.Context, server, tool string, args json.RawMessage) (json.RawMessage, error)
	Skills() []HubSkill
}

type hubRequest struct {
	agent string
	view  HubView
}

func (s *Server) hubFor(agent string) hubRequest {
	q := hubRequest{agent: agent}
	if s.Library != nil && s.Library.On() {
		q.view = s.Library.ForAgent(agent)
	}
	return q
}

// HubServer is a server behind the hub as an agent is told of it: About
// is what it is for, "" when magpie doesn't know.
type HubServer struct {
	Name, About string
	// Title is the name the server gives itself (initialize's
	// serverInfo.title), "" when it gives none: another magpie's router
	// says "Magpie MCP hub · <its name>"
	Title string
	// Tools are its tools as it last listed them, each with what its
	// description says first; Known is whether magpie has listed them for
	// the server as it is now
	Tools []HubToolNote
	Known bool
	// HereOnly limits servers acting as the local user to callers here.
	HereOnly bool
	// Program: the server is a program run on this computer, with the
	// user's rights (a command, or a tools plugin), not an HTTP server
	// elsewhere. A gateway key held to some models, accounts or a spend
	// limit isn't given it from another computer; a key for MCP servers
	// only, held to no model, is (hubVisitor).
	Program bool
	// Settings: the server is MegaPie's own settings one, which a held
	// gateway key (heldKey) is refused at its own address (settingsMCP).
	// It is reached from here with MegaPie's own key, so it is held back
	// here too.
	Settings bool
	// Client: the server receives _meta["magpie/client"] (without workspace
	// roots): another magpie's router bridge or a PassClient server (#10906)
	Client bool
	// Wait is how long a call of its tools waits for it, as HubTool's
	Wait time.Duration
}

// HubVisitor is who a hub request is from, for what it is given of the
// servers behind it (HubServer's HereOnly, Program and Settings): Away,
// another computer, a tunnel or a web page; Held, from there by a gateway
// key held to some models, accounts or a spend limit; Guest, from anywhere
// by a key that is someone else's to use (heldKey). Any other caller on
// this computer is given every server. Key identifies a visitor from
// another computer.
type HubVisitor struct {
	Away, Held, Guest bool
	Key               string
}

// heldBack is what keeps s from v, one of hubHeldWhys' kinds, "" when v is
// given it.
func (v HubVisitor) heldBack(s HubServer) string {
	switch {
	case v.Away && s.HereOnly:
		return "here"
	case v.Guest && s.Settings:
		return "settings"
	case v.Away && v.Held && s.Program:
		return "program"
	}
	return ""
}

// Gives is whether v is given s.
func (v HubVisitor) Gives(s HubServer) bool { return v.heldBack(s) == "" }

// Refusal is what v is told of the server s, after its name: that it isn't
// given it, why, and what would let it through; "" when it is given it.
func (v HubVisitor) Refusal(s HubServer) string {
	kind := v.heldBack(s)
	if kind == "" {
		return ""
	}
	return "isn't given to this caller. " + hubHeldSay(kind, 1)
}

type hubVisitorKey struct{}

// WithHubVisitor is ctx a hub request of v.
func WithHubVisitor(ctx context.Context, v HubVisitor) context.Context {
	return context.WithValue(ctx, hubVisitorKey{}, v)
}

// HubVisitorOf is who ctx's hub request is from; a ctx with none (the
// gateway's own calls) is this computer's.
func HubVisitorOf(ctx context.Context) HubVisitor {
	v, _ := ctx.Value(hubVisitorKey{}).(HubVisitor)
	return v
}

// hubVisitor is who r is from (HubVisitor).
func hubVisitor(r *http.Request) HubVisitor {
	away := !local(r) || hubFromPage(r)
	held := access.Caller(r.Context())
	guest := heldKey(held)
	if held.ModelsOff() {
		// a key for MCP servers only (ifitscolorful on X) is held to no
		// model, not to some: no limit of its models is there for a
		// program to slip past, and its MCP list holds it to servers
		held.Models = nil
	}
	v := HubVisitor{Away: away, Held: away && nativeHeld(held), Guest: guest}
	if !local(r) && !hubFromPage(r) {
		v.Key = access.Caller(r.Context()).KeyID
	}
	return v
}

// hubFromPage: a hub request is a web page's. The hub takes POST only, and a
// browser puts Origin on every POST (null under a no-referrer policy), puts
// Sec-Fetch-Site on it from a page it trusts, and sends a Mozilla/ agent
// always, none of which a page's script can take off. Sec-Fetch-Mode alone
// is not a page's mark: Node's fetch, which Alma's MCP client uses, sends
// it on every request with no Origin (the Alma report, chang_lochuan on X),
// and a page sends it only with an Origin as well, which this judges.
// Everything else fromBrowser reads stays as it was (heap, memory, join…).
// An Electron app's own fetch (Electron's net.fetch, PI-Desktop) carries
// Chromium's Mozilla/ agent and Sec-Fetch-Site: none, which it can't take
// off, and no Origin: from this computer, with the hub key magpie wrote
// into its entry (HubKey), which no page can know, it isn't a page. An
// Origin is a page's with the key too.
func hubFromPage(r *http.Request) bool {
	if r.Header.Get("Origin") != "" {
		return true
	}
	if r.Header.Get("Sec-Fetch-Site") == "" && !strings.HasPrefix(r.UserAgent(), "Mozilla/") {
		return false
	}
	return !hubKeyed(r)
}

// RouterHeader marks a request of magpie's own router to another magpie's
// (FromRouter). Its value is the routers the request has come through,
// each one's catalog.Self(), comma-separated (RouterVia); an older magpie
// sends "1".
const RouterHeader = "X-Magpie-Router"

// hubHopsMax is the most routers a request may have come through: past it,
// routers that each have the next behind them have come round (one an
// older magpie sends on with "1" too).
const hubHopsMax = 8

type fromRouterKey struct{}

// WithRouter is ctx a request of another magpie's router, which came
// through the routers via (RouterHeader's).
func WithRouter(ctx context.Context, via ...string) context.Context {
	return context.WithValue(ctx, fromRouterKey{}, append([]string{}, via...))
}

func FromRouter(ctx context.Context) bool {
	_, on := ctx.Value(fromRouterKey{}).([]string)
	return on
}

// RouterVia is RouterHeader's value for a request this magpie's router
// sends on for the request of ctx: the routers ctx's came through, then
// this one.
func RouterVia(ctx context.Context) string {
	via, _ := ctx.Value(fromRouterKey{}).([]string)
	if len(via) > hubHopsMax {
		via = via[len(via)-hubHopsMax:]
	}
	return strings.Join(append(slices.Clone(via), catalog.Self()), ",")
}

// routerVia is the routers RouterHeader says r came through.
func routerVia(r *http.Request) []string {
	var via []string
	for _, v := range strings.Split(r.Header.Get(RouterHeader), ",") {
		if v = strings.TrimSpace(v); v != "" {
			via = append(via, v)
		}
	}
	return via
}

// routerLoop is whether a request that came through the routers via has
// come round: this router is one of them (a server in the Library at this
// magpie's own /mcp/magpie/hub, JiasongShao on X: each list asked the
// router again, without end, until threads and memory ran out), or more
// routers than hubHopsMax.
func routerLoop(via []string) bool {
	return len(via) > hubHopsMax || slices.Contains(via, catalog.Self())
}

const errHubLoop = "This is MegaPie's own MCP router, reached through itself: a server in MegaPie's Library points back at the router (an address under " + HubMCPAll + "), directly or through another MegaPie's. It gives nothing to itself, so the loop ends here; remove that server in MegaPie's Library → MCP."

// hubLoopCall answers a request of the router to itself (routerLoop): no
// server, no tool, and why.
func hubLoopCall(m mcpMessage) (any, map[string]any) {
	switch m.Method {
	case "initialize":
		return map[string]any{
			"protocolVersion": mcpVersion(m),
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "magpie", "title": "MegaPie MCP hub", "version": Version},
			"instructions":    errHubLoop,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "tools/list":
		return map[string]any{"tools": []any{}}, nil
	case "tools/call":
		return toolResult(errHubLoop, true), nil
	}
	return nil, map[string]any{"code": -32601, "message": "method not found: " + m.Method}
}

// hubServersOf are the servers behind agent's tools, as the request of
// ctx is given them.
func (q hubRequest) hubServersOf(ctx context.Context) []HubServer {
	// a copy: the hub's own list isn't cut
	ss := slices.Clone(q.view.Servers())
	v, who := HubVisitorOf(ctx), access.Caller(ctx)
	ss = slices.DeleteFunc(ss, func(s HubServer) bool {
		ok, _ := who.MCPServer(s.Name)
		return !v.Gives(s) || !ok
	})
	for i, sv := range ss {
		// a key held to some tools of a server is told of those only
		if _, every := who.MCPServer(sv.Name); !every {
			ss[i].Tools = slices.DeleteFunc(slices.Clone(sv.Tools), func(n HubToolNote) bool { return !who.MCPAllows(sv.Name, n.Name) })
		}
	}
	return ss
}

// hubHeld are the servers behind agent's tools that the request of ctx
// isn't given (Passings_z on X: a held key from the host of a Docker
// magpie was given 54 of 157 tools and told nothing): their names by what
// keeps them back (hubHeldWhys); keyMCP counts those the calling key may
// not use, without naming them.
type hubHeld struct {
	names  map[string][]string
	keyMCP int
}

func (q hubRequest) hubHeldOf(ctx context.Context) hubHeld {
	h := hubHeld{names: map[string][]string{}}
	v, who := HubVisitorOf(ctx), access.Caller(ctx)
	for _, s := range q.view.Servers() {
		if ok, _ := who.MCPServer(s.Name); !ok {
			h.keyMCP++
		} else if kind := v.heldBack(s); kind != "" {
			h.names[kind] = append(h.names[kind], s.Name)
		}
	}
	return h
}

// hubHeldNames is names for a line, cut at a name to about 160 characters.
func hubHeldNames(names []string) string {
	out := names[0]
	for i, n := range names[1:] {
		if runeLen(out)+runeLen(n) > 160 {
			return out + " and " + strconv.Itoa(len(names)-1-i) + " more"
		}
		out += ", " + n
	}
	return out
}

// hubHeldKinds are what keeps a server from a visitor, in the order they
// are told.
var hubHeldKinds = []string{"program", "here", "settings"}

// hubHeldWhys is why servers of a kind are held back, as one sentence for
// one server and one for several, each saying what lets them through.
var hubHeldWhys = map[string][2]string{
	"program": {
		"It runs as a program on the computer MegaPie runs on, and this caller's gateway key, from another computer, has a model, account or spend limit. A key with no such limit, or a connection from that computer, is given it.",
		"They run as programs on the computer MegaPie runs on, and this caller's gateway key, from another computer, has a model, account or spend limit. A key with no such limit, or a connection from that computer, is given them.",
	},
	"here": {
		"It acts as the user of the computer MegaPie runs on, so only a caller on that computer is given it.",
		"They act as the user of the computer MegaPie runs on, so only a caller on that computer is given them.",
	},
	// as the server's own address says it
	"settings": {
		"T" + heldSettings[1:] + ".",
		"T" + heldSettings[1:] + ".",
	},
}

func hubHeldSay(kind string, n int) string {
	if n == 1 {
		return hubHeldWhys[kind][0]
	}
	return hubHeldWhys[kind][1]
}

// say is a line for each kind of server held back, "" when none is.
func (h hubHeld) say() string {
	var out []string
	for _, kind := range hubHeldKinds {
		if names := h.names[kind]; len(names) > 0 {
			out = append(out, "Not given to this caller: "+hubHeldNames(names)+". "+hubHeldSay(kind, len(names)))
		}
	}
	if h.keyMCP == 1 {
		out = append(out, "This gateway key may use only some MCP servers here; 1 more is left out.")
	} else if h.keyMCP > 1 {
		out = append(out, "This gateway key may use only some MCP servers here; "+strconv.Itoa(h.keyMCP)+" more are left out.")
	}
	return strings.Join(out, "\n")
}

// hubHeldWhy is why a tools/call of name isn't run for the request of ctx,
// when name is a tool of a server held back from it (hubHeld): "" when it
// isn't one.
func (q hubRequest) hubHeldWhy(ctx context.Context, name string) string {
	v, who := HubVisitorOf(ctx), access.Caller(ctx)
	for _, s := range q.view.Servers() {
		tool, ok := strings.CutPrefix(name, hubServerPrefix(s.Name))
		if !ok || tool == "" {
			continue
		}
		if ok, _ := who.MCPServer(s.Name); !ok {
			return keyMCPServerRefused(who, s.Name)
		}
		if why := v.Refusal(s); why != "" {
			return "the MCP server " + s.Name + " " + why
		}
	}
	return ""
}

// HubToolNote is one tool of a server behind the hub, as the instructions
// name it: its name on that server, and the first clause of its
// description.
type HubToolNote struct{ Name, About string }

// The hub's budgets: tools/list waits for the servers this long (a server
// still starting is left out, and listed once it has), and a call this
// long, under the 60s an MCP client waits for an answer, for the agent to
// be told which server didn't answer rather than its own timeout. A
// server with a call timeout of its own in the Library is waited for
// that long instead (hubWait), and the agents magpie gives the hub are
// given a timeout past it where their config takes one
// (library.hubServerFor).
var (
	hubListWait = 40 * time.Second
	hubCallWait = 50 * time.Second
)

// HubCallWait is how long the hub waits for a call of a server with no
// call timeout of its own.
func HubCallWait() time.Duration { return hubCallWait }

// HubListWait is how long the hub's tools/list waits for the servers.
func HubListWait() time.Duration { return hubListWait }

// hubWait is how long a call of a server whose own call timeout is d
// waits: d, else hubCallWait.
func hubWait(d time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return hubCallWait
}

// hubLate is why a call of a server whose own call timeout is d ended
// unanswered: the wait it ran out of, and where a longer one is set.
func hubLate(d time.Duration) string {
	if d > 0 {
		return "it didn't answer in " + hubSecs(d) + ", the call timeout it has in MegaPie's Library"
	}
	return "it didn't answer in " + hubSecs(hubCallWait) + "; a longer call timeout can be given to it in MegaPie's Library → MCP, under Advanced"
}

// hubSecs is d in seconds, as the Library's call timeout is set (300s,
// not 5m0s); a wait under a second, a test's, as it is.
func hubSecs(d time.Duration) string {
	if d >= time.Second && d%time.Second == 0 {
		return strconv.FormatInt(int64(d/time.Second), 10) + "s"
	}
	return d.String()
}

// hubBody matches the largest built-in server reachable through the hub
// (artifactsMCPBody for 64 MiB inline publishes, #10471; visionMCPBody for
// 32 MiB inline images).
const hubBody = 96 << 20

const errHubOff = "MegaPie's MCP hub is off, so it runs no server's tools: turn it on in MegaPie's Library → MCP"

// An empty MCP list grants all servers locally, never remote access.
func remoteHubAllowed(r *http.Request, who access.Identity) bool {
	if r.URL.Path != HubMCPAll || !sharedWith(r) || !settings.Ref().LAN {
		return false
	}
	return who.KeyID != "" && len(who.MCP) > 0 && !who.ReadOnly
}

func (s *Server) hubMCP(w http.ResponseWriter, r *http.Request) {
	agent := r.PathValue("agent")
	if r.Method == http.MethodGet && strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
		if mcpServes(w, r, "MegaPie's MCP hub", hubServerName) {
			s.hubEvents(w, r)
		}
		return
	}
	if r.Header.Get(RouterHeader) != "" {
		via := routerVia(r)
		if routerLoop(via) {
			serveMCP(w, r, "MegaPie's MCP hub", "magpie", 4<<20, func(_ *http.Request, m mcpMessage) (any, map[string]any) {
				return hubLoopCall(m)
			})
			return
		}
		r = r.WithContext(WithRouter(r.Context(), via...))
	}
	r = r.WithContext(WithHubVisitor(r.Context(), hubVisitor(r)))
	serveMCP(w, r, "MegaPie's MCP hub", "magpie", hubBody, func(r *http.Request, m mcpMessage) (any, map[string]any) {
		return s.hubMCPCall(r, agent, m)
	})
}

// hubTool is one tool as the hub names it.
type hubTool struct {
	HubTool
	name string
	// unlisted is one its server didn't list, asked of it all the same
	// (hubToolNamed)
	unlisted bool
}

// hubSep is between a server's name and its tool's in the hub's names.
const hubSep = "__"
const hubToolMax = 64

func hubServerPrefix(server string) string {
	return unsafeToolChars.ReplaceAllString(server, "-") + hubSep
}

// hubNamed names ts <server>__<tool>, in the characters MCP clients take
// and 64 of them at most, a name two would share told apart by a number.
func hubNamed(ts []HubTool) []hubTool {
	out := make([]hubTool, 0, len(ts))
	seen := map[string]bool{}
	for _, t := range ts {
		base := HubToolName(t.Server, t.Tool)
		name := base
		for i := 2; seen[name]; i++ {
			suf := "_" + strconv.Itoa(i)
			name = cutName(base, hubToolMax-len(suf)) + suf
		}
		seen[name] = true
		out = append(out, hubTool{HubTool: t, name: name})
	}
	return out
}

func (q hubRequest) hubTools(ctx context.Context, name string) []hubTool {
	v, kept := HubVisitorOf(ctx), map[string]bool{}
	var servers []string
	for _, s := range q.view.Servers() {
		if !v.Gives(s) {
			kept[s.Name] = true
		}
		// Keep every matching prefix in list order for collisions. A
		// truncated name can lose the separator or part of the prefix.
		if name != "" && len(name) < hubToolMax && strings.HasPrefix(name, hubServerPrefix(s.Name)) {
			servers = append(servers, s.Name)
		}
	}
	ctx, cancel := context.WithTimeout(ctx, hubListWait)
	defer cancel()
	// nor is one the calling gateway key may not use (access.Key.MCP)
	who := access.Caller(ctx)
	ts := slices.Clone(q.view.Tools(ctx, servers...))
	ts = slices.DeleteFunc(ts, func(t HubTool) bool {
		return kept[t.Server] || !who.MCPAllows(t.Server, t.Tool)
	})
	return hubNamed(ts)
}

// hubLineMax is how much of the instructions' first line an agent is sure
// to show its model: Pi shows a server as that line, cut at 250 characters
// (extensions/mcp, MAX_SERVER_DESCRIPTION_CHARS), and an agent that lists
// the router's tools only once they are searched for knows of the servers
// behind it from this line alone (a Pi asked about a GitHub repository
// cloned it instead of asking DeepWiki, 11-01).
const hubLineMax = 250

// hubSayMax is how long the instructions are at most, in characters: half
// the 4096 Claude Code keeps of a server's instructions, so a model given
// several routers reads a few lines of each. The lines that describe each
// server take what the rest leaves.
const hubSayMax = 2000

// hubAbout is the instructions: HubLine, then here (what the router says
// of where it is, when it has a name), then a line for each server with
// what it is for and its tools (hubDetails), then tail, within hubSayMax.
// With no server it is tail, then here.
func hubAbout(ss []HubServer, here, tail string) string {
	if len(ss) == 0 {
		if here != "" {
			return tail + " " + here
		}
		return tail
	}
	out := HubLine(ss) + "\n"
	if here != "" {
		out += here + "\n"
	}
	return out + hubDetails(ss, hubSayMax-runeLen(out)-runeLen(tail)) + tail
}

// hubDetails is a line for each server that magpie knows anything of,
// within room characters in all: its name, its own title, what it is for,
// and its tools, each with the first clause of its description. A line
// too long for its share says its tools by name only, then as many of
// them as fit; the room a short line leaves goes to the others.
func hubDetails(ss []HubServer, room int) string {
	order := make([]int, 0, len(ss))
	full := make([]string, len(ss))
	for i, s := range ss {
		if full[i] = hubServerLine(s, 1<<20); full[i] != "" {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int {
		return runeLen(full[a]) - runeLen(full[b])
	})
	lines := make([]string, len(ss))
	left := room
	for j, i := range order {
		share := left/(len(order)-j) - len("\n")
		if l := hubServerLine(ss[i], share); l != "" {
			lines[i] = l
			left -= runeLen(l) + len("\n")
		}
	}
	var out strings.Builder
	for _, l := range lines {
		if l != "" {
			out.WriteString(l + "\n")
		}
	}
	return out.String()
}

// hubServerLine is s's line in at most room characters: "- name (title):
// what it is for. Tools: name__a (what a does), __b.", "" when magpie
// knows nothing of it or not even its name fits. Its tools are named as
// hubToolsSaid says them: told a server and its tools' own names, a model
// put the two together its own way, tools["memory"].search (cheez_ai on X).
// The title is left out when it only spells the name another way.
func hubServerLine(s HubServer, room int) string {
	head := "- " + s.Name
	if t := oneLine(s.Title); t != "" && hubLetters(t) != hubLetters(s.Name) {
		head += " (" + t + ")"
	}
	about := strings.TrimSuffix(oneLine(s.About), ".")
	if about == "" && len(s.Tools) == 0 {
		return ""
	}
	if runeLen(head)+len(": .") > room {
		return ""
	}
	say := func(about string, tools []string, more int) string {
		var parts []string
		if about != "" {
			parts = append(parts, about)
		}
		switch {
		case len(tools) == 0 && more > 0:
			parts = append(parts, strconv.Itoa(more)+" tools")
		case more > 0:
			parts = append(parts, "Tools: "+strings.Join(tools, ", ")+", and "+strconv.Itoa(more)+" more")
		case len(tools) > 0:
			parts = append(parts, "Tools: "+strings.Join(tools, ", "))
		}
		return head + ": " + strings.Join(parts, ". ") + "."
	}
	names := hubToolsSaid(s)
	described := slices.Clone(names)
	for i, t := range s.Tools {
		if a := hubToolClause(t.About); a != "" {
			described[i] += " (" + a + ")"
		}
	}
	for _, tools := range [][]string{described, names} {
		if l := say(about, tools, 0); runeLen(l) <= room {
			return l
		}
	}
	// too long: what it is for in half the room at most, then as many
	// names as fit, the rest counted
	if about != "" {
		if n := room/2 - runeLen(head) - len(": ."); n < 12 {
			about = ""
		} else {
			about = strings.TrimRight(strings.TrimSuffix(hubCut(about, n), "…"), ".:;")
		}
	}
	for kept := len(names); kept >= 0; kept-- {
		if l := say(about, names[:kept], len(names)-kept); runeLen(l) <= room {
			return l
		}
	}
	if about != "" {
		return hubCut(say(about, nil, 0), room)
	}
	return ""
}

// hubToolsSaid are s's tools as the texts of the router name them: the
// first by the whole name it is called by, <server>__<tool>, the others by
// their part of it, __<tool>, which with the server's part before it is
// theirs (call_tool and run_code take it alone too, hubCallNamed). Every
// request carries these texts, and each name whole would say the server's
// again for each tool.
func hubToolsSaid(s HubServer) []string {
	said := make([]string, len(s.Tools))
	for i, t := range s.Tools {
		said[i] = HubToolName(s.Name, t.Name)
		if i > 0 {
			said[i] = hubToolPart(s.Name, said[i])
		}
	}
	return said
}

// hubToolPart is the tool's part of name, one of server's tools as the hub
// names it, with hubSep before it: __lookup of
// docs__lookup. It is name itself when cutName left no part
// of the tool's.
func hubToolPart(server, name string) string {
	part, ok := strings.CutPrefix(name, unsafeToolChars.ReplaceAllString(server, "-"))
	if !ok || !strings.HasPrefix(part, hubSep) {
		return name
	}
	return part
}

// hubLetters is s's letters and digits, in lower case: "My Docs" is my-docs.
func hubLetters(s string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
}

// hubToolClause is what a tool's description says first, in a few words:
// a router's own "[name] " before it left out, since the line names the
// server already.
func hubToolClause(d string) string {
	d = oneLine(d)
	if strings.HasPrefix(d, "[") {
		if i := strings.Index(d, "] "); i > 0 {
			d = d[i+2:]
		}
	}
	return hubCut(hubClause(d), 80)
}

// oneLine is s with every run of spaces and line breaks one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// HubLine is one line naming the servers behind the hub, each with what
// it is for cut to fit hubLineMax: "" when
// there is none.
func HubLine(ss []HubServer) string {
	if len(ss) == 0 {
		return ""
	}
	const head = "Tools of "
	const room = hubLineMax - len(".")
	short := make([]string, len(ss))
	for i, s := range ss {
		// another magpie's router says "Tools of a (…), b.": the line
		// says "Tools of" once
		short[i] = hubClause(strings.TrimPrefix(oneLine(s.About), head))
	}
	line := func(abouts []string, kept int) string {
		parts := make([]string, 0, kept+1)
		for i, s := range ss[:kept] {
			if abouts[i] != "" {
				parts = append(parts, s.Name+" ("+abouts[i]+")")
			} else {
				parts = append(parts, s.Name)
			}
		}
		if n := len(ss) - kept; n > 0 {
			parts = append(parts, "and "+strconv.Itoa(n)+" more")
		}
		return head + strings.Join(parts, ", ")
	}
	abouts := make([]string, len(ss))
	kept := len(ss)
	for kept > 0 && runeLen(line(abouts, kept)) > room {
		kept--
	}
	// what's left goes to the abouts, the short ones whole, the rest an
	// equal share, cut at a word; a share too small to say anything is none
	left := room - runeLen(line(abouts, kept))
	order := make([]int, 0, kept)
	for i := range kept {
		if short[i] != "" && abouts[i] == "" {
			order = append(order, i)
		}
	}
	slices.SortStableFunc(order, func(a, b int) int { return runeLen(short[a]) - runeLen(short[b]) })
	for j, i := range order {
		share := left/(len(order)-j) - len(" ()")
		if share < 12 {
			continue
		}
		abouts[i] = hubCut(short[i], share)
		left -= runeLen(abouts[i]) + len(" ()")
	}
	return line(abouts, kept) + "."
}

// hubClause is the first part of a description: up to its first comma,
// colon, semicolon or full stop outside brackets, on one line, so another
// magpie's "Tools of a (what a is for, …), b." isn't cut inside a's.
func hubClause(s string) string {
	s = oneLine(s)
	depth := 0
	for i, c := range s {
		switch {
		case c == '(' || c == '[':
			depth++
		case (c == ')' || c == ']') && depth > 0:
			depth--
		case depth == 0 && i > 0 && (c == ',' || c == ':' || c == ';' || c == '.' && strings.HasPrefix(s[i:], ". ")):
			return strings.TrimSuffix(s[:i], ".")
		}
	}
	return strings.TrimSuffix(s, ".")
}

// hubCut is s in at most n characters, cut at a word with an ellipsis.
func hubCut(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	c := string(r[:n-1])
	if i := strings.LastIndex(c, " "); i > 0 {
		c = c[:i]
	}
	return strings.TrimRight(c, " ,") + "…"
}

func runeLen(s string) int { return len([]rune(s)) }

// hubDescribeWait is how long initialize waits for the tools of servers
// magpie hasn't listed yet (one just added, edited or signed in to), to
// name them in its instructions: the agent's tools/list, which comes next,
// waits for the same servers anyway. One not listed by then is named
// without its tools, and with them to the next agent that connects.
var hubDescribeWait = 5 * time.Second

// hubServersFor are the servers behind agent's tools, as the instructions
// describe them, their tools listed first when magpie hasn't yet.
func (q hubRequest) hubServersFor(ctx context.Context) []HubServer {
	ss := q.hubServersOf(ctx)
	if !slices.ContainsFunc(ss, func(s HubServer) bool { return !s.Known }) {
		return ss
	}
	wait, cancel := context.WithTimeout(ctx, hubDescribeWait)
	defer cancel()
	q.view.Tools(wait)
	return q.hubServersOf(ctx)
}

func (s *Server) hubMCPCall(r *http.Request, agent string, m mcpMessage) (any, map[string]any) {
	onDevice := local(r)
	switch m.Method {
	case "initialize":
		// the session id first, as what is kept of a client is kept by it
		hubMarkVersion(r, agent, m.Params)
		// what of a server's questions it answers (hub_ask.go)
		hubMet(r, agent, m.Params)
		say := "The tools of the MCP servers in MegaPie's Library that are switched on for this agent, each named <server>__<tool>. Add servers, or switch them on for an agent, in MegaPie's Library → MCP."
		if !onDevice {
			say = "The MCP tools allowed by this gateway key, each named <server>__<tool>."
		} else if agent == "" {
			say = "The tools of every MCP server in MegaPie's Library, each named <server>__<tool>. Add servers in MegaPie's Library → MCP."
		}
		title, here := "MegaPie MCP hub", ""
		if w := hubWhere(); w != "" {
			here = "This router: " + w + ". Each of its tools' descriptions starts with [" + w + "]; when another MCP server gives the same tools, choose between them by this."
			title += " · " + w
		}
		q := s.hubFor(agent)
		if q.view == nil {
			say = errHubOff
		} else {
			ss := q.hubServersFor(r.Context())
			if onDevice && s.Agents.hubOnDemandTo(r, agent, hubToolCount(ss)) {
				say += hubOnDemandSay
			}
			if onDevice && hubCodeOn(hubToolCount(ss)) {
				say += hubCodeSay
			}
			// what this caller isn't given, and why, so a key that sees fewer
			// tools than the computer does isn't left to guess
			if held := q.hubHeldOf(r.Context()).say(); held != "" {
				say += "\n" + held
			}
			say = hubAbout(ss, here, say)
		}
		return map[string]any{
			"protocolVersion": mcpVersion(m),
			// logging: the servers' log lines are relayed during a call
			// (hub_notes.go), at the level the client sets
			"capabilities": map[string]any{"tools": map[string]any{"listChanged": true}, "logging": map[string]any{}},
			"serverInfo":   map[string]any{"name": "magpie", "title": title, "version": Version},
			"instructions": say,
		}, nil
	case "ping":
		return map[string]any{}, nil
	case "logging/setLevel":
		return hubSetLevel(r, agent, m.Params)
	case "tools/list":
		q := s.hubFor(agent)
		if q.view == nil {
			return map[string]any{"tools": []any{}}, nil
		}
		ts := q.hubTools(r.Context(), "")
		where := hubWhere()
		onDemand := onDevice && s.Agents.hubOnDemandTo(r, agent, len(ts))
		var list []any
		if onDemand {
			// hubTools ran, so each server's tools are as just listed
			for _, t := range hubOnDemandSpecs(where, q.hubServersOf(r.Context())) {
				list = append(list, t)
			}
			for _, t := range ts {
				if hubAlwaysLoaded(t) {
					list = append(list, hubSpecOf(t, where))
				}
			}
		} else {
			list = make([]any, 0, len(ts)+1)
			for _, t := range ts {
				list = append(list, hubSpecOf(t, where))
			}
		}
		if onDevice && hubCodeOn(len(ts)) {
			skills, _ := s.hubSkillWriter(r)
			list = append(list, hubCodeSpec(where, onDemand, q.view.Skills(), skills != nil, hubCodeBudget(ts)))
		}
		return map[string]any{"tools": list}, nil
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Meta      hubCallMeta     `json:"_meta"`
		}
		if err := json.Unmarshal(m.Params, &p); err != nil {
			return nil, map[string]any{"code": -32602, "message": "invalid params: " + err.Error()}
		}
		q := s.hubFor(agent)
		if q.view == nil {
			return toolResult(errHubOff, true), nil
		}
		if onDevice && p.Name == hubCallTool {
			return q.hubCallByName(r, p.Arguments, p.Meta), nil
		}
		ts := q.hubTools(r.Context(), p.Name)
		if !onDevice {
			// Only a tool on the current filtered list, never router helpers,
			// skills or a guessed name that the server no longer advertises.
			for _, t := range ts {
				if t.name == p.Name {
					return q.hubCall(r, t, p.Arguments, p.Meta), nil
				}
			}
			return nil, map[string]any{"code": -32602, "message": "unknown tool " + p.Name}
		}
		// the two tools an agent given its tools on demand calls them by
		// (hub_ondemand.go), taken whatever it was given: what it lists
		// can change between its list and its call
		switch p.Name {
		case hubFindTool:
			return hubFind(ts, p.Arguments, hubWhere()), nil
		case hubCodeTool:
			if hubCodeOn(len(ts)) {
				// its tools' log lines, not their progress: one token's
				// progress only grows, and a script runs several tools
				r, end := withHubRelay(r, agent, p.Meta.ProgressToken, false)
				defer end()
				return s.hubCodeRun(r, q, ts, p.Arguments, p.Meta), nil
			}
		}
		// the server's progress and log lines on this call's stream, for
		// an agent that asked for them (hub_notes.go); ended before the
		// result is written
		r, end := withHubRelay(r, agent, p.Meta.ProgressToken, true)
		defer end()
		if t, ok := q.hubToolNamed(r.Context(), ts, p.Name); ok {
			return hubSayListed(q.hubCall(r, t, p.Arguments, p.Meta), ts, t), nil
		}
		if why := q.hubHeldWhy(r.Context(), p.Name); why != "" {
			return nil, map[string]any{"code": -32602, "message": "unknown tool " + p.Name + ": " + why}
		}
		if agent == "" {
			return nil, map[string]any{"code": -32602, "message": "unknown tool " + p.Name + ": no MCP server in MegaPie's Library gives it"}
		}
		return nil, map[string]any{"code": -32602, "message": "unknown tool " + p.Name + ": no MCP server switched on for " + HubAgentOf(agent) + " in MegaPie's Library gives it"}
	}
	return nil, map[string]any{"code": -32601, "message": "method not found: " + m.Method}
}

// hubToolNamed is the tool name calls: one ts lists, or else a tool of a
// server switched on for agent that its name starts with, <server>__<tool>,
// which the server itself is asked for. An agent lists the tools once, and
// so the list may have changed by the time it calls a tool.
func (q hubRequest) hubToolNamed(ctx context.Context, ts []hubTool, name string) (hubTool, bool) {
	for _, t := range ts {
		if t.name == name {
			return t, true
		}
	}
	var found []hubTool
	for _, sv := range q.hubServersOf(ctx) {
		tool, ok := strings.CutPrefix(name, hubServerPrefix(sv.Name))
		if !ok || tool == "" {
			continue
		}
		if !access.Caller(ctx).MCPAllows(sv.Name, tool) {
			continue
		}
		t := hubTool{HubTool: HubTool{Server: sv.Name, Tool: tool, Client: sv.Client, Wait: sv.Wait}, name: name, unlisted: true}
		for _, l := range ts {
			if l.Server == sv.Name {
				t.Roots = l.Roots
				t.Client = t.Client || l.Client
				break
			}
		}
		found = append(found, t)
	}
	// two servers of one name in the hub's characters: which is meant isn't known
	if len(found) != 1 {
		return hubTool{}, false
	}
	return found[0], true
}

// hubCall runs t for the caller r is: its session, and for a tool that
// reads them, its workspaces and client (HubCaller).
func (q hubRequest) hubCall(r *http.Request, t hubTool, args json.RawMessage, meta hubCallMeta) any {
	c := HubCaller{Session: hubSession(r, q.agent, meta)}
	if v := hubVisitor(r); v.Away && v.Key != "" {
		c.Session = "key:" + v.Key + "/" + c.Session
	}
	if t.Roots {
		c.Roots = hubRoots(r, meta)
	}
	if t.Roots || t.Client {
		c.Client = hubCallerClient(r, q.agent, meta)
	}
	if !local(r) {
		c.Base = mcpBase(r)
	}
	r = r.WithContext(WithHubCaller(r.Context(), c))
	return q.hubMCPRun(r, t, args)
}

// hubMCPRun runs one tool on its server, held to the calling gateway key's
// limit. A server that is down or doesn't answer in time is an error
// result naming it, never a wait past the client's.
func (q hubRequest) hubMCPRun(r *http.Request, t hubTool, args json.RawMessage) any {
	// the request log names the Library's server, and the agent the hub is mounted for
	use := mcpUseOf(r.Context())
	use.on(t.Server)
	use.as(HubAgentOf(q.agent))
	use.named(t.name)
	// every hub call comes here: a tool the gateway key may not use is
	// refused whichever way it was found
	if who := access.Caller(r.Context()); !who.MCPAllows(t.Server, t.Tool) {
		return toolResult(keyMCPToolRefused(who, t.Server, t.Tool), true)
	}
	release, _, err := reserveFor(access.Caller(r.Context()), int64(len(args)), 0, "", limitClock())
	if err != nil {
		return toolResult(err.Error(), true)
	}
	defer release()
	if len(args) == 0 || string(args) == "null" {
		args = json.RawMessage(`{}`)
	}
	// for an agent that answers a server's questions (hub_ask.go) or asks
	// for progress (hub_notes.go), the wait is held while the user is asked
	// and reset on notifications/progress up to hubProgressCap; for any
	// other, it is the call's fixed deadline, as the server is told
	note, progress := HubNoteOf(r.Context())
	answers := hubAnswers(r, q.agent)
	callWait := hubWait(t.Wait)
	var ctx context.Context
	var cancel context.CancelFunc
	var wait *hubWaitTimer
	if answers || progress {
		ctx, cancel = context.WithCancel(r.Context())
		var capWait time.Duration
		if progress {
			capWait = max(callWait, hubProgressCap)
		}
		wait = newHubWaitTimer(callWait, capWait, cancel)
		defer wait.stop()
	} else {
		ctx, cancel = context.WithTimeout(r.Context(), callWait)
	}
	defer cancel()
	if progress {
		ctx = WithHubNote(ctx, func(method string, params json.RawMessage) {
			if method == "notifications/progress" {
				wait.pulse()
			}
			note(method, params)
		}, true)
	}
	if ask := hubAsker(r, q.agent, t.Server, wait); ask != nil {
		ctx = WithHubAsk(ctx, ask)
	}
	res, err := q.view.Call(ctx, t.Server, t.Tool, args)
	if err != nil {
		why := err.Error()
		if ctx.Err() != nil && r.Context().Err() == nil {
			why = hubLate(t.Wait)
		}
		return toolResult("The MCP server "+t.Server+" couldn't run "+t.Tool+": "+why, true)
	}
	if t.Roots {
		// magpie's image server draws through the gateway on its own
		// connection, so its result names the model for this call's row
		var m struct {
			Meta struct {
				Model string `json:"magpie/model"`
			} `json:"_meta"`
		}
		json.Unmarshal(res, &m)
		use.usedRef(m.Meta.Model)
	}
	return res
}

type hubCallMeta struct {
	// ProgressToken is the agent's, for the server's progress on this
	// call (hubRelay)
	ProgressToken json.RawMessage `json:"progressToken"`
	// Session is the caller's session as another magpie's router passed
	// it on (HubSessionMeta)
	Session string `json:"magpie/session"`
	// Client is the upstream caller's name as another magpie's router passed
	// it on (HubClientMeta, #10906)
	Client string `json:"magpie/client"`
	Turn   struct {
		Workspaces map[string]json.RawMessage `json:"workspaces"`
	} `json:"x-codex-turn-metadata"`
}

// hubSession is which caller of the hub r is: the session another
// magpie's router names, which is its own caller's (that router reaches
// this one on one connection for all of them), else the session this
// client was given at initialize (serveMCP), else none, and the server
// then keeps one thing for every caller, as before clients were told
// apart. A caller can name any session, but each is only a tab of the
// user's browser, which a caller can pick by its id anyway.
func hubSession(r *http.Request, agent string, meta hubCallMeta) string {
	if v := boundedSession(meta.Session); v != "" {
		return v
	}
	if v := boundedSession(r.Header.Get("Mcp-Session-Id")); v != "" {
		return "hub-" + agent + "-" + v
	}
	return ""
}

// mcpSessionPrefix starts every session id magpie gives out.
const mcpSessionPrefix = "magpie-"

// newMCPSession is a session id for a client of one of magpie's MCP
// servers.
func newMCPSession() string { return mcpSessionPrefix + rand.Text() }

func hubWhere() string { return settings.CleanRouterNote(settings.Ref().RouterNote) }

func HostName() string { return hostName() }

// hubRootsWait is how long the agent is given to say its roots.
var hubRootsWait = 3 * time.Second

// Local clients supply workspace folders through roots/list or Codex turn metadata.
func hubRoots(r *http.Request, meta hubCallMeta) []string {
	if !local(r) {
		return nil
	}
	var roots []string
	if m, err := askClient(r.Context(), "roots/list", nil, hubRootsWait); err == nil && len(m.Result) > 0 {
		var res struct {
			Roots []struct {
				URI string `json:"uri"`
			} `json:"roots"`
		}
		json.Unmarshal(m.Result, &res)
		for _, root := range res.Roots {
			if strings.HasPrefix(root.URI, "file:") {
				roots = append(roots, root.URI)
			}
		}
	}
	if len(roots) == 0 {
		for _, dir := range slices.Sorted(maps.Keys(meta.Turn.Workspaces)) {
			if filepath.IsAbs(dir) {
				roots = append(roots, fileURI(dir))
			}
		}
	}
	return roots
}

// fileURI is the file:// URI of folder dir: file:///C:/p for C:\p.
func fileURI(dir string) string {
	p := filepath.ToSlash(dir)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// comment on a page Pi published went to Claude Code (czr on Discord).
// hubCallerClient resolves the caller's name for HubCaller.Client: when the
// call arrived from another magpie's router (FromRouter), preserve the
// upstream client name it forwarded in _meta["magpie/client"] (#10906) so
// downstream servers behind a hub bridge see the original agent instead of
// only the local router; otherwise derive it from r and agent via hubClient.
func hubCallerClient(r *http.Request, agent string, meta hubCallMeta) string {
	if FromRouter(r.Context()) {
		if v := boundedClient(meta.Client); v != "" {
			return v
		}
	}
	return hubClient(r, agent)
}

// boundedClient keeps a forwarded _meta["magpie/client"] value printable,
// single-line and bounded to 128 bytes.
func boundedClient(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return ""
	}
	if len(v) > 128 {
		v = v[:128]
	}
	if strings.IndexFunc(v, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0 {
		return ""
	}
	return v
}

func hubClient(r *http.Request, agent string) string {
	ua := strings.TrimSpace(r.Header.Get("User-Agent"))
	c, _, _ := strings.Cut(ua, " ")
	if id := HubAgentOf(agent); id != "" {
		if a := usage.AgentOf(ua); a == "other" || usage.IsLibrary(a) {
			return id
		}
	}
	return c
}

var unsafeToolChars = lazyre.New("[^A-Za-z0-9_-]+")

func cutName(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

// mcpBase is the address the agent reaches the gateway at, for the
// URLs it is given.
func mcpBase(r *http.Request) string {
	if u := publicURL(); u != "" {
		return u
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
