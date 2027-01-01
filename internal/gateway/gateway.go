package gateway

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/textproto"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/awake"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/codexrelay"
	"github.com/yetone/magpie/internal/egress"
	"github.com/yetone/magpie/internal/filememo"
	"github.com/yetone/magpie/internal/gwbudget"
	"github.com/yetone/magpie/internal/lazyre"
	"github.com/yetone/magpie/internal/legacy"
	"github.com/yetone/magpie/internal/library/sections"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// DefaultAddr is where the gateway listens unless Settings' port or
// MAGPIE_ADDR says otherwise.
const DefaultAddr = "127.0.0.1:3425"

// Token is the bearer token agents are told to use. The gateway only
// listens on loopback and accepts anything, but agents insist on one.
const Token = "megapie"

// TokenFor is the token an agent that says nothing of itself in its
// User-Agent is told to use, so the gateway still knows it: Alma's requests
// go out as the AI SDK's ("ai-sdk/openai/…"), with nothing of Alma's own.
func TokenFor(agent string) string { return Token + "-" + agent }

// OwnToken says v is Token, or one TokenFor gives and the agent it names,
// by this name or the old one (legacy.Token).
func OwnToken(v string) (agent string, ok bool) {
	for _, t := range []string{Token, legacy.Token} {
		if v == t {
			return "", true
		}
		if id, ok := strings.CutPrefix(v, t+"-"); ok {
			return id, true
		}
	}
	return "", false
}

// keyNamed is the agent r's key names (TokenFor), and whether it is one
// naming an agent at all: a Claude Code config folder's (claudeFolderOf)
// names none, being the plain token's but for the folder it tells apart,
// so its requests are read as the plain token's are (its User-Agent's
// agent, Claude Code's, its hook scripts' none).
func keyNamed(r *http.Request) (string, bool) {
	id, _ := OwnToken(callerKey(r))
	if id == "" || claudeFolderID(id) {
		return "", false
	}
	return id, true
}

// claudeFolderOf is the Claude Code config folder's row (claude#<name>,
// beside the claude row: a Claude Code run with CLAUDE_CONFIG_DIR at
// ~/.claude-<name>) r's key names, "" for any other key. magpie gives
// each folder's Claude Code TokenFor(that row), so a request of it is
// held to the accounts the row is set to (agentHeld); it is counted as
// Claude Code's all the same (keyNamed).
func claudeFolderOf(r *http.Request) string {
	if id, _ := OwnToken(callerKey(r)); claudeFolderID(id) {
		return id
	}
	return ""
}

// claudeFolderID says id is a Claude Code config folder's row's:
// claude#<name>, claude-megapie's launch folder (claude#launch, which
// is wired with the plain token) aside.
func claudeFolderID(id string) bool {
	name, ok := strings.CutPrefix(id, "claude#")
	return ok && name != "" && name != "launch"
}

// agentOf is the agent a request came from: the one its token names
// (TokenFor), else the one its User-Agent does.
func agentOf(r *http.Request) string {
	if r.URL.Path == ClaudeCheckPath {
		return "claude" // its hook, sent with axios's User-Agent
	}
	if id := pathAgent(r); id != "" {
		return id
	}
	if id, ok := keyNamed(r); ok && id != "" {
		if id == T3Key && fromClaudeCode(r.Header) {
			// the Claude Code T3 Code runs as magpie's instance, given a
			// key of its own only to be told apart (t3_thread.go): counted
			// as Claude Code's, as it was with the plain token
			return "claude"
		}
		return usage.AgentOf(id)
	}
	if isClaudeDesktop(r) {
		return "claude-desktop"
	}
	if isClaudeScience(r) {
		// Claude Science's client, an Anthropic SDK's User-Agent
		return ScienceID
	}
	ua := r.Header.Get("User-Agent")
	if cursorUA(ua) {
		// cursor-agent talks to Cursor's backend alone, never to a
		// gateway: a Cursor User-Agent here is Cursor Private Inference's
		// ("Cursor-CLI/…") sent with a key other than its own, the one
		// typed in its Open configuration or a model's settings ("magpie"),
		// and it is shown its models as with its key (mamba on Discord).
		// Cursor's runtime in another agent, Grok Build 2.0's agent host,
		// is that agent's by the key magpie wrote it, read above (#8838);
		// one on the plain key, an older magpie's, stays Cursor's here
		return "cursor-local"
	}
	if codexForHost(r.Header) {
		return "codex"
	}
	if a := cloneOf(r); a != "" {
		// omp in Claude Code's headers (claude_clones.go)
		return a
	}
	if codexScoped(ua) {
		// a User-Agent of one of Codex's own names that usage.AgentOf,
		// which reads a name up to its first "/", can't tell: the
		// official ACP adapter's npm name, @agentclientprotocol/codex-acp,
		// was counted as "@agentclientprotocol" (GokoShiki on Discord).
		// By the User-Agent alone, as before: another magpie's (magpie/…)
		// passes Codex's originator on and stays magpie's
		return "codex"
	}
	a := usage.AgentOf(ua)
	if a == "other" || usage.IsLibrary(a) {
		// no User-Agent, a browser's naming no agent, or an HTTP
		// library's: the key's name, the app's or the page's
		if n := unnamedClient(r, a); n != "" {
			return n
		}
	}
	return a
}

// cursorUA says ua is Cursor's: Cursor Private Inference's runtime
// ("Cursor-CLI/…", "Cursor/…"), or that runtime in another agent, Grok
// Build 2.0's agent host (#8838), which a key naming that agent tells apart.
func cursorUA(ua string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(ua)), "cursor")
}

// codexScoped is whether ua begins with one of codexNames that holds a
// "/" (a scoped npm name), which usage.AgentOf can't read whole.
func codexScoped(ua string) bool {
	ua = strings.ToLower(strings.TrimSpace(ua))
	return slices.ContainsFunc(codexNames, func(n string) bool { return strings.Contains(n, "/") && strings.HasPrefix(ua, n) })
}

// claudeCodeInside is whether r is Claude Code's own request (its
// User-Agent) sent under a key or address naming another agent: an app
// that runs the real Claude Code as its engine, given a key of its own so
// its requests are counted as the app's. OpenMausBot runs Claude Code with
// CLAUDE_CODE_ENTRYPOINT taken out and no header of its own
// (server/drivers/claude.ts's claudeEnvironment), so with the gateway's
// plain token its calls were listed as Claude Code's (huangfuyafei on X,
// beside OpenBot's under its own name). What magpie does for Claude Code
// alone still applies to it: its tiers (claudeTierStandIn) and its helper
// calls (observedKind). Claude Desktop's Code tab, which has handling of
// its own, is not one.
func claudeCodeInside(r *http.Request, agent string) bool {
	if agent == "claude" || agent == "claude-desktop" || !fromClaudeCode(r.Header) {
		return false
	}
	if pathAgent(r) != "" {
		return true
	}
	id, ok := keyNamed(r)
	return ok && id != ""
}

// codexForHost is a Codex turn that an app which runs several agents
// started under the app's own name. `codex app-server` takes its host's
// clientInfo name for its originator and User-Agent, so such a turn read
// as the app's, while the other agents the app runs (Claude Code,
// OpenCode, Pi) send their own and were counted as themselves:
//   - OpenAI's Codex plugin for Claude Code (/codex:review, /codex:rescue)
//     names it "Claude Code" ("Claude Code/0.162.1 (Mac OS 26.2.0; arm64)
//     … (Claude Code; 1.0.6)"), and its calls were counted under Claude
//     Code, never Codex (wyztony on X);
//   - T3 Code names it "T3 Code", in its initialize's clientInfo and
//     CODEX_INTERNAL_ORIGINATOR_OVERRIDE for `codex exec` too
//     (apps/server/src/provider/CodexProvider.ts, CODEX_CLIENT_NAME), and
//     its Codex threads were counted under T3 Code in Routing and Usage,
//     where its OpenCode and Pi ones were OpenCode's and Pi's
//     (eerttreeeert on X);
//   - Orca names it "orca_desktop", its app-server's clientInfo
//     (stablyai/orca src/main/codex/app-server/
//     codex-app-server-handshake.ts), so the Codex it runs was drawn as
//     Orca beside the Claude Code it runs as Claude Code (its
//     CLAUDE_CODE_ENTRYPOINT orca, "claude-cli/… (external, orca)") and
//     beside Antigravity CLI as itself (HeavenZhi on X);
//   - LobeHub names it "lobehub-desktop" (packages/heterogeneous-agents/
//     src/adapters/codex/appServer/CodexAppServerClient.ts), one of the
//     many agents it runs beside its own chat ("lobehub/…"), and Kettu
//     "Kettu" (src/agent-host/codex/connection.ts), one of the 40 it runs
//     side by side.
//
// Those apps' own requests, if any, never carry the headers Codex puts on
// each turn (x-codex-window-id, x-codex-turn-metadata), so the name with
// those is Codex's. Only these hosts' names are taken back this way: an app
// that runs Codex as its one engine and names it after itself (Lody) is
// counted as that app.
func codexForHost(h http.Header) bool { return codexHostOf(h) != "" }

// codexHostOf is the agent id of the app that ran h's Codex turn under its
// own name (codexForHost), "" for any other request. The Routing page
// names it beside Codex, so T3 Code's Codex is told apart from Codex run
// on its own (#8590).
func codexHostOf(h http.Header) string {
	if !codexTurnHeaders(h) {
		return ""
	}
	for _, v := range []string{h.Get("User-Agent"), h.Get("Originator")} {
		v = strings.ToLower(strings.TrimSpace(v))
		for _, host := range codexHosts {
			if strings.HasPrefix(v, host.name) {
				return host.agent
			}
		}
	}
	return ""
}

// codexHosts are the names, lower-cased, that codexForHost takes a Codex
// turn under as Codex's, and the agent each one is.
var codexHosts = []struct{ name, agent string }{
	{"claude code", "claude"},
	{"t3 code", "t3code"},
	{"t3code", "t3code"},
	{"orca_desktop", "orca"},
	{"lobehub-desktop", "lobehub"},
	{"kettu", "kettu"},
}

// codexTurnHeaders is whether h carries the headers Codex puts on every
// Responses turn it sends, to any provider and whoever runs it
// (x-codex-window-id, x-codex-turn-metadata: codex-rs core/src/
// responses_metadata.rs compatibility_headers). Its User-Agent and
// originator are the name of whatever runs it: `codex app-server` takes
// its host's clientInfo.name for both (initialize_processor.rs,
// set_default_originator), so LobeHub's is "lobehub-desktop/0.169.0 (…)
// (lobehub-desktop; …)" and names no Codex at all.
func codexTurnHeaders(h http.Header) bool {
	return h.Get("X-Codex-Window-Id") != "" || h.Get("X-Codex-Turn-Metadata") != ""
}

// ownFirst is where a bare model's id agent asks for goes when the agent's
// own subscription in magpie serves it (provider.OwnRoute; freefcw on X:
// Codex's gpt-6-astra went to Devin through the group magpie found, and
// with found groups off to the first provider in the order). ok is false
// for a key held to some models, whose own rules pick, and for a found
// group magpie set the agent to.
func (clients *Agents) ownFirst(r *http.Request, agent, m string) (string, bool) {
	if _, held := keyHolds(r); held {
		return "", false
	}
	to, group, ok := provider.OwnRoute(agent, m)
	if !ok {
		return "", false
	}
	if group != "" && clients.SetToGroup != nil && clients.SetToGroup(agent, group) {
		return "", false
	}
	return to, true
}

// modelIDsKey carries the ids the user lists models by on a request's
// context, so one request reads them once and as one set.
type modelIDsKey struct{}

func withModelIDs(r *http.Request) *http.Request {
	load := sync.OnceValue(func() map[string]string { return settings.Ref().ModelIDs })
	return r.WithContext(context.WithValue(r.Context(), modelIDsKey{}, load))
}

// modelIDsOf are the ids withModelIDs read, or those in force now for a
// request magpie made for itself.
func modelIDsOf(ctx context.Context) map[string]string {
	if load, ok := ctx.Value(modelIDsKey{}).(func() map[string]string); ok {
		return load()
	}
	return settings.Ref().ModelIDs
}

// unserved tells the desktop clients whether an ID is still available.
func unserved(asked string) bool {
	if asked == "" || provider.IsGroupRef(asked) {
		return false
	}
	if _, ok := provider.GroupFor(asked); ok {
		return false
	}
	id := strings.TrimSuffix(asked, "[1m]")
	if catalogNames.get(struct{}{}, namesInCatalog)[id] {
		return false
	}
	if pid, _, ok := strings.Cut(id, "/"); ok {
		if p, err := provider.Find(pid); err == nil && p.On() {
			return false
		}
	}
	return true
}

// Keep desktop name checks on the current catalog generation.
var catalogNames stamped[struct{}, map[string]bool]

func namesInCatalog() map[string]bool {
	cat := provider.Catalog()
	out := make(map[string]bool, 2*len(cat))
	for i := range cat {
		out[cat[i].ID], out[cat[i].Model] = true, true
	}
	return out
}

// switchedOff says a request for model went nowhere because p, which
// serves it, is switched off in magpie (provider.Provider.Off), or kept to
// its agent's own sign-in (provider.Provider.KeptToAgent), or a Remote
// magpie that is this one (provider.Provider.SelfLeftOut).
func switchedOff(p provider.Provider, model string) string {
	if p.SelfLeftOut() && !p.Off {
		return fmt.Sprintf("%s is a Remote MegaPie that is this MegaPie itself, so %q is not served through it; ask for the model without %q in front, or tick \"Use it anyway\" on it in MegaPie's Providers", p.Name, model, p.ID+"/")
	}
	if p.KeptToAgent() {
		a := p.KeptAgentName()
		return fmt.Sprintf("%s's accounts are kept to %s's own sign-in in MegaPie, so %q is not served; untick \"Only switch %s's sign-in\" under its accounts in MegaPie's Providers to use it", p.Name, a, model, a)
	}
	return fmt.Sprintf("%s is switched off in MegaPie, so %q is not served; switch it on again in MegaPie's Providers to use it", p.Name, model)
}

// Version is set by main.
var Version = "dev"

// Addr is the gateway address for a local client, including a separate CLI
// process. The serving process also checks plugin ownership in listenAddrOf.
func Addr() string {
	a := settings.GatewayAddr()
	if os.Getenv("MAGPIE_ADDR") == "" || settings.Ref().LAN {
		return a
	}
	return localAddr(a)
}

// SavedURL is URL by Settings alone, MAGPIE_ADDR left aside: where the
// installed magpie, whose settings these are, is reached.
func SavedURL() string { return "http://" + settings.SavedAddr() }

// URL is the base URL agents use, e.g. http://127.0.0.1:3425: a gateway
// listening on every interface is reached here on loopback.
func URL() string {
	a := settings.GatewayAddr()
	// Wildcards always resolve to loopback here, regardless of sharing.
	if pinnedHost() != "" {
		a = Addr()
	}
	// the last address's URL, kept: every agent's wiring asks for it,
	// dozens of times a page's list of agents, and each parsed the
	// address twice and joined the URL again
	if u := lastURL.Load(); u != nil && u.addr == a {
		return u.url
	}
	b := a
	if h, p, err := net.SplitHostPort(a); err == nil && (h == "" || net.ParseIP(h) != nil && net.ParseIP(h).IsUnspecified()) {
		b = net.JoinHostPort("127.0.0.1", p)
	}
	u := &addrURL{addr: a, url: "http://" + b}
	lastURL.Store(u)
	return u.url
}

// addrURL is a listen address and URL's answer for it.
type addrURL struct{ addr, url string }

var lastURL atomic.Pointer[addrURL]

// Window says this process shows the routing of the gateway it serves:
// the app's window (a tray's too, when opened) or magpie web's page, and
// not magpie serve, which has none. Set by the gui.
var Window bool

// Serves says how this process was started (app, tray, web, serve or tui):
// the Routing page of another magpie on this computer, which shows this
// one's routing, names it (#2606). Set by the cli.
var Serves = "app"

// Running reports whether a gateway answers at the address.
func Running() bool {
	running, _ := Serving()
	return running
}

// Serving asks the address what answers there: whether a magpie gateway
// does, and whether the magpie serving it has a window its routing can be
// watched in (#110).
func Serving() (running, window bool) {
	s := ServedBy()
	return s.Running, s.Window
}

// Served is what the magpie answering at the gateway's address says of
// itself.
type Served struct {
	Running bool   // a magpie gateway answers
	Window  bool   // its routing can be watched in its window (#110)
	Version string // its version; "" from one that doesn't say
	Pid     int    // its process id; 0 from one that doesn't say
	Serves  string // how it was started: app, tray, web, serve or tui; "" from one that doesn't say
}

// ServedBy asks the address which magpie answers there. Another magpie can
// keep the port after this one is updated (a magpie serve left running, a
// second copy, one that didn't quit), and every agent's request is then
// still that one's to send: in #506 a Factory 403 came worded as v0.1.550
// and earlier word it to two people whose magpie said v0.1.630, so none of
// the fixes since reached their requests. Its version tells it apart.
func ServedBy() Served { return ServedAt(URL()) }

// servedAt is ServedBy for the magpie at base.
func ServedAt(base string) Served {
	c := &http.Client{Timeout: 700 * time.Millisecond}
	res, err := c.Get(base + "/")
	if err != nil {
		return Served{}
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
	var info struct {
		Name    string `json:"name"`
		Version string `json:"version"`
		Window  bool   `json:"window"`
		Pid     int    `json:"pid"`
		Serves  string `json:"serves"`
	}
	if decodeJSON(b, &info) != nil || info.Name != "magpie" {
		return Served{Running: bodyHas(b, `"magpie"`), Window: bodyHas(b, `"window":true`)}
	}
	return Served{Running: true, Window: info.Window, Version: info.Version, Pid: info.Pid, Serves: info.Serves}
}

// ServedBusy is what the magpie serving the gateway has in flight, as its
// /v1/magpie/concurrency tells it: agent requests (those waiting for a
// slot among them) and Claude Code turns waiting on their caller's tools.
// ok is false when it doesn't say (a magpie from before 3b6ca0557, a
// refusal, no answer in time): unknown, which is never idle.
func ServedBusy() (n int, ok bool) {
	c := SelfClient(700 * time.Millisecond)
	res, err := c.Get(URL() + "/v1/magpie/concurrency")
	if err != nil {
		return 0, false
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return 0, false
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return 0, false
	}
	var out struct {
		Object   string `json:"object"`
		Requests *int   `json:"requests"`
		Waiting  *int   `json:"waiting"`
		Tools    *int   `json:"tools"`
	}
	if decodeJSON(b, &out) != nil || out.Object != "concurrency" || out.Requests == nil || out.Tools == nil {
		return 0, false
	}
	n = *out.Requests + *out.Tools
	if out.Waiting != nil && *out.Waiting > *out.Requests {
		n += *out.Waiting - *out.Requests
	}
	return n, true
}

// Taken reports whether anything accepts connections at the gateway's
// address, whether or not it answers ServedBy's question in time: a
// magpie busy starting, or slow on a small server, still holds the port.
func Taken() bool {
	c, err := net.DialTimeout("tcp", strings.TrimPrefix(URL(), "http://"), 500*time.Millisecond)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Call is one request the gateway handled, for the status views.
type Call struct {
	// ID numbers the call in the Recent-calls ring, from 1, for the page
	// to ask for its bodies by (the ring's summary leaves them out, #1521)
	ID uint64 `json:"id,omitempty"`
	// Route: the Routing page's request (Route.ID) this call is, for it
	// to ask for the call's bodies by while the ring still has them
	Route int64     `json:"route,omitempty"`
	Time  time.Time `json:"time"`
	Agent string    `json:"agent"`         // who called, from the client's User-Agent
	Via   string    `json:"via,omitempty"` // the computer a remote magpie's request came from (AgentHeader)
	// Kind: what the agent made the call for, when it isn't its turn —
	// a Codex subagent's (callKind) — "" for a turn
	Kind string `json:"kind,omitempty"`
	// For: the request a call of magpie's own (a web search) was made for
	For      *CallFor          `json:"for,omitempty"`
	Model    string            `json:"model"`
	Provider string            `json:"provider"`
	From     provider.Protocol `json:"from"`
	To       provider.Protocol `json:"to"`
	Status   int               `json:"status"`
	Millis   int64             `json:"ms"`
	// TTFT: ms from the request to its reply's first content — text,
	// reasoning or a tool call — and FirstText to its first text, when
	// it was streamed (#196)
	TTFT      int64 `json:"ttft,omitempty"`
	FirstText int64 `json:"firstText,omitempty"`
	// FirstReasoning: ms to the reply's first sign of reasoning, streamed or sealed (a reasoning delta, a reasoning item's or thinking block's start, or a sealed one's start once its reasoning streamed), or to its request going out when the stream didn't show the reasoning being written (firstToken.reasonedFrom); 0 for none.
	FirstReasoning  int64 `json:"firstReasoning,omitempty"`
	ReasoningHidden bool  `json:"reasoningHidden,omitempty"`
	// Flow: the ms its content took to come, from where its speed is
	// counted (firstToken.flowMs): next to none for a reply that came in
	// a burst, so it tells no speed
	Flow  int64  `json:"flow,omitempty"`
	Error string `json:"error,omitempty"`
	// CapHeld: the one account a 429 of magpie's own held at the usage
	// cap set on it (capHeldOne), for the page to say which window, its
	// use and the cap in the reader's language, as Error can't
	CapHeld *Weighed `json:"capHeld,omitempty"`
	// Canceled: the agent canceled the call before it was answered
	// (usage.CanceledBy), which the page shows as no failure
	Canceled          bool   `json:"canceled,omitempty"`
	Fallback          string `json:"fallback,omitempty"` // providers that failed first, and why
	Usage             Usage  `json:"usage"`
	RequestBody       string `json:"requestBody,omitempty"`
	ResponseBody      string `json:"responseBody,omitempty"`
	RequestTruncated  bool   `json:"requestTruncated,omitempty"`
	ResponseTruncated bool   `json:"responseTruncated,omitempty"`
	// Archive: "<date>/<id>", where the request archive keeps the call,
	// when it was on (archive.go); wire what it keeps besides
	Archive string `json:"archive,omitempty"`
	wire    *wire
	// headers: its headers both ways, as they went (wire_headers.go),
	// read masked by Headers
	headers *headerLog
	// wholeIn/wholeOut are the whole bodies for an observer that asks for
	// them uncut (the OTLP export, #538): nil leaves it to the 256 KiB
	// bodies above, which is all the Recent-calls page keeps
	wholeIn, wholeOut       []byte
	wholeInCut, wholeOutCut bool
	// refused: magpie answered the call itself before any provider was
	// asked (a model left unticked, one it doesn't know, a
	// key's limits), so app.log has its line once an hour at most
	// (refusedLogEvery), not once a minute
	refused bool
}

// Server is the gateway.
type Server struct {
	Agents       Agents
	WhileServing []func(context.Context)
	Library      Library
	hubWatchers  hubWatchers
	client       *http.Client
	// videoHolds are the videos whose vendor asked to wait before their
	// status is asked again (video_busy.go)
	videoHolds videoHolds
	// ending closes once the gateway stops serving, for a stream with no
	// end of its own (routeEvents) to end before Shutdown, which would
	// wait its whole drain for it (streamsEnding)
	ending     chan struct{}
	endingOnce sync.Once
	endOnce    sync.Once

	// recall is the reasoning of replies with calls, for a client that
	// sends the calls back without it (reasoning_recall.go)
	recall    reasoningRecall
	copilotIX provider.CopilotInteractions

	mu            sync.Mutex
	recent        []Call
	calls         uint64 // the last Call.ID given
	subscription  *subscriptionBridge
	sessionsSaved chan struct{} // closed after the predecessor has persisted its Claude sessions
	debug         bool
	trace         trace // what routing did with each request, for the Gateway view
	titlePrompts  titlePrompts
	// cacheApart holds each provider's model seen counting its input
	// apart from its cache on the Anthropic wire (cache_in_input.go), by
	// provider id and model
	cacheApart sync.Map
	// t3Leads is the model each Claude Code session T3 Code runs last
	// asked for on a turn of its own, for its side calls to follow
	// (agentIntent)
	t3Leads t3Leads
	// the listener, swapped when the gateway is shared on the network or
	// taken off it (see Relisten)
	lnMu           sync.Mutex
	ln             net.Listener
	httpOnce       sync.Once
	handler, front http.Handler
	// handedOff: another magpie serves the port now, and this one's end
	// waits for its requests in flight to finish (handover.go)
	handedOff atomic.Bool
	// draining and grace: the gateway was told to end and finish what it
	// has (Drain): GET / answers 503, and its end waits grace for the
	// requests in flight
	draining atomic.Bool
	grace    atomic.Int64
	// notAccepting: this one let its listener go, for the magpie serving
	// the port after it to take every connection (stopAccepting); its
	// Serve ending then waits for the drain
	notAccepting atomic.Bool
	// the connections taken whose first request isn't read yet, which a
	// handover's end waits for (handover.go)
	unread unreadConns
	// sockets are the Responses WebSockets being served (responses_ws.go)
	sockets clientSockets
	// realtimes are the Realtime API sessions being served (realtime.go)
	realtimes realtimeSessions
	// what it serves other computers TLS with, nil without (tls.go)
	tls *tlsServer
	// the requests out at each key or account with a MaxConcurrency, and
	// those waiting their turn (concurrency.go)
	lanes lanes
	// the requests in flight of each gateway key with a MaxConcurrency,
	// and those waiting their turn (key_slots.go)
	keyLanes lanes
	// the conversations active on each gateway key, and on each key or
	// account of a provider, with a MaxSessions (session_cap.go)
	keySessionSet, acctSessions sessionSet
	// each account's one turn at a time near its usage cap (cap_near.go)
	nearCap nearCaps
	// the requests each key or account with a MaxRPM sent in the last
	// minute, and those about to go (rpm.go)
	rpms          rpms
	requestLimits requestLimits
	// what a restart would cut short (portbusy.go)
	busyCounters
}

// New makes a gateway.
func New() *Server {
	s := &Server{
		// a request counted against a MaxRPM waits for room in its minute
		// first (rpm.go); the ChatGPT backend is spoken to over HTTP/1.1
		// (netproxy.HTTP1, which provider/codex_http1.go sets); a vendor's
		// redirect is followed to its own origin only, so its key goes
		// nowhere else (provider.KeepsCredentials)
		client:        &http.Client{Transport: rpmTransport{upstreamTransport()}, CheckRedirect: provider.KeepsCredentials},
		subscription:  newSubscriptionBridge(),
		sessionsSaved: make(chan struct{}),
		debug:         os.Getenv("MAGPIE_DEBUG") != "",
	}

	s.WhileServing = []func(context.Context){keepTempsSwept, pruneIssuedKeys}
	return s
}

// Recent lists the last calls, newest first.
func (s *Server) Recent() []Call {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Call, len(s.recent))
	for i, c := range s.recent {
		out[len(s.recent)-1-i] = c
	}
	return out
}

// RouteCall is the call the Routing page's request route was, while it is
// still in the ring.
func (s *Server) RouteCall(route int64) (Call, bool) {
	hide := HidesRequestText()
	s.mu.Lock()
	defer s.mu.Unlock()
	if hide {
		s.forgetRingText()
	}
	for i := len(s.recent) - 1; i >= 0; i-- {
		if route != 0 && s.recent[i].Route == route {
			return s.recent[i], true
		}
	}
	return Call{}, false
}

// RecentCall is the call numbered id while it is still in the ring.
func (s *Server) RecentCall(id uint64) (Call, bool) {
	hide := HidesRequestText()
	s.mu.Lock()
	defer s.mu.Unlock()
	if hide {
		s.forgetRingText()
	}
	for _, c := range s.recent {
		if c.ID == id {
			return c, true
		}
	}
	return Call{}, false
}

func (s *Server) record(c Call) {
	// Whole bodies belong only to the export, never to the Recent-calls ring.
	// This is a copy: the serving call still needs them for withBodies.
	c.wholeIn, c.wholeOut = nil, nil
	c.Canceled = usage.CanceledBy(c.Status, c.Error)
	if c.wire != nil {
		c.Archive = c.wire.name
		archive(c)
		c.wire = nil
	}
	// An observer can request bodies even when the archive was off.
	// Enabling it mid-request must not publish those bodies to Recent calls.
	hide := HidesRequestText()
	if hide || c.Archive == "" {
		c.forgetText()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if hide {
		s.forgetRingText()
	}
	s.calls++
	c.ID = s.calls
	s.recent = keepRecent(s.recent, c)
	if s.debug {
		log.Printf("%s %s → %s (%s→%s) %d %dms %s", c.Model, c.Provider, c.Provider, c.From, c.To, c.Status, c.Millis, c.Error)
	} else if line, ok := failedCallLine(c, time.Now()); ok {
		log.Print(line)
	}
}

// failedCallLine is the app.log line of a call that failed: its status,
// or a 200 whose reply was cut, canceled or failed on its stream. Every
// failure was the Routing page's and the usage ledger's alone, so a
// report that came with app.log had no trace of it (wjh66 on Discord:
// Codex's "error decoding response body" after "reconnecting 5/5", and
// nothing in the log about the turns). The same failure again within
// failedLogEvery is counted, not logged again, so a client asking in a
// loop can't fill the log. One magpie refused itself (Call.refused)
// waits refusedLogEvery: no provider was asked, so nothing changes
// until the user does, and a client retrying a model left unticked
// every 13 minutes wrote 79 lines in 14 hours (AlanOpsLab,
// magpie-community/plugins#2491).
func failedCallLine(c Call, now time.Time) (string, bool) {
	if c.Status < 400 && c.Error == "" {
		return "", false
	}
	said := c.Error
	if r := []rune(said); len(r) > 300 {
		said = string(r[:300]) + "…"
	}
	key := c.Agent + "|" + c.Provider + "|" + c.Model + "|" + strconv.Itoa(c.Status) + "|" + said
	failedLog.Lock()
	defer failedLog.Unlock()
	if failedLog.last == nil {
		failedLog.last = map[string]failedSeen{}
	}
	every := failedLogEvery
	if c.refused {
		every = refusedLogEvery
		key = "refused|" + key
	}
	seen := failedLog.last[key]
	if !seen.at.IsZero() && now.Sub(seen.at) < seen.every {
		seen.skipped++
		failedLog.last[key] = seen
		return "", false
	}
	if len(failedLog.last) >= 256 {
		for k, v := range failedLog.last {
			if now.Sub(v.at) >= v.every {
				delete(failedLog.last, k)
			}
		}
	}
	failedLog.last[key] = failedSeen{at: now, every: every}
	agent := cmp.Or(c.Agent, "a client")
	line := fmt.Sprintf("gateway: %s's call to %s on %s failed: %d after %s: %s",
		agent, cmp.Or(c.Model, "(no model)"), cmp.Or(c.Provider, "(none)"), c.Status,
		(time.Duration(c.Millis) * time.Millisecond).Round(time.Millisecond), cmp.Or(said, "(nothing said)"))
	if seen.skipped > 0 {
		line += fmt.Sprintf(" (and %d times more like it since the last line)", seen.skipped)
	}
	return line, true
}

// failedLogEvery is how often the same failure is logged at most, and
// refusedLogEvery the same refusal of magpie's own (Call.refused).
const (
	failedLogEvery  = time.Minute
	refusedLogEvery = time.Hour
)

type failedSeen struct {
	at      time.Time
	every   time.Duration // the wait it was logged with
	skipped int
}

var failedLog struct {
	sync.Mutex
	last map[string]failedSeen
}

// recentMost is how many calls the Recent-calls ring keeps.
const recentMost = 40

// keepRecent appends c to the ring and drops the oldest past recentMost,
// in place. Re-slicing the oldest off (ring[1:]) left it in the backing
// array, bodies and all, until an append outgrew the array and copied the
// ring to a new one, about twice its size: up to ~80 calls of up to
// 2×256 KiB of bodies each were kept for a page that shows 40.
func keepRecent(ring []Call, c Call) []Call {
	if len(ring) < recentMost {
		return append(ring, c)
	}
	n := copy(ring, ring[len(ring)-recentMost+1:])
	clear(ring[n:])
	ring = ring[:n]
	return append(ring, c)
}

// ListenAndServe runs the gateway until ctx ends, and returns once the
// requests in flight then have finished: within 2s, or, handing over, as
// long as a stream takes. A bind error means another magpie is already
// serving, which is fine for the caller to ignore.
func (s *Server) ListenAndServe(ctx context.Context) error {
	migrateLANKeyBestEffort()
	cfg, err := serverTLS()
	if err != nil {
		return err
	}
	s.lnMu.Lock()
	s.tls = cfg
	s.lnMu.Unlock()
	// the Codex relay a magpie quitting left at the port (codexrelay)
	// lets go of it, finishing the turns it streams
	if !Handover && !Inherited() {
		codexrelay.Leave()
	}
	ln, err := s.listen(listenAddr())
	if err != nil {
		// say who has it, when that can be read, or that Windows keeps
		// it (portbusy.go)
		if b, ok := listenHeld(err); ok {
			return fmt.Errorf("%w (%s)", err, b.Sentence())
		}
		return err
	}
	ClearHeld()
	reservedPort.Store("")
	s.lnMu.Lock()
	s.ln = ln
	s.lnMu.Unlock()
	recordListening(ln.Addr())
	defer forgetListening()
	// a reading made in this process is told here, not relayed to
	// another magpie (told_owner.go)
	servingHere.Add(1)
	defer servingHere.Add(-1)
	loadNotices()
	// a socket handed over (handover.go): the magpie that had it stops
	// accepting once told this one serves on it
	if ack := takeAck(); ack != nil {
		go ack()
	}
	// the observers plugins registered (usage.Observer) run while this
	// process serves, and plugins turned on or off elsewhere (the window,
	// `magpie plugin builtin`) come and go here too
	stopObservers := usage.ServeObservers()
	defer stopObservers()
	// and the user's own routing groups are served while plugins/groups is
	// on (provider.GateGroups); one made a moment ago turns it on as it is
	// looked up, not on KeepFresh's next look
	stopGroups := provider.GateGroups(func() {
		if _, err := pluginrt.Refresh(); err != nil {
			log.Printf("plugins: %v", err)
		}
	})
	defer stopGroups()
	// as does a request of a gateway key held to a limit for plugins/gateway
	// (gwbudget.Limiting)
	stopLimits := gwbudget.Refresh(func() {
		if _, err := pluginrt.Refresh(); err != nil {
			log.Printf("plugins: %v", err)
		}
	})
	defer stopLimits()
	// what it starts beside the server ends before it returns (loops.go),
	// and what waits to be written is written, a server that fails while
	// ctx goes on included: ctx ends for all of it then too (ended)
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	var bg loops
	freshCtx, stopFresh := context.WithCancel(ctx)
	defer stopFresh()
	// what another process writes to them is seen at once, not on the
	// loops' next look (#3185)
	rt, watched := pluginrt.Path(), []string{settings.Path(), provider.Path(), plugin.ListPath(), access.Path()}
	bg.Go("filememo.Watch", func() { filememo.Watch(freshCtx, append([]string{rt}, watched...)...) })
	bg.Go("pluginrt.KeepFresh", func() { pluginrt.KeepFresh(freshCtx, filememo.OthersEvery, watched...) })
	// and Share on local network, or the port, changed in another magpie
	// or by hand moves the gateway here too (follow_listen.go)
	bg.Go("followSavedAddr", func() { s.followSavedAddr(freshCtx, filememo.OthersEvery) })
	// and the OpenCode plugins another magpie turned on or off, added,
	// removed or updated (magpie plugin … in a terminal) are this one's at
	// once, as the window's change is, not on the next request
	bg.Go("plugin.KeepNoticing", func() { plugin.KeepNoticing(freshCtx, filememo.OthersEvery) })
	// and an edit of providers.json made by hand reaches the agents' own
	// model lists, as a save in the window does (sarosaka1023 on X)
	bg.Go("provider.FollowEdits", provider.FollowEdits(freshCtx, filememo.OthersEvery))
	if s.Library != nil {
		finished := make(chan struct{})
		go func() { defer close(finished); s.Library.Maintain(freshCtx) }()
		defer func() { stopFresh(); <-finished }()
	}
	srv := &http.Server{Handler: s.closesWhenHandedOff(s.Front()), ReadHeaderTimeout: 30 * time.Second, IdleTimeout: 5 * time.Minute, ConnState: s.unread.note, ConnContext: callerConn}
	// what the magpie serving the gateway does, and only it: at once, or
	// once another magpie on this config folder lets go of it (serving.go:
	// a Kubernetes rolling update's old pod, draining). Its loops are
	// counted on their own: the lock is let go once they have ended, so
	// the next magpie's never run beside one still ending (#11292)
	var work loops
	workCtx, stopWork := context.WithCancel(ctx)
	releaseServing := holdServing(workCtx, servingLockPath(), func() {
		ctx := workCtx // each loop below ends with the work, not with ctx
		// the magpie serving the gateway, and only it, keeps the saved accounts
		// signed in, so two never refresh one sign-in at once
		work.Go("provider.KeepLoginsAlive", func() { provider.KeepLoginsAlive(ctx) })
		// and tells the request hooks of an account to sign in again
		work.Go("keepHooksToldOfSignIns", func() { keepHooksToldOfSignIns(ctx) })
		// and signs Codex and Claude Code in to their next account when the
		// one they are on is spent
		work.Go("provider.KeepOnAnAccountWithRoom", func() { provider.KeepOnAnAccountWithRoom(ctx) })
		work.Go("provider.KeepCodexContinuing", func() { provider.KeepCodexContinuing(ctx) })
		// and has the Codex app read its provider again as magpie becomes it
		// for a used-up ChatGPT account, and after (its Send greys otherwise)
		work.Go("provider.KeepCodexAppOnItsProvider", func() { provider.KeepCodexAppOnItsProvider(ctx, s.CodexBusy) })
		// and, when settings say to, starts its accounts' next windows as the last reset
		work.Go("provider.KeepClaudeWindowsWarm", func() { provider.KeepClaudeWindowsWarm(ctx, warmClaude) })
		// and signs agy in to its next account when the one it is on runs
		// low, when the user turned that on (#1908)
		work.Go("provider.KeepAgyOnAnAccountWithRoom", func() { provider.KeepAgyOnAnAccountWithRoom(ctx) })
		// and spends a Codex reset about to run out unused, for the accounts
		// that let it
		work.Go("provider.KeepResetsFromRunningOut", func() { provider.KeepResetsFromRunningOut(ctx) })
		// and moves usage.jsonl into a gzipped part of the log once it is
		// long, so a gateway that runs for months doesn't grow it forever
		work.Go("usage.KeepLogRotated", func() { usage.KeepLogRotated(ctx) })
		// and moves the built-in subscriptions being retired onto their plugins
		work.Go("provider.KeepRetiringMoved", func() { provider.KeepRetiringMoved(ctx) })
		// and looks up which region the Claude accounts' way out to the
		// internet is in, through each of their proxies (internal/egress)
		work.Go("egress.Keep", func() { egress.Keep(ctx, provider.HasClaudeAccounts) })
		work.Go("provider.KeepPluginsListed", func() { provider.KeepPluginsListed(ctx) }) // models a plugin's vendor drops or adds, while magpie runs
		work.Go("provider.KeepNewListed", func() { provider.KeepNewListed(ctx) })         // accounts signed in after the gateway started
		// and renews the plugins' sign-ins as they come due, used or not (#5080)
		work.Go("provider.KeepPluginsSignedIn", func() { provider.KeepPluginsSignedIn(ctx) })
		// and those a signed-in account's vendor adds (a ChatGPT plan's new GPT)
		work.Go("provider.KeepAccountsListed", func() { provider.KeepAccountsListed(ctx) })
		// and fetches the lists of the providers the user asked to keep fresh (#2135)
		work.Go("provider.KeepListsFresh", func() { provider.KeepListsFresh(ctx) })
		// and follows a Remote magpie's list as it changes there (KaCli)
		work.Go("provider.KeepRemoteListsFollowed", func() { provider.KeepRemoteListsFollowed(ctx) })
		// and reads the group rate of each key of a relay given a top-up rate (@YIXIE233 on X)
		work.Go("provider.KeepKeyRatesRead", func() { provider.KeepKeyRatesRead(ctx) })
		// and keeps the community's plugins up to date, noting others' updates, and the Bun they run on
		work.Go("plugin.KeepUpdated", func() { plugin.KeepUpdated(ctx) })
		work.Go("plugin.KeepBunUpdated", func() { plugin.KeepBunUpdated(ctx) })
		for _, f := range s.WhileServing {
			work.Go(loopName(f), func() { f(ctx) })
		}
	})
	// letGo ends that work, waits for it, for loopsEndFor at most, and
	// lets the lock go: as ctx ends, beside the drain, or as the server
	// fails before
	letGo := sync.OnceFunc(func() {
		stopWork()
		if still := work.end(); len(still) > 0 {
			log.Printf("gateway: letting go of %s with %s still running %s after its end: the next MegaPie's work may begin beside it", servingLockFile, strings.Join(still, ", "), loopsEndFor)
		}
		releaseServing()
	})
	defer letGo()
	// and keeps macOS from App Napping the process the agents wait on (#6261)
	defer awake.NoNap()()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		// the work only it does ends with ctx, and the next magpie takes
		// it then: beside the drain, which waits for none of it
		go letGo()
		s.endStreams()
		c, cancel := context.WithTimeout(context.Background(), s.drainFor())
		defer cancel()
		if s.handingOver() {
			// another magpie takes every connection from here: this one
			// stops taking them, and each one it took, new or kept alive,
			// has its next request read before Shutdown, which closes one
			// it reads after it began unanswered (#3568, #3451)
			s.stopAccepting()
			s.unread.wait(c)
		}
		// a socket's connection was taken from the server (hijacked), so
		// Shutdown doesn't wait for it: each ends after its turn in flight
		sockets := make(chan struct{})
		// a realtime session has no turn to wait for: it is closed going
		// away, and its client opens a new one
		s.realtimes.end()
		go func() { defer close(sockets); s.drainSockets(c); s.realtimes.wait(c) }()
		s.shutdownServer(srv, c)
		<-sockets
		s.active.waitForCut()
		s.subscription.abortAll()
		close(s.sessionsSaved)
		provider.FlushServed()       // what answered last, kept for the next start and the CLI
		provider.FlushQuotaHistory() // the accounts' readings since the last write
		provider.FlushClientShapes() // the headers a test asked as Claude Code or Codex goes with
		flushSticks()                // who answered which conversation, for the next start or the magpie handed over to
		if s.Library != nil {
			s.Library.Stop()
		}
	}()
	// ended waits for the drain and what it writes, then for every loop
	// started beside the server, once ctx has ended: none writes into the
	// config folder once this returns
	ended := func() {
		s.unread.stop()
		<-drained
		if still := endLoops(&bg, &work); len(still) > 0 {
			log.Printf("gateway: ending with %s still running %s after its end", strings.Join(still, ", "), loopsEndFor)
		}
	}
	for {
		err := srv.Serve(ln)
		// or stopAccepting closed it: what this one took finishes once ctx ends
		if err == nil || errors.Is(err, http.ErrServerClosed) || s.notAccepting.Load() {
			ended()
			return nil
		}
		// Relisten closed it to move the gateway: serve the one it opened
		s.lnMu.Lock()
		next := s.ln
		s.lnMu.Unlock()
		if next == ln {
			// The server failed. Returning at once left its drain, and the
			// saves in it, to begin whenever the caller's ctx ended, with
			// no one waiting for them: `magpie serve` exited without the
			// last seconds of what was sent, and the window's next gateway
			// could start beside a drain that ends the hub's servers.
			stop()
			ended()
			return err
		}
		ln = next
	}
}

// shutdownServer ends srv's serving: the requests in flight are given
// the drain to finish, and the ones still answering when the drain is
// over are cut.
//
// A listener closed before the shutdown is not a cut request: the shutdown
// closes it again, which says the network connection is closed, and is not
// read as requests cut in flight (#7729).
func (s *Server) shutdownServer(srv *http.Server, c context.Context) {
	err := srv.Shutdown(c)
	if err == nil || errors.Is(err, net.ErrClosed) {
		return
	}
	// the requests still answering are cut where they are, and
	// an agent streaming one reads a reply broken off (Codex:
	// "error decoding response body")
	log.Printf("gateway: ending after %s with requests still in flight; they are cut (%v)", s.drainFor(), err)
	s.active.cut()
	srv.Close()
}

// Handler routes the client APIs.
func (s *Server) Handler() http.Handler {
	s.initHTTP()
	return s.handler
}

func (s *Server) clientHandler() http.Handler {
	mux := s.routes()
	// the goroutine dump first, ahead of every lock the rest can be stuck
	// on (dumpFirst)
	// a socket's turns go through all of it again (socketEntry); the
	// agent's Retry-After is bounded on the way out (retryCapped); a
	// caller the gateway is shared with isn't told how it was routed
	// (routingUntold); a voice call's id is out of the address before
	// any of it can log one (takeVoiceCall)
	next := s.keySlots(mux, mux)
	next = s.keySessions(mux, next)
	next = agentHeld(next)
	next = remoteHeld(next)
	next = keyLimited(next)
	next = keptBodyRequests(next)
	next = withCaller(next)
	next = keySurfaceGuard(mux, next)
	next = readOnlyGuard(mux, next)
	next = routingUntold(next)
	next = callerGuard(next)
	next = corsGuard(next)
	next = holdCatalog(next)
	next = headerLogged(next)
	next = s.counted(next)

	next = voiceCallTaken(next)
	next = geminiV1(next)
	next = s.dumpFirst(next)
	next = socketEntry(next)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		if strings.HasPrefix(path, "/mcp/") || path == OwnMCPPath || path == MCPReconnectPath {
			if !sections.Current().Allows("mcp") || (!local(r) && !remoteHubAllowed(r, access.Caller(r.Context()))) {
				http.NotFound(w, r)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

// routes are the client APIs, each by its pattern: readOnlyGuard reads
// which one a request is for, and TestReadOnlyKeyEveryRoute that each is
// judged for a read-only key.
func (s *Server) routes() *routeMux {
	mux := &routeMux{ServeMux: http.NewServeMux()}
	mux.HandleFunc("GET /{$}", s.info)
	// an OpenAI-compatible base URL answers too: Empryo lists a provider with
	// no key of its own only when its baseURL does
	mux.HandleFunc("GET /v1", s.info)
	mux.HandleFunc("GET /v1/{$}", s.info)
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("GET /models", s.models)
	mux.HandleFunc("GET /v1/models/{id...}", s.model)
	mux.HandleFunc("GET /muse-code/models", s.museModels)
	// Claude Desktop's third-party gateway looks for one here before it
	// takes the address
	mux.HandleFunc("GET /api/hello", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"name": "magpie", "version": Version})
	})
	// the Ollama API's model routes, for a client that takes a custom
	// endpoint only as an Ollama server (ollama.go)
	mux.HandleFunc("GET /api/version", s.ollamaVersion)
	mux.HandleFunc("GET /api/tags", s.ollamaTags)
	mux.HandleFunc("POST /api/show", s.ollamaShow)
	// and its chat routes, for a client that chats only through them
	// (Zed's Ollama provider; ollama_chat.go)
	mux.HandleFunc("POST /api/chat", s.ollamaChat(false))
	mux.HandleFunc("POST /api/generate", s.ollamaChat(true))
	mux.HandleFunc("GET /v1/magpie/quotas", s.quotas)
	mux.HandleFunc("POST "+ClaudeCheckPath, s.claudeCheck)
	// CLIProxyAPI's management API, its usage reads alone, for a reader
	// of a hub's limits (T3 Code, #7402; cliproxy_mgmt.go)
	mux.HandleFunc(mgmtAuthFilesPattern, s.mgmtAuthFiles)
	mux.HandleFunc(mgmtAPICallPattern, s.mgmtAPICall)
	mux.HandleFunc(mgmtPattern, s.mgmtNotFound)
	mux.HandleFunc("GET "+AccountsPath, s.accountsList)
	mux.HandleFunc("GET /v1/magpie/usage", s.usageSummary)
	mux.HandleFunc("GET /v1/magpie/usage/requests", s.usageRequests)
	mux.HandleFunc("GET "+provider.RemoteUsagePath, s.usageDays)
	mux.HandleFunc("POST /v1/magpie/usage/requests", s.usageIngest)
	mux.HandleFunc("GET /v1/magpie/quotas/history", s.quotasHistory)
	mux.HandleFunc("GET "+provider.RemoteCardsPath, s.quotaCards)
	mux.HandleFunc("GET "+provider.RemoteAgentModelsPath, s.sharedAgentModels)
	mux.HandleFunc("POST "+AgentConfigPath, s.agentConfig)
	mux.HandleFunc("POST "+provider.RemoteAgentReportPath, s.agentReport)
	mux.HandleFunc("POST "+provider.RemoteRefreshPath, s.quotaCardsRefresh)
	mux.HandleFunc("POST "+provider.RemoteCodexResetPath, s.codexReset)
	mux.HandleFunc("GET /v1/magpie/route", s.sessionRoute)
	mux.HandleFunc("GET "+provider.RemotePlanPath, s.remotePlan)
	mux.HandleFunc("GET /v1/magpie/trace", s.gatewayTrace)
	mux.HandleFunc("GET "+DoctorPath, s.doctor)
	// a rest lifted from a magpie here that doesn't serve the gateway
	// (unrest_owner.go)
	mux.HandleFunc("POST "+UnrestPath, s.unrestAsked)
	// and an MCP server the hub holds connected to anew (hub_reconnect.go)
	mux.HandleFunc("POST "+MCPReconnectPath, s.mcpReconnectAsked)
	// and a reading's word on an account, made there (told_owner.go)
	mux.HandleFunc("GET "+ToldPath, s.toldAsked)
	mux.HandleFunc("POST "+ToldPath, s.toldAsked)
	mux.HandleFunc("GET "+routeSnapshotPath, s.routeSnapshot)
	mux.HandleFunc("GET "+routeEventsPath, s.routeEvents)
	mux.HandleFunc("GET /v1/magpie/concurrency", s.concurrency)
	mux.HandleFunc("GET /v1/magpie/limit", s.keyLimit)
	// the management API, for a key that may manage magpie (admin.go)
	mux.HandleFunc(AdminPath, s.admin)
	mux.HandleFunc("GET "+OwnMCPPath, s.ownMCPList)
	// short-lived keys, issued by a key let issue them or from loopback
	// (issue_keys.go)
	mux.HandleFunc("POST "+KeysPath, s.issueKey)
	mux.HandleFunc("GET "+KeysPath, s.issuedKeys)
	mux.HandleFunc("DELETE "+KeysPath+"/{id}", s.revokeIssuedKey)
	// a magpie's proof that it holds a gateway key, asked with no key by
	// another magpie looking for it at a new address (remote_prove.go)
	mux.HandleFunc("POST "+provider.RemoteProvePath, s.prove)
	mux.HandleFunc("GET "+KeyPagePath, s.keyPage)
	mux.HandleFunc("GET "+keyPageData, s.keyInfo)
	// the Claude Code processes the Claude subscription runs, for magpie
	// claude-code runs (loopback only)
	mux.HandleFunc("GET "+ClaudeRunsPath, s.claudeRuns)
	// a heap profile of this process, for magpie heap (loopback only)
	mux.HandleFunc("GET "+HeapPath, s.heapProfile)
	// a CPU profile of this process over some seconds, for magpie cpu
	// (loopback only)
	mux.HandleFunc("GET "+CPUPath, s.cpuProfile)
	// every goroutine's stack and wait, for magpie goroutines (loopback
	// only)
	mux.HandleFunc("GET "+GoroutinesPath, s.goroutineDump)
	mux.HandleFunc("POST /v1/chat/completions", s.handle(provider.Chat))
	mux.HandleFunc("POST /chat/completions", s.handle(provider.Chat))
	mux.HandleFunc("POST /v1/responses", s.handle(provider.Responses))
	mux.HandleFunc("POST /responses", s.handle(provider.Responses))
	mux.HandleFunc("POST /v1/responses/compact", s.responsesCompact)
	mux.HandleFunc("POST /responses/compact", s.responsesCompact)
	mux.HandleFunc("GET /v1/responses", s.responsesOverHTTP)
	mux.HandleFunc("GET /responses", s.responsesOverHTTP)
	mux.HandleFunc("POST /v1/messages", keepsSignIn(s.handle(provider.Anthropic)))
	mux.HandleFunc("POST /messages", keepsSignIn(s.handle(provider.Anthropic)))
	mux.HandleFunc("POST /v1/systemone", s.serveSystemOne)
	// Codex's web.run tool (anton on Discord)
	mux.HandleFunc("POST /v1"+AlphaSearchPath, s.alphaSearch)
	mux.HandleFunc("POST "+AlphaSearchPath, s.alphaSearch)
	mux.HandleFunc("POST /v1/messages/count_tokens", keepsSignIn(s.countTokens))
	mux.HandleFunc("POST /v1/images/generations", s.imagesAsked(false))
	mux.HandleFunc("POST /images/generations", s.imagesAsked(false))
	mux.HandleFunc("POST /v1/images/edits", s.imagesAsked(true))
	mux.HandleFunc("POST /images/edits", s.imagesAsked(true))
	mux.HandleFunc("POST /v1/embeddings", s.retrieve("/embeddings", "embeddings"))
	mux.HandleFunc("POST /embeddings", s.retrieve("/embeddings", "embeddings"))
	mux.HandleFunc("POST /v1/rerank", s.retrieve("/rerank", "rerank"))
	mux.HandleFunc("POST /rerank", s.retrieve("/rerank", "rerank"))
	// OpenAI's Decisions API, typed answers to questions on one input
	mux.HandleFunc("POST /v1/decisions", s.decide)
	mux.HandleFunc("POST /decisions", s.decide)
	// speech to text, for a client's voice input (#2053)
	mux.HandleFunc("POST /v1/audio/transcriptions", s.transcribe("/audio/transcriptions", "transcriptions"))
	mux.HandleFunc("POST /audio/transcriptions", s.transcribe("/audio/transcriptions", "transcriptions"))
	mux.HandleFunc("GET /v1/realtime", s.realtime)
	mux.HandleFunc("GET /realtime", s.realtime)
	// Codex joining a voice call, whose id takeVoiceCall took off the path
	mux.HandleFunc("GET "+voiceLivePath, s.codexVoice)
	mux.HandleFunc("POST /v1/audio/translations", s.transcribe("/audio/translations", "translations"))
	mux.HandleFunc("POST /audio/translations", s.transcribe("/audio/translations", "translations"))
	mux.HandleFunc("POST /v1/audio/speech", s.speak)
	mux.HandleFunc("POST /audio/speech", s.speak)
	mux.HandleFunc("POST /v1/videos", s.videosCreate)
	mux.HandleFunc("POST /videos", s.videosCreate)
	mux.HandleFunc("GET /v1/videos/{id}", s.videosGet)
	mux.HandleFunc("GET /videos/{id}", s.videosGet)
	mux.HandleFunc("GET /v1/videos/{id}/content", s.videosContent)
	mux.HandleFunc("GET /videos/{id}/content", s.videosContent)
	// a provider's own API, as it is, at its host (native.go)
	for _, m := range nativeMethods {
		mux.HandleFunc(m+" "+NativePath+"{provider}/{path...}", s.native)
	}
	mux.HandleFunc("POST "+claudeMCPPath+"{token}", s.subscription.mcpCall)
	mux.HandleFunc("/mcp/{name}", s.mcpProxy)
	mux.HandleFunc("/mcp/run/{name}", s.runMCP)
	mux.HandleFunc(SettingsMCPPath, s.settingsMCP)
	mux.HandleFunc(HubMCPPath+"{agent}", s.hubMCP)
	mux.HandleFunc(HubMCPAll, s.hubMCP)
	mux.HandleFunc(CodexPath+"/", s.codexBackend)
	mux.HandleFunc("GET "+CodexCatalogPath, s.codexCatalog)
	mux.HandleFunc("GET /v1beta/models", s.geminiModels)
	mux.HandleFunc("POST /v1beta/models/{call...}", s.gemini)
	mux.HandleFunc("POST "+interactionsPath, s.interactions)
	mux.HandleFunc("POST "+interactionsQuotaPath, s.interactions)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, provider.Chat, http.StatusNotFound, "MegaPie serves /v1/chat/completions, /v1/responses, /v1/messages, /v1/systemone, /v1/images/generations, /v1/images/edits, /v1/videos, /v1/embeddings, /v1/rerank, /v1/decisions, /v1/audio/transcriptions, /v1/audio/translations, /v1/audio/speech, /v1/realtime (WebSocket), /v1/live (Codex's voice, WebSocket), /v1beta/models/*, /v1beta/interactions, /v1beta/interactions:createPerUserQuota")
	})
	return mux
}

// responsesOverHTTP answers a GET on /v1/responses. A WebSocket upgrade
// is Responses over a WebSocket (#1005, #4058), each turn served as its
// POST is (responses_ws.go). A plain GET is told to POST.
func (s *Server) responsesOverHTTP(w http.ResponseWriter, r *http.Request) {
	if wantsSocket(r) && s.serveResponsesSocket(w, r) {
		return
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		writeError(w, provider.Responses, http.StatusUpgradeRequired, "MegaPie relays Responses over HTTP only: send POST /v1/responses (streamed as SSE); Responses over a WebSocket is not served")
		return
	}
	w.Header().Set("Allow", "POST")
	writeError(w, provider.Responses, http.StatusMethodNotAllowed, "POST /v1/responses")
}

// catalogSize is how many models the catalog has, as info says, kept by
// provider.StampNow: every magpie on this computer asks another which
// it is (ServedBy, a window's every 15s, each look at its state while it
// doesn't serve), and each question built the whole catalog to count it,
// 5.4 GB of a day's 36 GB of allocations.
var catalogSize stamped[struct{}, int]

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	out := map[string]any{"name": "magpie", "version": Version, "models": catalogSize.get(struct{}{}, func() int { return len(provider.Catalog()) }), "window": Window,
		"apis": []string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1/systemone", "/v1beta/models/{model}:generateContent", interactionsPath, interactionsQuotaPath, "/v1/images/generations", "/v1/images/edits", "/v1/videos", NativePath + "{provider}/{path}", "/v1/embeddings", "/v1/rerank", "/v1/decisions", "/v1/audio/transcriptions", "/v1/audio/translations", "/v1/audio/speech", "/v1/realtime", voiceLivePath, "/v1/magpie/quotas", "/v1/magpie/quotas/history", AccountsPath, "/v1/magpie/usage", "/v1/magpie/usage/requests", provider.RemoteUsagePath, "/v1/magpie/route", provider.RemotePlanPath, "/v1/magpie/trace", DoctorPath, OwnMCPPath, HubMCPAll, HubMCPPath + "{agent}"}}
	if !local(r) || !sections.On("mcp") {
		out["apis"] = slices.DeleteFunc(out["apis"].([]string), func(api string) bool { return strings.HasPrefix(api, "/mcp/") || api == OwnMCPPath })
	} else {
		for _, o := range ownMCP() {
			out["apis"] = append(out["apis"].([]string), o.Path)
		}
	}
	// whether this is the magpie that asked (selfproof.go): told to anyone,
	// as it proves nothing to one without the secret
	if n := r.URL.Query().Get(SelfParam); n != "" && len(n) <= 128 {
		if p := SelfProof(n); p != "" {
			out["self"] = p
		}
	}
	// which process serves, for another magpie on this computer to name it
	// on its Routing page (#2606); not told to another machine
	if local(r) {
		out["pid"], out["serves"] = os.Getpid(), Serves
	}
	// a gateway ending (Drain) is no longer ready: `magpie healthcheck`,
	// a container's probe, fails on it, so a load balancer sends new
	// requests to another while this one finishes its own
	if s.draining.Load() {
		out["draining"] = true
		writeJSON(w, http.StatusServiceUnavailable, out)
		return
	}
	writeJSON(w, 200, out)
}

const quotasRefused = "MegaPie's quotas are told to another machine " + sharingRequiredWithHeaders

// quotas is what is left of every subscription, plan and key magpie has,
// for an agent choosing where to send its work (magpie quota --json is the
// same). It names the accounts and their balances, so it answers this
// machine, and another only with an enabled gateway key, which lanGuard
// asks of it while the gateway is shared or MAGPIE_ADDR puts it on the
// network. A key held to a budget, models or accounts is someone else's
// to use and is told none of it (refuseHeld), as are quotasHistory,
// quotaCards, quotaCardsRefresh and concurrency; one its owner lets be
// told its quotas is told those of what it may use (scopeQuotas, #2216).
func (s *Server) quotas(w http.ResponseWriter, r *http.Request) {
	if !local(r) && !sharedWith(r) {
		writeError(w, provider.Chat, http.StatusForbidden, quotasRefused)
		return
	}
	scope, ok := scopeQuotas(w, r)
	if !ok {
		return
	}
	// ?kept=1: what was last read, no vendor asked (magpie statusline,
	// run on every message, #1997); &holds=0 leaves out each window's
	// whole, a pass over the usage log a status line never shows
	if q := r.URL.Query(); q.Get("kept") == "1" {
		report := provider.KeptQuotaReport
		if q.Get("holds") == "0" {
			report = provider.KeptQuotaLines
		}
		writeJSON(w, 200, map[string]any{"object": "list", "data": scope.quotas(report(time.Now()))})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 12*time.Second)
	defer cancel()
	writeJSON(w, 200, map[string]any{"object": "list", "data": scope.quotas(provider.QuotaReport(ctx, time.Now()))})
}

// quotasHistory is what was left of each account's windows over time, as
// this magpie (and the computers sharing usage with it) read them (#651):
// ?days= back (45 at most), ?provider= and ?user= to pick an account.
// /v1/magpie/quotas stays the snapshot.
func (s *Server) quotasHistory(w http.ResponseWriter, r *http.Request) {
	if !local(r) && !sharedWith(r) {
		writeError(w, provider.Chat, http.StatusForbidden, quotasRefused)
		return
	}
	scope, ok := scopeQuotas(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	writeJSON(w, 200, map[string]any{"object": "list", "data": scope.histories(provider.QuotaHistories(provider.QuotaHistorySince(q.Get("days"), time.Now()), q.Get("provider"), q.Get("user")))})
}

// quotaCards is the Usage page's cards as this magpie last read them, for
// another magpie that has this one as its provider (remote-magpie) to
// show: its own cache, however old, and no vendor asked for it.
func (s *Server) quotaCards(w http.ResponseWriter, r *http.Request) {
	if !local(r) && !sharedWith(r) {
		writeError(w, provider.Chat, http.StatusForbidden, quotasRefused)
		return
	}
	scope, ok := scopeQuotas(w, r)
	if !ok {
		return
	}
	writeCards(w, r, scope)
}

// sharedAgentModels tells another magpie that has this one as its
// provider the models this computer's agents are on, so its own agents
// start on them and follow a change made here (KoiLx0 on X). Asked as the
// Library is: this computer, or a full-access key of a magpie shared on
// the local network.
func (s *Server) sharedAgentModels(w http.ResponseWriter, r *http.Request) {
	if !local(r) && !sharedWith(r) {
		writeError(w, provider.Chat, http.StatusForbidden, "MegaPie's agent models are told to another machine "+sharingRequiredWithHeaders)
		return
	}
	if heldKey(access.Caller(r.Context())) {
		refuseHeld(w, r, heldQuotasOff)
		return
	}
	if s.Agents.SharedModels == nil {
		writeError(w, provider.Chat, http.StatusNotFound, "this MegaPie has no agents to tell")
		return
	}
	b, err := s.Agents.SharedModels()
	if err != nil {
		writeError(w, provider.Chat, http.StatusInternalServerError, "reading the agents' models: "+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Write(b)
}

// remoteRefreshes is when another magpie last had each card read again
// here: one refreshed by hand is read at most once in remoteRefreshGap,
// however often it is asked, so the vendor sees no more than this
// computer's own refresh button would make it.
var remoteRefreshes = struct {
	sync.Mutex
	at map[string]time.Time
}{at: map[string]time.Time{}}

const remoteRefreshGap = 30 * time.Second

// quotaCardsRefresh is a card's refresh pressed on another magpie: the
// card (?provider=, &user=) is read again here, or every card when none
// is named, then the cards are answered as quotaCards answers them.
func (s *Server) quotaCardsRefresh(w http.ResponseWriter, r *http.Request) {
	if !local(r) && !sharedWith(r) {
		writeError(w, provider.Chat, http.StatusForbidden, quotasRefused)
		return
	}
	scope, ok := scopeQuotas(w, r)
	if !ok {
		return
	}
	id, user := r.URL.Query().Get("provider"), r.URL.Query().Get("user")
	// a card this magpie has from a Remote magpie of its own, which it
	// passes on (provider.CachedCards), is read again there; the card
	// standing for that remote itself, and any other id with a "/", is
	// none this magpie tells
	if remote := provider.IsRemoteCard(id); strings.Contains(id, "/") && !remote || remote && !strings.Contains(id, "/") {
		writeError(w, provider.Chat, http.StatusBadRequest, "this MegaPie reads again only the cards it tells")
		return
	}
	// a key told only some cards (#2216) has only those read again: a
	// card it isn't told is refused, as if held, and with none named
	// each card it is told is read, not every account here
	if scope != nil && id != "" && !scope.card(id, user) {
		refuseHeld(w, r, heldRefused)
		return
	}
	key := id + "|" + strings.ToLower(user)
	remoteRefreshes.Lock()
	due := time.Since(remoteRefreshes.at[key]) >= remoteRefreshGap
	if due {
		remoteRefreshes.at[key] = time.Now()
	}
	remoteRefreshes.Unlock()
	if due {
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		switch {
		case id != "":
			provider.RefreshUsage(ctx, id, user)
		case scope != nil:
			provider.RefreshEach(ctx, scope.cards(provider.CachedCards(time.Now())))
		default:
			provider.ReadAllCards(ctx)
		}
		cancel()
	}
	writeCards(w, r, scope)
}

// codexResetsAsked are the Codex accounts a reset is being spent on now
// (codexReset): a second ask while the first is out is refused, not
// spent as well.
var codexResetsAsked = struct {
	sync.Mutex
	m map[string]bool
}{m: map[string]bool{}}

// codexReset spends one of a Codex account's rate-limit resets, as the
// Usage page's "Use a reset" does (provider.SpendCodexReset, the same
// code), asked by another magpie's card or an app holding a gateway key
// (#3850, prgrmrwy). A reset can't be undone, so beyond what
// quotaCardsRefresh asks it takes a gateway key, from this computer too,
// never one that is read-only (readOnlyGuard refuses that before here)
// nor one held to a budget, models or accounts: a browser page or an app the gateway lets in on loopback
// without a key (Origin null, an app's scheme, a *.localhost page) is
// refused, as is a request with no key at all. The account is named
// (?user=), never "whichever is signed in", which a caller elsewhere
// can't see; ?credit= picks one of its resets.each.
func (s *Server) codexReset(w http.ResponseWriter, r *http.Request) {
	if !local(r) && !sharedWith(r) {
		writeError(w, provider.Chat, http.StatusForbidden, quotasRefused)
		return
	}
	who := access.Caller(r.Context())
	if who.KeyID == "" || who.ReadOnly {
		writeError(w, provider.Chat, http.StatusUnauthorized, "using a Codex reset can't be undone, so it takes an enabled MegaPie gateway key with full access ("+gatewayAccessPath+"), sent as Authorization: Bearer <key> or x-api-key, from this computer too; or use it on this computer's Usage page")
		return
	}
	// a key held to a budget, models or accounts is someone else's to
	// use: told some cards (#2216) or none, it spends no reset of the
	// owner's
	if refuseHeld(w, r, "this gateway key is held to a budget, models or accounts, so it uses none of this MegaPie's Codex resets: use a key with full access") {
		return
	}
	q := r.URL.Query()
	user, credit := strings.TrimSpace(q.Get("user")), q.Get("credit")
	if user == "" {
		writeError(w, provider.Chat, http.StatusBadRequest, "name the Codex account whose reset is used: ?user=<its email>")
		return
	}
	key := strings.ToLower(user)
	codexResetsAsked.Lock()
	busy := codexResetsAsked.m[key]
	codexResetsAsked.m[key] = true
	codexResetsAsked.Unlock()
	if busy {
		writeError(w, provider.Chat, http.StatusConflict, "a reset of "+user+" is being used already; read its card to see what it did")
		return
	}
	defer func() {
		codexResetsAsked.Lock()
		delete(codexResetsAsked.m, key)
		codexResetsAsked.Unlock()
	}()
	log.Printf("Codex reset of %s asked by gateway key %q", user, who.KeyName)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	out, err := provider.SpendCodexReset(ctx, user, credit)
	cancel()
	if err != nil {
		writeError(w, provider.Chat, http.StatusBadGateway, err.Error())
		return
	}
	// the card read again, so the cards answered next show its windows
	// started again and a reset fewer
	if out.Code == "reset" {
		read, done := context.WithTimeout(context.WithoutCancel(r.Context()), 15*time.Second)
		provider.RefreshUsage(read, "codex", user)
		done()
	}
	writeJSON(w, 200, out)
}

func modelObject(e provider.Entry) map[string]any {
	type reasoningLevel struct {
		Effort string `json:"effort"`
	}
	levels := make([]reasoningLevel, 0, len(e.Efforts))
	for _, effort := range e.Efforts {
		levels = append(levels, reasoningLevel{Effort: effort})
	}
	// the same levels as plain names, [] when there are none: clients of
	// the Catwalk schema (Crush and kin) read this flat array to know which
	// reasoning efforts a model takes, and drop the effort from requests to
	// a model that names none (#2576). The objects stay for the readers the
	// list already has (catalog.levelsOf reads either)
	flat := append(make([]string, 0, len(e.Efforts)), e.Efforts...)
	m := map[string]any{"id": e.ID, "object": "model", "type": "model", "created": 0, "created_at": "2025-01-01T00:00:00Z",
		"owned_by": e.Provider.ID, "display_name": e.PlainName(), "reasoning": e.Thinks(), "supported_reasoning_levels": levels,
		"reasoning_levels": flat}
	// a routing group's description, the user's note on it (asterwyx on
	// X); a caller the gateway is shared with has none (notesUntold)
	if e.Note != "" {
		m["description"] = e.Note
	}
	// the window, as the names clients read it by: a group's context
	// (magpie group set … context=) included
	if e.Context > 0 {
		m["context_window"], m["context_length"], m["max_input_tokens"] = e.Context, e.Context, e.Context
		// the most it may be raised to, when its vendor takes more than
		// that window at a higher price (Copilot's gpt-6.2-sol: 272K,
		// 1.05M): another magpie that has this one as its provider keeps
		// it as its own model's MaxContext, so its user can raise the
		// window there too (#7296)
		if e.MaxContext > e.Context {
			m["max_context_window"] = e.MaxContext
		}
	}
	// the reply limit, kept within that window as agents are told it
	// (#1438)
	if out := e.PublishedOutput(); out > 0 {
		m["max_output_tokens"] = out
	}
	// for another magpie that has this one as its provider (remote-magpie):
	// the APIs a request for the model goes on as it is, so it sends each
	// one on an API of these rather than having it translated twice, and
	// whether it takes images
	if native := provider.NativeEndpoints(e); len(native) > 0 {
		m["native_endpoints"] = native
	}
	// what it takes and gives: every kind its source listed, audio, video
	// and pdf too, not image alone (#1595)
	if in, out := e.Modalities(); in != nil || out != nil {
		mod := map[string]any{}
		if in != nil {
			mod["input"] = in
		}
		if out != nil {
			mod["output"] = out
		}
		m["modalities"] = mod
	}
	return m
}

// toolsTold says, in an OpenAI-compatible list, that a chat model takes
// tools, by the names clients read it under: models.dev's tool_call
// (beside its reasoning, which modelObject gives) and OpenRouter's
// supported_parameters, whose "tools" Cline, Kilo and kin read before they
// offer a model their tools. Without either, a client that matches what a
// model can do by its id (psikent on Discord: an SSH client) found none
// for a routing group, whose id is the user's own name, and wouldn't hand
// it a tool.
func toolsTold(m map[string]any, e provider.Entry) {
	m["tool_call"] = true
	params := []string{"tools", "tool_choice"}
	if e.Thinks() {
		params = append(params, "reasoning")
	}
	m["supported_parameters"] = params
}

// ratesTold adds the credits a model spends of its subscription, as the
// vendor or its plugin states them (Entry.Rate, RateWas, Free) and magpie's
// own pickers show them (rateTag): rate, the rate before a discount as
// rateWas (0 for none), and free. A model with none stated gets none of the
// three, so a client never reads "0" as free (#8433, chenwulue: Claude Code's
// /model list had no discount where magpie's picker showed hy4flash 0.03×).
func ratesTold(m map[string]any, e provider.Entry) {
	if e.Free || e.Rate > 0 || e.RateWas > 0 {
		m["rate"], m["rateWas"], m["free"] = e.Rate, e.RateWas, e.Free
	}
}

// modelRows builds a chat model's row of /v1/models as every client is
// told it: modelObject, the tools it takes (toolsTold), the credits it
// spends of its subscription (ratesTold), the tiers Codex here is offered
// on it, its price for a caller told prices, and its label. listModels
// and AccountsPath's ?models=full both build their rows here, so a plugin
// reading a model from either reads the same fields.
type modelRows struct {
	tiers   map[string][]any
	priceOf func(provider.Entry) (catalog.Price, bool)
	// prices: magpie_price as well, for another magpie that asks
	// (PricesHeader)
	prices bool
}

// newModelRows is modelRows for r's caller over shown, the entries listed:
// the tiers read once for the list, and the settings, groups and
// providers a price is read from once too (EntryPricer). Prices are told
// only to this computer and to one this magpie is shared with by a gateway
// key, as they are the user's own settings.
func newModelRows(r *http.Request, shown []provider.Entry) modelRows {
	told := local(r) || sharedWith(r)
	rs := modelRows{tiers: codexTiersFor(agentOf(r), shown), prices: told && r.Header.Get(provider.PricesHeader) != ""}
	if told {
		rs.priceOf = provider.EntryPricer(settings.Shared(), provider.GroupFinder())
	}
	return rs
}

// row is e's row, label its name as the agents' lists here call it
// (LabelsFor): with its provider's after it unless the user wants it
// plain, so two providers' models of one name are told apart.
func (rs modelRows) row(e provider.Entry, label string) map[string]any {
	m := modelObject(e)
	toolsTold(m, e)
	ratesTold(m, e)
	if ts := rs.tiers[e.ID]; len(ts) > 0 {
		m["service_tiers"] = ts
	}
	if rs.priceOf != nil {
		if pr, ok := rs.priceOf(e); ok {
			m["pricing"] = catalog.OpenRouterPricing(pr)
			if rs.prices {
				m["magpie_price"] = pr
			}
		}
	}
	m["magpie_label"] = label
	return m
}

// namedForMagpie gives m, e's row in the list another magpie asks for, the
// names that magpie calls it by: magpie_label, and in magpie_by the
// provider serving it, the first in a chain of magpies, for one that names
// its models by it (provider.UpstreamNames, lcc580 on X). A subscription is
// its vendor's in both, as that magpie writes them into what a model reads;
// the name the user gave it here (provider.Provider.Shown) goes beside
// them, for its lists.
func namedForMagpie(m map[string]any, e provider.Entry, vendor, shown string) {
	m["magpie_label"], m["magpie_by"] = vendor, e.ServedBy()
	if shown != vendor {
		m["magpie_label_shown"] = shown
	}
	if by := e.ServedByShown(); by != e.ServedBy() {
		m["magpie_by_shown"] = by
	}
}

// pricedModelObject is modelObject with the model's pricing, as the list
// gives it, for the callers the list tells it to.
func pricedModelObject(r *http.Request, e provider.Entry) map[string]any {
	m := modelObject(e)
	toolsTold(m, e)
	ratesTold(m, e)
	if local(r) || sharedWith(r) {
		if pr, ok := provider.EntryPriceIn(settings.Ref(), provider.GroupFinder(), e); ok {
			m["pricing"] = catalog.OpenRouterPricing(pr)
		}
	}
	return m
}

// cursorLocalModel adds what Cursor Private Inference reads of a model
// (#299): api_types, the APIs it may ask it on — those the model is relayed
// on as it is, so a Claude served on Anthropic Messages is asked there and
// keeps its thinking; any, for one translated anyway — and capabilities,
// its window, output and whether it takes images, without which it falls
// back to Chat and limits of its own.
//
// Its picker (cursor-agent-exec, 3.23.12) keeps a row's capabilities only
// when they say it streams, calls tools and writes text (supports_tool_use,
// supports_streaming, output_modalities); without them it shows the model
// with no Reasoning control (mamba on Discord). Which levels it offers it
// decides itself, from the id after its last "/" (claude-opus-4-7, gpt-5.5,
// gemini-*, which needs supports_reasoning), and it sends a Claude's level
// only on Anthropic Messages, so a Claude any API would do is asked there.
func cursorLocalModel(m map[string]any, e provider.Entry) {
	names := map[string]string{"/v1/chat/completions": "chat_completions", "/v1/responses": "responses", "/v1/messages": "anthropic_messages"}
	types := []string{}
	for _, p := range provider.NativeEndpoints(e) {
		types = append(types, names[p])
	}
	if len(types) == 0 {
		types = []string{"chat_completions", "responses", "anthropic_messages"}
	}
	bare := strings.ToLower(e.ID[strings.LastIndex(e.ID, "/")+1:])
	if strings.HasPrefix(bare, "claude-") && slices.Contains(types, "anthropic_messages") {
		types = []string{"anthropic_messages"}
	}
	m["api_types"] = types
	c := map[string]any{"supports_tool_use": true, "supports_streaming": true, "output_modalities": []string{"text"},
		"supports_reasoning": e.Reasoning || len(e.Efforts) > 0}
	if len(e.Efforts) > 0 {
		c["reasoning_effort"] = e.Efforts
	}
	if e.Context > 0 {
		c["context_length"] = e.Context
	}
	if out := e.PublishedOutput(); out > 0 {
		c["max_output_tokens"] = out
	}
	if e.Images {
		c["supports_vision"] = true
	} else if e.ImageInput != nil {
		c["supports_vision"] = false
	}
	m["capabilities"] = c
}

// mediaNamer names an image, video or retrieval model's row for r: its
// display_name and magpie_label, name and "name · provider", or with
// Model IDs as names for the caller (#8645) its provider/model id for
// both, unless the user named it (provider.ShownName). Another magpie is
// told the names, as its own user's switch names the models there.
func mediaNamer(r *http.Request) func(ref, name, pname string) (string, string) {
	set := settings.Shared()
	if r.Header.Get(provider.DrawersHeader) != "" || r.Header.Get(provider.VideomakersHeader) != "" ||
		r.Header.Get(provider.ServingHeader) != "" || provider.SuffixModeFor(agentOf(r)) != provider.SuffixID {
		return func(_, name, pname string) (string, string) { return name, name + " · " + pname }
	}
	set.IDNames = true // the caller's own mode, not every agent's
	return func(ref, name, _ string) (string, string) {
		n := provider.ShownName(&set, ref, name)
		return n, n
	}
}

// drawerObjects are the image models magpie draws with, as another magpie
// asks for them in its list (provider.DrawersHeader): "kind": "image",
// which an agent's list never has, so it takes none for a model to chat
// with. A gateway key held to some models is told of those alone, as its
// chat list is: models it names that an account it may use serves (#2579).
//
// "output_modalities" restates the private "kind"/"modalities" pair in the
// field OpenAI-compatible clients read to tell a runner from a chat model,
// so their image pickers see these models without a hand-written list. It
// never names text: a row that advertises text output is a chat model to
// those readers.
func drawerObjects(r *http.Request) []map[string]any {
	who, held := keyListHolds(r)
	named := mediaNamer(r)
	var out []map[string]any
	barred := barredFor(heldAs(r)) // kept to other agents
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() || slices.Contains(barred, p.ID) {
			continue
		}
		// less those unticked in its editor, as Settings › Models › Images lists them
		for _, m := range OfferedDrawers(p) {
			if held && !who.VisibleModel(&p, m.ID) {
				continue
			}
			name, label := named(p.ID+"/"+m.ID, cmp.Or(m.Name, m.ID), p.Name)
			o := map[string]any{"id": p.ID + "/" + m.ID, "object": "model", "type": "model", "kind": "image", "created": 0,
				"owned_by": p.ID, "display_name": name, "magpie_label": label,
				"output_modalities": []string{"image"},
				"modalities":        map[string]any{"input": []string{"text"}, "output": []string{"image"}},
				"magpie_via":        catalog.ViaHere(m.Via)}
			// the endpoints it is drawn through, in new-api's words, which
			// Cherry Studio's new-api provider reads its kind from
			// (listModels.ts newApiFetcher): image-generation first
			ends := []string{"image-generation"}
			if m.Images {
				o["modalities"] = map[string]any{"input": []string{"text", "image"}, "output": []string{"image"}}
				ends = append(ends, "image-edit")
			}
			o["supported_endpoint_types"] = ends
			// one Automatic never draws with here (a WorkBuddy plan's,
			// each image its credits), so another magpie's doesn't either
			if drawsWorkBuddy(p) || m.PickedOnly {
				o["magpie_picked_only"] = true
			}
			out = append(out, o)
		}
	}
	return out
}

// videomakerObjects are the video models magpie makes videos with, as
// another magpie asks for them (provider.VideomakersHeader): "kind": "video",
// and "output_modalities" ["video"] as drawerObjects' rows say image (#3057).
// A gateway key held to some models or accounts is told of those alone,
// as its chat list is (#2579).
func videomakerObjects(r *http.Request) []map[string]any {
	who, held := keyListHolds(r)
	named := mediaNamer(r)
	var out []map[string]any
	barred := barredFor(heldAs(r)) // kept to other agents
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() || slices.Contains(barred, p.ID) {
			continue
		}
		for _, m := range OfferedVideomakers(p) {
			if held && !who.VisibleModel(&p, m.ID) {
				continue
			}
			name, label := named(p.ID+"/"+m.ID, cmp.Or(m.Name, m.ID), p.Name)
			o := map[string]any{"id": p.ID + "/" + m.ID, "object": "model", "type": "model", "kind": "video", "created": 0,
				"owned_by": p.ID, "display_name": name, "magpie_label": label,
				"output_modalities":        []string{"video"},
				"modalities":               map[string]any{"input": []string{"text", "image"}, "output": []string{"video"}},
				"supported_endpoint_types": []string{"openai-video"},
				"magpie_via":               catalog.ViaHere(m.Via)}
			// as drawerObjects' rows say it
			if filmsWorkBuddy(p) || m.PickedOnly {
				o["magpie_picked_only"] = true
			}
			out = append(out, o)
		}
	}
	return out
}

// MediaPaths is the route the gateway serves each kind of model on that
// agents don't chat with, by the kind /v1/models?kind= names it: what
// /v1/models' rows say as native_endpoints, and what the Gateway page shows
// under each kind (SeraphHsing on X). An image model that takes images is
// asked on /v1/images/edits too.
var MediaPaths = map[string]string{
	provider.KindImage:          "/v1/images/generations",
	provider.KindVideo:          "/v1/videos",
	catalog.ServesEmbedding:     "/v1/embeddings",
	catalog.ServesRerank:        "/v1/rerank",
	catalog.ServesTranscription: "/v1/audio/transcriptions",
	catalog.ServesSpeech:        "/v1/audio/speech",
	KindDecision:                "/v1/decisions",
}

// retrievalObjects are the models of kind's API other than chat, images
// and video that magpie serves: embedding or rerank models on
// /v1/embeddings or /v1/rerank (RetrievalModels), text-to-speech or
// speech-to-text ones on /v1/audio/speech or /v1/audio/transcriptions
// (provider.AudioModels, those Settings › Models › Speech offers), an
// OpenAI key's Decisions models on /v1/decisions
// (provider.OpenAIDecisionModels), as a client asks for them
// (?kind=embedding,rerank,speech,transcription,decision, listKinds) or
// another magpie does (provider.ServingHeader; never the Decisions ones,
// listModels): "kind" is the API's ("embedding", "rerank", "speech",
// "transcription", "decision"), each provider's by "provider/model", the
// id the route takes.
// supported_endpoint_types is new-api's word for the route, which Cherry
// Studio's new-api provider reads the model's kind from (listModels.ts
// ENDPOINT_TYPE_ALIASES: "embeddings", "jina-rerank"); an audio or
// Decisions model's has no such word. The list omits models unticked in the provider's editor
// (provider.HiddenAPIModels; a request that names one is still served),
// and a gateway key held to some models or accounts is told of those
// alone, as its chat list is (#2579).
func retrievalObjects(r *http.Request, kind string) []map[string]any {
	named := mediaNamer(r)
	path, ends := MediaPaths[kind], []string{"embeddings"}
	switch kind {
	case catalog.ServesRerank:
		ends = []string{"jina-rerank"}
	case catalog.ServesSpeech, catalog.ServesTranscription, KindDecision:
		ends = nil
	}
	var out []map[string]any
	for _, l := range retrievalListed(r, kind) {
		p, m := l.p, l.m
		name, label := named(p.ID+"/"+m.ID, cmp.Or(m.Name, m.ID), p.Name)
		o := map[string]any{"id": p.ID + "/" + m.ID, "object": "model", "type": "model", "kind": kind, "created": 0,
			"owned_by": p.ID, "display_name": name, "magpie_label": label,
			"native_endpoints": []string{path},
			"magpie_via":       catalog.ViaHere(m.Via)}
		if ends != nil {
			o["supported_endpoint_types"] = ends
		}
		if m.Context > 0 {
			o["context_window"] = m.Context
		}
		out = append(out, o)
	}
	return out
}

// listedModel is a model of a provider's.
type listedModel struct {
	p provider.Provider
	m catalog.Model
}

// retrievalListed are the models of kind's API /v1/models?kind= lists
// for r (retrievalObjects): apiListed of every provider switched on,
// those a gateway key held to some models may use alone.
func retrievalListed(r *http.Request, kind string) []listedModel {
	who, held := keyListHolds(r)
	if !held {
		who = access.Identity{}
	}
	var out []listedModel
	barred := barredFor(heldAs(r)) // kept to other agents
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() || slices.Contains(barred, p.ID) {
			continue
		}
		for _, m := range apiListed(p, kind, who) {
			if held && !who.VisibleModel(&p, m.ID) {
				continue
			}
			out = append(out, listedModel{p, m})
		}
	}
	return out
}

// servedModels are p's models of kind's API as retrievalObjects lists
// them: its speech or transcription models as Settings › Models › Speech
// offers them (AudioModels: the user's own, a plugin's own list's, the
// vendor's list's and the preset's), its embedding or rerank models as
// their routes take them (RetrievalModels), an OpenAI key's Decisions
// models as its editor's Decisions row has them ticked.
func servedModels(p provider.Provider, kind string) []catalog.Model {
	return servedModelsOf(p, kind, p.AudioModels)
}

// servedModelsOf is servedModels with p's audio models from audio, called
// only when they are wanted: a list of every kind reads them once
// (MediaModels). What audio gives is only read.
func servedModelsOf(p provider.Provider, kind string, audio func() []catalog.Model) []catalog.Model {
	var out []catalog.Model
	switch kind {
	case KindDecision:
		for _, id := range p.OpenAIDecisionModels() {
			if p.OpenAIDecides(id) { // one unticked is served by no route
				out = append(out, catalog.Model{ID: id})
			}
		}
		return out
	case catalog.ServesSpeech, catalog.ServesTranscription:
	default:
		return RetrievalModels(p, kind)
	}
	if p.ServesNone() {
		return nil
	}
	for _, m := range audio() {
		if m.Serves == kind {
			out = append(out, m)
		}
	}
	return out
}

// apiListed are p's models of kind's API that lists of them show
// (servedModels), limited to the provider's picks and usable embedding keys.
func apiListed(p provider.Provider, kind string, who access.Identity) []catalog.Model {
	var canEmbed func(string) bool
	if kind == catalog.ServesEmbedding {
		canEmbed = embeddingKeyAllows(p, who)
	}
	return slices.DeleteFunc(servedModels(p, kind), func(m catalog.Model) bool {
		return p.APIModelHidden(m.ID) || canEmbed != nil && !canEmbed(m.ID)
	})
}

// EmbeddingModel is one of the embedding models magpie serves, as an
// agent's config is given it.
type EmbeddingModel struct {
	ID   string // provider/model, what /v1/embeddings takes as model
	Name string // as the agent's list names its chat models (provider.LabelsFor)
}

// EmbeddingModelsFor are the embedding models /v1/models?kind=embedding
// lists (apiListed of every provider switched on), each named as the
// agent of that id's list names a chat model: "text-embedding-v4 · Qwen
// (China)", the name the user gave it, or with Model IDs as names its id.
// A provider kept to other agents gives it none.
func EmbeddingModelsFor(agent string) []EmbeddingModel {
	names := provider.HeldSettings().ModelNames
	var es []provider.Entry
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() || !p.ServesAgent(agent) {
			continue
		}
		for _, m := range apiListed(p, catalog.ServesEmbedding, access.Identity{}) {
			ref := p.ID + "/" + m.ID
			if slices.ContainsFunc(es, func(e provider.Entry) bool { return e.ID == ref }) {
				continue
			}
			e := provider.Entry{ID: ref, Model: m.ID, Name: cmp.Or(m.Name, m.ID), Plain: m.Plain, By: m.By, Provider: &p}
			if n, ok := names[ref]; ok && n != "" {
				e.Name, e.Default = n, e.Name
			}
			es = append(es, e)
		}
	}
	if len(es) == 0 {
		return nil
	}
	labels := provider.LabelsFor(agent, es)
	out := make([]EmbeddingModel, len(es))
	for i, e := range es {
		out[i] = EmbeddingModel{ID: e.ID, Name: labels[i]}
	}
	return out
}

// viaOf is the magpies e's model passes through after this one, as the
// remote magpie serving it listed them; nil for a provider's own model.
// A routing group's are those of the remote magpies' groups in it
// together: a group with a remote magpie's group in it (two magpies each
// the other's remote, each with an auto/ group of the model) reaches every
// magpie that one does (catalog's magpie_via.go). A remote's model in it
// adds nothing: the request for it ends at a provider there or beyond,
// and the peer leaves out, on its own row, one that comes back to it, so
// one such member no longer withholds the whole group from the peer
// (#8889).
func viaOf(e provider.Entry) []string {
	if e.Group == "" {
		return e.Provider.RemoteVia(e.Model)
	}
	_, ms, _ := provider.FindGroup(e.ID)
	var via []string
	for _, m := range ms {
		if !m.Provider.RemoteGroupModel(m.Model) {
			continue
		}
		for _, v := range m.Provider.RemoteVia(m.Model) {
			if !slices.Contains(via, v) {
				via = append(via, v)
			}
		}
	}
	return via
}

// catalogFor is the catalog as the agent asking is shown it.
// Another magpie is listed Codex's own levels (ultra, persistent), which
// it offers its own Codex (provider.CatalogWithCodexLevels); any other
// agent the levels an API takes (provider.AgentEfforts, #10878).
func catalogFor(r *http.Request) []provider.Entry {
	agent := agentOf(r)
	if r.Header.Get(provider.DrawersHeader) != "" {
		return keyListed(r, agent, provider.CatalogWithCodexLevels(agent), provider.ModelOff(agent))
	}
	shown, _ := provider.CatalogFor(agent)
	return keyListed(r, agent, shown, provider.ModelOff(agent))
}

// listKinds is which of magpie's models a /v1/models call lists: its chat
// models alone, unless it names the kinds it wants in ?kind= (chat, image,
// video, embedding, rerank, speech, transcription, comma separated; all
// for every one). The others are listed only when asked for, each marked
// "kind" (drawerObjects, videomakerObjects, retrievalObjects): OpenAI's own list
// puts gpt-image and sora among its chat models with nothing to tell them
// apart, and the clients and agents that offer every id this list gives
// as a model to chat with (OpenCode's, Cherry Studio's, ZCode's pasted
// ?format=text) would offer an image or embedding model in their chat
// pickers (axelburks on Discord asked for image and video models here,
// @rfiacne on X for embedding ones). A kind it doesn't know is refused,
// not read as none.
//
// Cherry Studio is the exception: it can't ask, and it tells an image
// model from a chat one itself. Its provider of magpie (an
// OpenAI-compatible one) reads only each id, then looks the id's last
// segment up in its own model registry (provider-registry's models.json,
// by normalizeModelId), which marks gpt-image-2, dall-e-3, the
// gemini-*-image, imagen, seedream and grok-imagine models as image
// generation: those go to its Paintings page, not its chat picker
// (isNonChatModel), and its embedding and rerank models (text-embedding-3,
// bge-m3, Qwen3-Embedding, bge-reranker) to its knowledge bases. Without
// them listed, Paintings had no model of magpie's (pingqipai3 on X). So it
// is listed every kind, and so is a gateway key its owner set to be
// (access.Key.Kinds) for an app of theirs that tells them apart the same
// way. DeepTutor can't ask either, and reads a row's kind from fields of
// its own: it is listed the kinds it has a page for, so marked
// (deeptutor_models.go).
func listKinds(r *http.Request) (k listKind, err error) {
	q, ok := r.URL.Query()["kind"]
	if !ok {
		// a list of ids pasted somewhere (?format=text) stays chat models
		// and so is a key its owner let list them (access.Key.Kinds,
		// hanzai on Discord: an app of theirs that can't ask)
		if deepTutorLists(r) {
			return listKind{chat: true, image: true, embedding: true, speech: true, transcription: true}, nil
		}
		media := (cherryStudio(r) || access.Caller(r.Context()).Kinds) && r.URL.Query().Get("format") != "text"
		return listKind{chat: true, image: media, video: media, embedding: media, rerank: media}, nil
	}
	for _, v := range q {
		for kind := range strings.SplitSeq(v, ",") {
			switch strings.ToLower(strings.TrimSpace(kind)) {
			case "chat":
				k.chat = true
			case "image":
				k.image = true
			case "video":
				k.video = true
			case "embedding":
				k.embedding = true
			case "rerank":
				k.rerank = true
			case "speech":
				k.speech = true
			case "transcription":
				k.transcription = true
			case KindDecision:
				k.decision = true
			case "all":
				k = listKind{chat: true, image: true, video: true, embedding: true, rerank: true, speech: true, transcription: true, decision: true}
			default:
				return listKind{}, fmt.Errorf("kind %q: /v1/models lists the kinds chat, image, video, embedding, rerank, speech, transcription and decision (or all), comma separated", kind)
			}
		}
	}
	return k, nil
}

// listKind is which kinds of model a /v1/models call lists (listKinds).
type listKind struct {
	chat, image, video, embedding, rerank, speech, transcription, decision bool
}

// cherryStudio is a request of Cherry Studio's: with the key magpie's link
// gives it (agentOf), or a key the user typed in by hand, by its User-Agent,
// Electron's own with the app's name in it ("Mozilla/5.0 (…)
// CherryStudio/2.1.2 Chrome/… Electron/…").
func cherryStudio(r *http.Request) bool {
	return agentOf(r) == "cherrystudio" || strings.Contains(r.Header.Get("User-Agent"), "CherryStudio/")
}

func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	// Antigravity's app's catalog, each model with its window (antigravity_models.go)
	if r.URL.Query().Get("format") == AntigravityFormat {
		s.Agents.antigravityModels(w, r)
		return
	}
	// OpenCode's magpie plugin's (opencode_models.go)
	if f := r.URL.Query().Get("format"); f == OpenCodeFormat || f == OpenCode2Format {
		s.Agents.openCodeModels(w, r, f == OpenCode2Format)
		return
	}
	// Codex's own list, at its custom provider's base_url (codexAsksList)
	if codexAsksList(r) {
		s.codexCatalog(w, r)
		return
	}
	if waitsForList(r) {
		// another magpie waiting for the list to change (models_wait.go)
		s.modelsOnceChanged(w, r)
		return
	}
	s.listModelsTagged(w, r)
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request) {
	data := []map[string]any{}
	kinds, err := listKinds(r)
	chat, images, videos := kinds.chat, kinds.image, kinds.video
	if err != nil {
		writeError(w, provider.Chat, 400, err.Error())
		return
	}
	// its chat models, unless ?kind= asks for image or video models alone
	if chat {
		shown := catalogFor(r)
		if agent := agentOf(r); agent == "claude-desktop" {
			told := !listTrimmed(r)
			data = desktopModels(shown, desktopKnowsMythos(r.Header.Get("User-Agent")), told)
			more := DesktopTierRows(shown, data)
			if told {
				// the profile this computer's Desktop applies says
				// nothing of another computer's
				more = append(more, s.Agents.desktopNamedRows(data)...)
			}
			data = append(data, more...)
		} else if agent == ScienceID {
			data = scienceModels(shown)
		} else {
			labels := provider.LabelsFor(agent, shown)
			// for another magpie: how it searches the web for each model
			magpie := r.Header.Get(provider.DrawersHeader) != ""
			// and each label with no name the user gave a subscription in
			// it, which is told apart (namedForMagpie)
			vendors := labels
			if magpie {
				vendors = provider.VendorLabels(agent, shown, labels)
			}
			// for another magpie, what each model costs here, so its usage
			// there is counted at the same price: told only to this computer
			// and to one this magpie is shared with by a gateway key, as the
			// prices are the user's own settings
			//
			// and to any client, OpenRouter's pricing for each model it knows
			// a price of (cleary5779 on Discord: an agent built on magpie
			// shows what a call costs), told to the same callers: the price is
			// what the Usage page counts the model at, the user's own included.
			// The settings, groups and providers are read once for the list
			// (EntryPricer), not once a model
			//
			// the tiers Codex here is offered on each model (#1234), for every
			// client: another magpie offers them to its own Codex, and Cindy
			// shows its Fast switch on a model whose tiers hold priority
			// (#1914). A model with none says nothing (modelRows)
			rs := newModelRows(r, shown)
			// each routing group's members, looked up once a list, for
			// another magpie's magpie_prefers
			var membersOf func(string) []provider.Member
			if magpie {
				find := provider.FoundOnce(provider.GroupFinder())
				membersOf = func(id string) []provider.Member { _, ms, _ := find(id); return ms }
			}
			// each model by its bare id as well, after the provider/model ids,
			// when the user asked for it (settings.BareModelIDs): a client
			// moved from another proxy asks for gpt-5.6-sol (love1sbug on X).
			// Never for another magpie, whose provider would list each twice.
			// Each row is the entry the bare id reaches, its label that one's.
			//
			// Or by its bare id alone, in place of the provider/model ids
			// it stands for, when the user asked for that
			// (settings.BareModelIDsOnly): a client of a Docker magpie
			// listed every model twice, and a gateway has no Agents page
			// to pick its models on (qQianye on X)
			rows, ids, only := slices.Clip(shown), map[int]string{}, false
			if !magpie && provider.BareModelIDs() {
				bares := provider.BareEntries(shown)
				if only = provider.BareOnly(); only {
					at, bare := provider.OnlyBare(shown, bares)
					was := labels
					rows, labels = make([]provider.Entry, len(at)), make([]string, len(at))
					// Cindy files a row under the maker its id names
					// (wH in its app: the part before the slash, else
					// deepseek-*, gpt-* …, else a nameless 对话), so a
					// routing group listed by a bare id, basic or the
					// deepseek-v4-pro of auto/deepseek-v4-pro, sat among
					// one maker's models and no row read as a group
					// (jnetuuuuu on X). There it keeps the id it is
					// routed by, group/basic or auto/deepseek-v4-pro,
					// which a request reaches the group by too, and
					// still stands for the rows the bare id stood for
					keepGroups := agent == "cindy"
					for i, j := range at {
						rows[i], labels[i] = shown[j], was[j]
						if bare[i] != "" && !(keepGroups && shown[j].Group != "") {
							ids[i] = bare[i]
						}
					}
				} else {
					labels = slices.Clip(labels)
					for _, b := range bares {
						ids[len(rows)] = b.ID
						rows = append(rows, shown[b.Of])
						labels = append(labels, labels[b.Of])
					}
				}
			}
			// for Claude Code's Gateway Model Discovery: an id it keeps
			// (claude_discovery.go)
			discovers, who := !magpie && claudeCodeDiscovers(r), access.Caller(r.Context())
			// with Model IDs as names for the caller (its own mode, or
			// every agent's), display_name is the id its label is, as
			// magpie's own window names the model. Another magpie
			// names the models there
			mode := provider.SuffixModeFor(agent)
			labelled := !magpie && mode == provider.SuffixID
			// Cursor's runtime picks each model's API and limits from
			// these fields (cursorLocalModel), Grok Build's agent host
			// on its own key too (#8838)
			cursorRuntime := cursorUA(r.Header.Get("User-Agent"))
			asker, deepTutor := callerOf(r).selves, deepTutorLists(r)
			for i, e := range rows {
				if magpie && listedBack(e, membersOf, asker) {
					// it would go back to the magpie asking (remote_loop.go)
					continue
				}
				m := rs.row(e, labels[i])
				if deepTutor {
					deepTutorChat(m, e)
				}
				id, bare := ids[i]
				if bare {
					m["id"] = id
				}
				if discovers {
					// with bare ids alone, a bare row is the model's only one
					if m["id"] = claudeCodeListed(who, e, m["id"].(string), bare && !only); m["id"] == "" {
						continue
					}
				}
				if magpie {
					namedForMagpie(m, e, vendors[i], labels[i])
					if how := webSearchOf(e); how != "" {
						m["web_search"] = how
					}
					// the magpies it goes through, this one last, so a
					// magpie that is this one's remote too doesn't take
					// back its own models (catalog's magpie_via.go)
					m["magpie_via"] = catalog.ViaHere(viaOf(e))
					// the logo of the server on the user's computer that
					// runs it (Ollama's), so that magpie draws its models
					// apart from this one's others (maohy915 on X)
					if lg := e.LocalServer(); lg != "" {
						m["magpie_local"] = lg
					}
					// the API it is best asked on here, which
					// native_endpoints' order doesn't say: that magpie's
					// agents are wired to it (OoopsHh on X)
					if pe := provider.PreferredEndpoint(e, membersOf); pe != "" {
						m["magpie_prefers"] = pe
					}
					// a routing group's members' providers, as this
					// magpie's quota cards go by, for one that shows the
					// cards of the models it is ticked for (huige545 on
					// X: a group ticked there showed none of its Codex)
					if cards, ok := provider.GroupCards(e, membersOf); ok {
						m["magpie_cards"] = cards
					}
				}
				// for DeepSeek Harness: the same name as its name. Its
				// Models page's model discovery (llm-pi-ai's readListing)
				// names a row by name, then display_name, and display_name
				// is the name alone, so two providers' models of one name
				// read the same there, Kimi-K3.1-Pro of WorkBuddy and of
				// Qoder CN (LeiWang_2000 on X), where the route magpie
				// writes for it names them as its list does (dshKindConfig)
				if isDshAgent(agent) {
					m["name"] = labels[i]
				}
				// for Cindy: the same name as its display_name, which its
				// model discovery (parseModelsListResponse) names a row by
				// before name, so magpie's GLM-5.3-Flash of three providers
				// read three times the same in its picker (cdredfox on X);
				// for Dim alpha: its built-in Magpie provider's list
				// (provider.refresh) names each model by display_name,
				// which its Models page and search show, so two
				// providers' DeepSeek read the same there (T_t__biu on X);
				// and for Claude Code's discovery, whose /model names a row
				// by display_name alone
				if agent == "cindy" || agent == "dim" || discovers || labelled {
					m["display_name"] = labels[i]
				}
				if agent == "cursor-local" || cursorRuntime {
					cursorLocalModel(m, e)
				}
				data = append(data, m)
			}
		}
	}
	if images || r.Header.Get(provider.DrawersHeader) != "" {
		data = append(data, drawerObjects(r)...)
	}
	if videos || r.Header.Get(provider.VideomakersHeader) != "" {
		data = append(data, videomakerObjects(r)...)
	}
	// another magpie asks for the models of every other API at once
	// (provider.ServingHeader), so its Remote magpie provider has them for
	// those routes and their pickers, as it has the image and video ones
	serving := r.Header.Get(provider.ServingHeader) != ""
	if kinds.embedding || serving {
		data = append(data, retrievalObjects(r, catalog.ServesEmbedding)...)
	}
	if kinds.rerank || serving {
		data = append(data, retrievalObjects(r, catalog.ServesRerank)...)
	}
	if kinds.speech || serving {
		data = append(data, retrievalObjects(r, catalog.ServesSpeech)...)
	}
	if kinds.transcription || serving {
		data = append(data, retrievalObjects(r, catalog.ServesTranscription)...)
	}
	// an OpenAI key's Decisions models, only when asked for by kind: the
	// row another magpie reads as "decision" is a model it never chats
	// with (catalog's DecidersHeader), and gpt-6-luna chats too. For the
	// same reason one already listed to chat with isn't listed twice: a
	// client that keeps one row an id would ask it on /v1/decisions alone
	if kinds.decision {
		listed := map[any]bool{}
		for _, m := range data {
			listed[m["id"]] = true
		}
		for _, m := range retrievalObjects(r, KindDecision) {
			if !listed[m["id"]] {
				data = append(data, m)
			}
		}
	}
	if r.Header.Get(provider.DecidersHeader) != "" {
		// the decision models its own pickers offer: of a provider with
		// picks (OpenRouter's twenty-odd), the picked ones, so another
		// magpie lists what its Gateway page shows (GokoShiki on Discord)
		deciders := keyAllowed(r, provider.OfferedDeciders(nil))
		for i := range deciders {
			deciders[i].Name = cmp.Or(deciders[i].Name, deciders[i].Model)
		}
		labels := provider.LabelsFor(agentOf(r), deciders)
		vendors := provider.VendorLabels(agentOf(r), deciders, labels)
		asker := callerOf(r).selves
		for i, e := range deciders {
			if listedBack(e, nil, asker) {
				continue
			}
			m := modelObject(e)
			m["kind"] = "decision"
			namedForMagpie(m, e, vendors[i], labels[i])
			m["native_endpoints"] = []string{"/v1/systemone"}
			m["magpie_via"] = catalog.ViaHere(viaOf(e))
			data = append(data, m)
		}
	}
	if deepTutorLists(r) {
		data = deepTutorRows(data)
	}
	// each named as it is shown, for clients that read name
	// (models_named.go)
	namedAsShown(data...)
	// a caller the gateway is shared with is told each in the fields
	// clients read alone (models_told.go)
	toldModels(r, data...)
	// the names the calling key gives models, where the models were
	aliasNames(r, data)
	// ?format=text: the ids one a line, to paste into a client that takes
	// its models typed by hand, one a line, and asks no list of its own
	// (ZCode's custom provider), from a browser on another computer with
	// the gateway key as ?key=
	if r.URL.Query().Get("format") == "text" {
		var b strings.Builder
		for _, m := range data {
			fmt.Fprintln(&b, m["id"])
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, b.String())
		return
	}
	out := map[string]any{"object": "list", "data": data, "has_more": false}
	if len(data) > 0 {
		out["first_id"], out["last_id"] = data[0]["id"], data[len(data)-1]["id"]
	}
	writeJSON(w, 200, out)
}

func (s *Server) model(w http.ResponseWriter, r *http.Request) {
	id := unprefixed(r.PathValue("id"))
	// the catalog the agent asking is listed from (/v1/models): Codex's
	// own ChatGPT models a group listing alone keeps out of Catalog are
	// still in Codex's, and found here too
	shown := keyListed(r, agentOf(r), provider.CatalogOf(agentOf(r)), nil)
	for _, e := range shown {
		if e.ID == id || e.Group != "" && provider.SameRef(e.ID, id) {
			// its levels as the list gives them (catalogFor)
			if r.Header.Get(provider.DrawersHeader) == "" {
				e.Efforts, e.Shared = provider.AgentEfforts(agentOf(r), e.Efforts), provider.AgentEfforts(agentOf(r), e.Shared)
			}
			if agentOf(r) == ScienceID {
				// by the alias it asked by, which it keeps what it reads
				// under
				o := scienceObject(e, provider.LabelsFor(ScienceID, []provider.Entry{e})[0])
				namedAsShown(o)
				toldModels(r, o)
				writeJSON(w, 200, o)
				return
			}
			o := pricedModelObject(r, e)
			if name, ok := access.Caller(r.Context()).AliasOf(e.ID); ok {
				o["id"] = name
			}
			namedAsShown(o)
			toldModels(r, o)
			writeJSON(w, 200, o)
			return
		}
	}
	// by its bare id, as the list gives it with that setting on
	if provider.BareModelIDs() {
		if e, ok := provider.BareEntry(shown, id); ok {
			o := pricedModelObject(r, e)
			namedAsShown(o)
			toldModels(r, o)
			writeJSON(w, 200, o)
			return
		}
	}
	// an image, video, embedding, rerank, speech, transcription or
	// Decisions model, as /v1/models?kind= lists it, of those the key may use: a client
	// that looks a model up by the id it was given found none and took
	// it for gone (hanzai on Discord)
	if o, ok := otherKindModel(r, id); ok {
		namedAsShown(o)
		toldModels(r, o)
		writeJSON(w, 200, o)
		return
	}
	writeError(w, provider.Chat, 404, "unknown model "+id)
}

// otherKindModel is the row /v1/models?kind=all lists for id among its
// models that aren't chat models, each list already held to what the
// calling key may use.
func otherKindModel(r *http.Request, id string) (map[string]any, bool) {
	for _, list := range []func() []map[string]any{
		func() []map[string]any { return drawerObjects(r) },
		func() []map[string]any { return videomakerObjects(r) },
		func() []map[string]any { return retrievalObjects(r, catalog.ServesEmbedding) },
		func() []map[string]any { return retrievalObjects(r, catalog.ServesRerank) },
		func() []map[string]any { return retrievalObjects(r, catalog.ServesSpeech) },
		func() []map[string]any { return retrievalObjects(r, catalog.ServesTranscription) },
		func() []map[string]any { return retrievalObjects(r, KindDecision) },
	} {
		for _, o := range list() {
			if o["id"] == id {
				return o, true
			}
		}
	}
	return nil, false
}

// unprefixed is the model magpie serves by an id Claude Desktop was given
// for it (claudeLooking): anthropic/magpie-<number>, mythos-magpie-<number>,
// magpie-<number>.anthropic.<Claude model>, or, as it listed them
// before, "anthropic/" put in front of magpie's id — or by its flat
// spelling (unflat) or its Claude version dashed (provider.ClaudeUndashed).
// An id that is magpie's as it stands (a provider named
// anthropic) is left alone.
func unprefixed(id string) string {
	if real, ok := aliased(id); ok {
		return real
	}
	if real := unflat(id); real != id {
		return real
	}
	if real, ok := provider.ClaudeUndashed(id); ok {
		return real
	}
	rest, ok := strings.CutPrefix(id, "anthropic/")
	if !ok || rest == "" {
		return id
	}
	if _, _, ok := provider.Resolve(id); ok {
		return id
	}
	if _, ok := provider.GroupFor(id); ok {
		return id
	}
	// one of magpie's own aliases whose number names no model now stays
	// the alias, so its refusal names what the menu asked for
	// (menuStale), not "magpie-<number>"
	if magpieAliasAsked(id) {
		return id
	}
	return rest
}

// askedAt splits a model asked for at an effort of its own,
// "<model>:<level>" (before a [1m] mark) — a Claude Code tier magpie set one
// on (#536) — into the model and the level, "" for none. As a routing
// group's member is read (#189), only a level's name after the last colon is
// one, and a model a provider has by the whole id ("x:high") is taken whole.
//
// A level spelled "off" (":off") is none, as a body's effort "off" is
// (offAsNone).
func askedAt(id string) (string, string) {
	bare, marked := strings.CutSuffix(id, "[1m]")
	m, e := provider.MemberEffort(bare)
	if strings.Contains(e, "+") {
		return id, "" // a group's member at several levels, not one asked
	}
	if i := strings.LastIndex(bare, ":"); e == "" && i > 0 && strings.EqualFold(bare[i+1:], "off") {
		m, e = provider.MemberEffort(bare[:i] + ":none")
	}
	if e == "" {
		return id, ""
	}
	if marked {
		m += "[1m]"
	}
	return m, e
}

// estimatedMoved are the built-ins that estimated a count, as their
// plugins do, moved or beside the built-in (kiro-plugin); Command Code's
// whatever its plan, as the plugin alone knows a Go key.
var estimatedMoved = []string{"cursor", "grok", "devin", "kiro", "qoder", "zed", "factory", "zcode", provider.CommandCodePlanID}

// decisionModelRefused is what a conversation or a token count asked of
// a decision model is told: it answers System One's questions alone.
func decisionModelRefused(model string) string {
	return fmt.Sprintf("%s only decides a routing group's model and effort; it holds no conversation", model)
}

// decisionGroupRefused is decisionModelRefused for a group of them.
func decisionGroupRefused(g provider.Group) string {
	return fmt.Sprintf("the routing group %s holds decision models: it only decides a routing group's model and effort, asked at /v1/systemone; it holds no conversation", g.Name)
}

func (s *Server) countTokens(w http.ResponseWriter, r *http.Request) {
	body, ok := s.requestBody(w, r, provider.Anthropic)
	if !ok {
		return
	}
	// counted as the HEIC photos in it will be sent (heic.go), their
	// base64 read as it will be sent (base64_input.go), an image cut short
	// as the text that goes in its place (broken_image.go)
	body = brokenImagesOut(provider.Anthropic, heicAsJPEG(provider.Anthropic, stdBase64Body(provider.Anthropic, body)))
	body, names, err := requestModel(body)
	if err != nil {
		writeError(w, provider.Anthropic, 400, err.Error())
		return
	}
	r = claudeBodySession(r, provider.Anthropic, body)
	r = withClone(r, provider.Anthropic, body)
	// counted as it will be sent: its tool exchange mended where it
	// doesn't pair (tool_blocks_paired.go), without a call naming no
	// function (nameless_calls.go)
	body = toolBlocksPaired(namelessBlocksOut(ownCardsOut(body)))
	s.countModel(w, r, provider.Anthropic, names.route, body)
}

func (s *Server) countModel(w http.ResponseWriter, r *http.Request, from provider.Protocol, name string, body []byte) {
	agent := agentOf(r)
	selection := requestedModel(agent, name)
	intent := s.agentIntent(r, agent, selection.named, agentInput{from: from, body: body, count: true})
	selection.apply(r, intent, &s.Agents)
	var p provider.Provider
	model, ok, refusal := selection.resolve(r, &p, from == provider.Anthropic)
	if refusal != nil {
		writeError(w, from, refusal.status, refusal.message)
		return
	}
	id := selection.id
	g, ms, isGroup := provider.FindGroup(id)
	if !ok {
		if isGroup && g.Decides() {
			writeError(w, from, 400, decisionGroupRefused(g))
			return
		}
		if why, no := noChatGroupRefused(id); no && nameTold(r, id) {
			writeError(w, from, 400, why)
			return
		}
		writeError(w, from, 404, selection.unknown(r, &s.Agents))
		return
	}
	if _, _, denied := selection.checkKey(w, r, &p, model, g, ms); denied != nil {
		writeError(w, from, denied.status, denied.message)
		return
	}
	if p.OnlyDecides(model) {
		writeError(w, from, 400, decisionModelRefused(selection.named))
		return
	}
	if from == provider.Gemini {
		geminiCount(w, body)
		return
	}
	if isGroup {
		r = heldByGroup(r, g)
	}
	if level := selection.subagentEffort; level != "" && !provider.Reasonless(p.ID, model) {
		body = withFixedEffort(provider.Anthropic, body, fitLevel(level, p.Efforts(model)))
	}
	s.countOn(w, r, p, model, body)
}

func (s *Server) countOn(w http.ResponseWriter, r *http.Request, p provider.Provider, model string, body []byte) {
	// the headers the user gave the model, on its count as on its turns
	r = r.WithContext(provider.WithModel(r.Context(), p.ID, model))
	// the model's own system prompt is counted as it is sent
	body = withModelSystem(r, p, model, provider.Anthropic, body)
	// Claude Subscription generations run through the Claude Code binary. Its
	// OAuth token must not take a direct HTTP side path just for token counting.
	if p.Account != nil && (p.Account.Agent == "claude" || p.Account.Agent == "cursor" || p.Account.Agent == "grok" || p.Account.Agent == "devin" || p.Account.Agent == "kiro" || p.Account.Agent == "qoder" || p.Account.Agent == provider.QoderCNID || p.Account.Agent == "zed" || p.Account.Agent == "factory" || p.Account.Agent == "gemini" ||
		// ZCode itself never counts, and zcode.z.ai answers count_tokens
		// with an error every time: one more request its firewall weighs
		p.Account.Agent == "zcode") ||
		p.IsPlugin() && (slices.Contains(estimatedMoved, p.ID) || slices.Contains(estimatedMoved, p.PluginProvider())) {
		localTokenCount(w, body)
		return
	}
	var counts []candidate
	p = p.Alone()
	for _, c := range s.candidates(p, model, provider.Anthropic) {
		// A relay's OpenAI-only key can't count Anthropic tokens;
		// Vertex AI counts Claude's at the project (Base)
		if c.p.Base(provider.Anthropic) != "" && slices.Contains(modelProtocols(c.p, model), provider.Anthropic) {
			counts = append(counts, c)
		}
	}
	if len(counts) == 0 {
		localTokenCount(w, body)
		return
	}
	if who, held := accountHolds(r); held {
		counts = lessThose(counts, func(c *candidate) bool { return !accountAllowed(who, &c.p) })
	}
	counts, _, _ = notElsewhere(r.Context(), counts, planned{})
	if p.Affinity == provider.AffinityStrict {
		counts = strictCounts(p.ID+"/"+model, r.Header, body, counts)
	}
	if len(counts) == 0 {
		writeError(w, provider.Anthropic, http.StatusForbidden, "No permitted account can count tokens for this request")
		return
	}
	var opens time.Time
	counts = lessThose(counts, func(c *candidate) bool {
		at := s.rpms.opensAt(c.who(), c.p.RPMLimit())
		if at.IsZero() {
			return false
		}
		if opens.IsZero() || at.Before(opens) {
			opens = at
		}
		return true
	})
	if len(counts) == 0 {
		retryAfterOn(w, opens.Sub(rpmNow()))
		writeError(w, provider.Anthropic, 429, "MegaPie: requests per minute limit reached")
		return
	}
	c := counts[0]
	modelIDs := settings.Ref().ModelIDs
	// xAI's own API checks the tools and messages counted as it
	// checks a turn's (xai_body.go, #3392)
	// and is held to the calling key's levels as the turn is
	asked := s.withinKeyLevels(r.Context(), provider.Anthropic, body, c.p, model)
	upstream := provider.UpstreamNameAsIn(modelIDs, c.p.ID, model, sentIDFor(r.Context(), c.p, model, sentEffortIf(c.p, model, provider.Anthropic, asked)))
	counted := xaiBody(c.p, provider.Anthropic, rewriteModel(heldBody(r, c.p, provider.Anthropic, upstream, asked), upstream))
	// its calls' ids as the turn's go (call_id_marks.go, search_deepseek.go)
	counted = ownCallIDsOut(c.p, provider.Anthropic, counted)
	counted = deepseekReplayedCardsOut(c.p, provider.Anthropic, counted)
	// asked in Messages as it came, with the agent's own Accept
	// (accept_as_sent.go, #8954)
	res, err := s.forward(withAgentAccept(r.Context()), c.p, provider.Anthropic, model, "/v1/messages/count_tokens", upstreamBody{data: counted}, r.Header)
	if err != nil {
		writeForwardError(w, provider.Anthropic, c.p, err)
		return
	}
	if res.StatusCode >= 400 {
		defer res.Body.Close()
		passReplyHeaders(w.Header(), c.p, res)
		passError(w, c.p, provider.Anthropic, provider.Anthropic, res, &Usage{})
		return
	}
	servedSideKey(&c)
	defer res.Body.Close()
	passReplyHeaders(w.Header(), c.p, res)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(res.StatusCode)
	io.Copy(w, res.Body)
}
func localTokenCount(w http.ResponseWriter, body []byte) {
	req, err := parseAnthropic(body)
	if err != nil {
		writeError(w, provider.Anthropic, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"input_tokens": estimate(req)})
}

// handle is the request path of one client API.
func (s *Server) handle(from provider.Protocol) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := s.requestBody(w, r, from)
		if !ok {
			return
		}
		// Infinitary refuses a reply over a call id such as Kimi's: it is
		// given one it takes, and the vendor its own (infinitary_ids.go)
		if agentOf(r) == "infinitary" {
			body = vendorCallIDs(from, body)
			reply := &infinitaryReply{ResponseWriter: w, from: from}
			defer reply.end()
			w = reply
		}
		// a Responses request sent here, as Cursor's agent sends one on
		// the user's own OpenAI key and base URL: the Chat request it
		// means, for everything below (chat_responses_body.go)
		if from == provider.Chat && responsesShaped(body) {
			b, err := chatFromResponses(body)
			if err != nil {
				writeError(w, from, 400, err.Error())
				return
			}
			body = b
		}
		// the request as the agent sent it, for a plugin that wants it so
		// (plugin_as_sent.go), before anything below changes it
		asSent := keepAsSent(from, body)
		body, names, err := requestModel(body)
		if err != nil {
			writeError(w, from, 400, err.Error())
			return
		}
		model := names.route
		noteAsked(r.Context(), model)
		// agy set to a model magpie doesn't serve, falling back to
		// another one (agyFellBack)
		if why := s.Agents.agyFellBack(r, model); why != "" {
			writeError(w, from, 400, why)
			return
		}
		// service_tier "fast", Codex's older word for its Fast, in the
		// word Codex sends it in (fastTier, Archivemylife on X)
		if from == provider.Responses || from == provider.Chat {
			body = fastTier(body)
		}
		// Claude Code's session as its body names it, in metadata.user_id,
		// when no header does (claude_user_session.go)
		r = claudeBodySession(r, from, body)
		// an agent in Claude Code's headers is named as itself
		// (claude_clones.go)
		r = withClone(r, from, body)
		// Claude Code needs a full request when the message thread is unknown (#2480).
		if from == provider.Anthropic && namesThread(body) {
			refuseThread(w)
			return
		}
		if from == provider.Responses && topGet(body, "background").Bool() && !topGet(body, "stream").Bool() {
			writeError(w, from, 400, noBackground)
			return
		}
		// a thread Codex started on magpie, on one of Codex's own models
		// magpie serves nothing for: on Codex's own sign-in, as the
		// ChatGPT backend's route sends it (codexOwnOffMagpie)
		if from == provider.Responses {
			if r2, why := codexOwnOffMagpie(r, body, model); r2 != nil {
				s.codexBackend(w, r2)
				return
			} else if why != "" {
				writeError(w, from, 404, why)
				return
			}
		}
		// the service tier set for Codex, in place of the one it asked
		// (codexTiered)
		if from == provider.Responses && (fromCodex(r.Header) || agentOf(r) == "codex") {
			body = codexTiered(r, body)
		}
		// the service tier the gateway key is set to, over the client's
		// ask and the Codex setting (keyTiered)
		if from == provider.Responses || from == provider.Chat {
			body = keyTiered(r, body)
		}
		if from == provider.Chat {
			body = thinkingEffort(body)
			// OpenCode 1's promptCacheKey (#5468)
			body = cacheKeyCamel(body)
			// a tool Pi adds during a conversation, in a message of its
			// own: in the request's tools for every route, the relay's
			// and every check that reads them (#2322)
			body = liftMessageTools(body)
			// a tool in MCP's, Anthropic's or Responses' shape, which
			// no Chat API takes, in the Chat shape for every route (#2622)
			body = shapeChatTools(body)
			// and a tool_choice naming one flat (Cursor's)
			body = shapeChatChoice(body)
		}
		// Claude Code's headers, for a test asked as Claude Code to ask
		// with (provider.TestAs), whatever serves this model: a
		// subscription's, a Chat provider's or a translated one's request
		// never takes them on, and Claude Code may never be on a relay's
		// Messages model before the test is asked (neiko on Discord)
		if from == provider.Anthropic && claudeCodeAsks(r) {
			seen := http.Header{}
			for k, vs := range r.Header {
				if claudeCodeHeader(k) {
					seen[k] = vs
				}
			}
			// Claude Code's own, from another magpie too
			seen.Set("User-Agent", agentUA(r.Context(), r.Header))
			provider.SawClient(provider.ClientClaudeCode, seen, nil)
		}
		if from == provider.Responses {
			// Codex compacts remotely, a compaction_trigger here, on a
			// provider table named "OpenAI" (CC Switch's relay tables,
			// which magpie points here, #1301): the summary is magpie's to
			// make, as on CodexPath, and magpie's summaries go back as text;
			// a provider set to compact natively is asked Codex's own (#1099)
			if bodyHas(body, `"compaction`) {
				var compact bool
				if body, compact = codexInputAs(body, true, s.nativeCompactionFor(modelOf(body))); compact {
					s.codexCompact(w, r, body)
					return
				}
			}
		}
		// kept from here: a title, a compaction or another ask magpie
		// answers above isn't the agent's request
		s.serveAgent(w, withAsSent(r, asSent), from, body, names.client)
	}
}

// gemini serves /v1beta/models/{model}:{method}. The Gemini API keeps the
// model and the streaming choice in the URL; they move into the body so
// serve sees one shape.
func (s *Server) gemini(w http.ResponseWriter, r *http.Request) {
	call := r.PathValue("call")
	i := strings.LastIndex(call, ":") // model ids may hold a colon (ollama tags), methods never do
	if i < 0 {
		writeError(w, provider.Gemini, 404, "expected /v1beta/models/{model}:generateContent")
		return
	}
	client, method := call[:i], call[i+1:]
	body, ok := s.requestBody(w, r, provider.Gemini)
	if !ok {
		return
	}
	raw := body // as sent, for a model asked on Google's API as is
	// one spelling, for what reads the body after — the images a model
	// that can't see is shown in words of (image_input.go) too (#934)
	body = geminiCamel(body)
	if err := decodeRequest(body, &struct{}{}); err != nil {
		writeError(w, provider.Gemini, 400, err.Error())
		return
	}
	names, err := validateModel(client)
	if err != nil {
		writeError(w, provider.Gemini, 400, err.Error())
		return
	}
	model := names.route
	noteAsked(r.Context(), model)
	// a Gemini Transcribe model is asked on Google's own generateContent
	// as sent, its audioTranscriptionConfig in it, never as a chat (#10730)
	if (method == "generateContent" || method == "streamGenerateContent") && geminiTranscribeAsked(model) {
		s.serveGeminiTranscribe(w, r, model, raw, false, method == "streamGenerateContent")
		return
	}
	var stream bool
	switch method {
	case "generateContent":
	case "streamGenerateContent":
		stream = true
	case "countTokens":
		s.countModel(w, r, provider.Gemini, model, body)
		return
	default:
		writeError(w, provider.Gemini, 404, "unknown method "+method)
		return
	}
	s.serveAgent(w, r, provider.Gemini, withFields(body, map[string]any{"model": model, "stream": stream}), names.client)
}

// geminiCount unwraps generateContentRequest, if present, and estimates the
// original prompt locally; nothing is sent upstream.
func geminiCount(w http.ResponseWriter, body []byte) {
	var wrap struct {
		Inner json.RawMessage `json:"generateContentRequest"`
	}
	if decodeJSON(body, &wrap) == nil && len(wrap.Inner) > 0 {
		body = wrap.Inner
	}
	req, err := parseGemini(body)
	if err != nil {
		writeError(w, provider.Gemini, 400, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"totalTokens": estimate(req)})
}

func (s *Server) geminiModels(w http.ResponseWriter, r *http.Request) {
	models := []map[string]any{}
	for _, e := range catalogFor(r) {
		// its description what its name doesn't say (#8645), not the
		// name again
		models = append(models, geminiModel(e.ID, e.Name, provider.ViaNote(e, e.Name)))
	}
	writeJSON(w, 200, map[string]any{"models": models})
}

// estimate is a token count from sizes, for clients that ask before sending.
func estimate(req *Request) int {
	n := len(req.System)
	for _, m := range req.Messages {
		for _, p := range m.Parts {
			n += len(p.Text) + len(p.Args) + len(p.Name)
		}
	}
	for _, t := range req.Tools {
		n += len(t.Name) + len(t.Description) + len(t.Schema)
	}
	return n / 4
}

// Internal requests are already in gateway form.
func (s *Server) serve(w http.ResponseWriter, r *http.Request, from provider.Protocol, body []byte) {
	id := modelOf(body)
	s.serveModel(w, r, from, body, modelNames{client: id, route: id})
}

func (s *Server) serveModel(w http.ResponseWriter, r *http.Request, from provider.Protocol, body []byte, names modelNames) {
	start := time.Now()
	// the agent's request as it came, for the first serve alone: magpie's
	// own asks in its name go as magpie makes them (plugin_as_sent.go)
	r = takeAsSent(r)
	// magpie's own ask made while serving an agent's request — a search,
	// an image description — is held to
	// the accounts magpie's own requests are set to, not the agent's
	// (ownHeld)
	r = ownHeld(r)
	// the API this client speaks, for a plugin to end a reply its vendor
	// broke off as the client takes it (plugin_caller.go, plugins#2685)
	r = withClientAPI(r, from)
	// a client's "off" is magpie's none, for every route and check below
	// that reads the body's effort (plugins#334)
	body = offAsNone(from, body)
	// an image attached as a file goes as an image, for every check below
	// that asks whether there is one, and on every route (image_file.go)
	body = imageFilesAsImages(from, body)
	// inline base64 goes in the standard alphabet, padded, which every
	// vendor reads, on every route below and for every check that reads
	// an image's bytes (base64_input.go, #5697)
	body = stdBase64Body(from, body)
	// a HEIC photo goes as JPEG (or PNG), which every vendor takes, on
	// every route below (heic.go)
	body = heicAsJPEG(from, body)
	// an image whose bytes end early or don't hold together goes as a
	// line of text saying so, on every route below: one such image broke
	// every turn of its conversation (broken_image.go)
	body = brokenImagesOut(from, body)
	// the ids the user lists models by, read once here rather
	// than once per place a name is looked up below
	r = withModelIDs(r)
	// whose reasoning a client that doesn't keep it is given back
	// (reasoning_recall.go)
	r = withRecallScope(r)
	w, r, named := withMemberNames(w, r, from, names.client)
	defer named()
	export := usage.ObservedBodies()
	agent := agentOf(r)
	selection := requestedModel(agent, names.route)
	// Affinity follows the agent's conversation even where a candidate
	// needs its images or sealed messages removed.
	plain := body
	if rel := holdBodyScoped(plain, nil); rel != nil {
		defer rel()
	}
	capture := &captureResponseWriter{ResponseWriter: w}
	w = capture
	// the agent it is recorded as, the one on the computer it was passed
	// on from for a remote magpie's request; agent the one that sent it,
	// which what is done with it goes by
	who := callerOf(r)
	metadata := requestSessionMetadata(r.Header, body)
	codexSub, codexParent := codexPluginSubagent(cmp.Or(who.agent, agent), r.Header, body)
	r = r.WithContext(withCodexPluginSubagent(r.Context(), codexSub, codexParent))
	var clientResponseID string // only a reply released to the client owns this ID
	call := Call{Time: start, From: from, Model: selection.named, Agent: who.agent, Via: who.via, Kind: requestKind(r, from, plain, metadata),
		wire: archiving(r, capture, start), headers: headerLogOf(r.Context())}
	// the reply counted as it reaches the agent, for the Routing page
	// while it is out (#4951); learned from once it ends
	capture.live = liveBegin(inflightOf(r.Context()), call.Model, from)
	defer func() { capture.live.finish(call.Status >= 400, call.Usage.Output) }()
	defer discardArchive(capture)
	r, watched := observeRequest(r, call.Kind, body)
	// what the request's tries send up to the vendor is summed in its
	// context, where forwardOnce and codexBackend add each try's bytes,
	// for the ledger row to read (#4456)
	r = r.WithContext(countBytes(r.Context()))
	defer func() { watched.end(call, time.Since(start).Milliseconds()) }()
	usage.Saw(agent)
	finishCapture := func() {
		call.ResponseBody = capture.body.text()
		call.ResponseTruncated = capture.body.truncated
		if capture.whole != nil {
			call.wholeOutCut = capture.whole.cut()
			if b, err := capture.whole.read(); err == nil {
				call.wholeOut = b
			}
		}
	}
	// a request turned away before any provider was asked is in the log
	// as the failure it was, with the reason
	turnedAway := func() {
		finishCapture()
		// on the Routing page too, with why: the usage log alone had it
		s.turnedAwayRoute(r, &call, start)
		call.Millis = time.Since(start).Milliseconds()
		call.refused = true
		s.record(call)
		logTurnedAway(r, &call, call.Model, "")
	}
	intent := s.agentIntent(r, agent, selection.named, agentInput{from: from, body: body, kind: call.Kind})
	if call.Kind == "" {
		call.Kind = intent.probeKind
	}
	if intent.body != nil {
		body, plain = intent.body, intent.body
	}
	s.captureBodies(&call, capture, body, export)
	passCaps := capsPass(r, agent, from, body)
	selection.apply(r, intent, &s.Agents)
	asked, askedEffort, moved := selection.id, selection.effort, selection.moved
	subagent, subagentEffort := selection.subagent, selection.subagentEffort
	subagentID := selection.subagentTurn(r, call.Kind, body)
	var p provider.Provider
	model, refusal := selection.generationModel(r, &p, &s.Agents)
	if refusal != nil {
		call.Status, call.Error = refusal.status, refusal.reason
		writeError(w, from, refusal.status, refusal.message)
		turnedAway()
		return
	}
	g, ms, isGroup := provider.FindGroup(asked)

	// routed as the calling key says, where it says (justforlxz on X)
	if heldOnly(r, p, model) || isGroup && heldOnly(r, provider.Provider{}, "") {
		call.Status, call.Error = http.StatusBadGateway, heldOnlyRefused
		writeError(w, from, call.Status, call.Error)
		turnedAway()
		return
	}
	// a routing group held to some accounts holds the request to them
	// from here on, as a gateway key's accounts do
	if isGroup {
		r = heldByGroup(r, g)
	}
	keyWho, keyHeld, denied := selection.checkKey(w, r, &p, model, g, ms)
	if denied != nil {
		call.Status, call.Error = denied.status, denied.reason
		if denied.status == http.StatusTooManyRequests {
			call.Error, call.Usage.ErrType = denied.message, "gateway_key_limit"
		}
		writeError(w, from, denied.status, denied.message)
		turnedAway()
		return
	}
	_, accHeld := accountHolds(r)
	chose, _ := r.Context().Value(magpieChoseKey{}).(bool)
	// a Codex subagent's task its lead sealed — the lead answered by a
	// ChatGPT account, the group's own or Codex's — goes only to a ChatGPT
	// account, the lead's first (#619), or back to the Responses provider
	// that answered the lead, a relay of the ChatGPT backend (#1109); a
	// lead's turn with its subagent's sealed reply in it, back to the one
	// that has answered the lead's conversation (#1237); with none, it is
	// turned away before anyone is asked
	var sealedTask, sealedMessage bool
	if from == provider.Responses {
		sealedTask, sealedMessage = sealedAgentMessage(body)
	}
	sealedLead := ""
	var sealers []string
	if sealedTask {
		parent := metadata.Parent
		if parent == "" {
			parent = r.Header.Get("x-codex-parent-thread-id")
		}
		scope := p.ID + "/" + model
		if isGroup {
			scope = provider.GroupPrefix + g.ID
		}
		conv := conversationID(r.Header, body)
		sealedLead = leadProvider(scope, parent)
		sealers = []string{sealedLead, leadProvider(scope, affinityID(r.Header, body))}
		readable := func() bool {
			return isGroup && slices.ContainsFunc(ms, func(m provider.Member) bool { return s.sealedReader(m.Provider, m.Model, sealers) }) || !isGroup && s.sealedReader(p, model, sealers)
		}
		if !readable() {
			// affinity let the lead go (a day since, a restart, its reply
			// broken off): the usage log still has who answered it (#1367)
			logged := loggedAnswerers(parent, conv)
			sealers = append(sealers, logged...)
			if sealedLead == "" && len(logged) > 0 {
				sealedLead = logged[0]
			}
		}
		if sealedLead == "" {
			sealedLead = sealers[1] // a lead's own turn: who answered it
		}
		if !readable() {
			if sealedMessage {
				call.Status, call.Error = 400, "sealed agent message"
				writeError(w, from, 400, "This model cannot open a sealed agent message. Use the account that sent it or ask the sender to resend the message as text.")
				turnedAway()
				return
			}
			call.Status, call.Error = 400, "sealed subagent task"
			// a lead answered by a chat provider, then on one of Codex's
			// own models, is remembered as answered by the chat provider,
			// which seals nothing: Codex's model sealed it (plugins#70)
			earlier := ""
			if sealedLead != "" && !canSeal(sealedLead) {
				earlier, sealedLead = sealedLead, ""
			}
			writeError(w, from, 400, sealedTaskError(call.Model, sealedLead, earlier))
			turnedAway()
			return
		}
	}
	// the conversation's turn is under way from here: what is remembered
	// of it is let go by nobody else's request (trimMap)
	var underWay turnHold
	defer underWay.letGo()
	// an agent that compacts its conversation in the middle of a turn goes
	// on with the turn once it has the summary. Read here: the body is let
	// go of while its reply streams
	compacts := factsOf(from, plain).compact
	// Some clients send images even when the selected model is known to
	// accept text only. Reject a new image and omit images from history.
	var imageInput *bool
	if isGroup {
		imageInput = provider.MembersImageInput(ms)
	} else {
		_, imageInput = provider.ApplyImage(p.ID, model, false, provider.ListedImageInput(&p, model))
	}
	textOnly := imageInput != nil && !*imageInput
	if textOnly {
		var currentImage bool
		body, currentImage = textOnlyBody(from, body)
		if currentImage {
			call.Status, call.Error = 400, "model does not support image input"
			group := ""
			if isGroup {
				group = g.Name
			}
			writeError(w, from, 400, fmt.Sprintf("model %q does not support image input%s", call.Model, textOnlyNote(p, model, group)))
			turnedAway()
			return
		}
	}
	if bodyHas(body, "video") && hasCurrentVideo(from, body) {
		refused, name := false, ""
		if isGroup {
			name = g.Name
			refused = slices.ContainsFunc(ms, func(m provider.Member) bool { return noVideo(m.Provider.ID, m.Model) })
		} else {
			refused = noVideo(p.ID, model)
		}
		if refused {
			call.Status, call.Error = 400, "model does not support video input"
			writeError(w, from, 400, videoRefused(call.Model, name))
			turnedAway()
			return
		}
	}
	if passCaps {
		// the room a cap keeps on an account or key is the check's to use
		// (maoye_eth on X), including members of the selected group.
		p.CapsPassed = true
		ms = capsPassing(ms)
	}
	var target *provider.Group
	if isGroup {
		target = &g
	}
	cands, pl := selection.plan(r, from, body, &p, model, target, ms)
	var group *GroupRef
	// a conversation's affinity is to one model: another's cache is its
	// own, and an agent's side requests (a title, a summary) to a smaller
	// model leave the conversation where it is
	scope, mode, rotate := p.ID+"/"+model, p.Affinity, routingOf(p.Routing) == provider.Rotate
	spread := spreadsSessions(mode, p.Routing)
	leadScope := scope // where the lead of a subagent is kept
	if isGroup {
		group = groupRef(g, ms)
		scope, mode, rotate = provider.GroupPrefix+g.ID, "", routingOf(g.Routing) == provider.Rotate
		spread = spreadsSessions(mode, g.Routing)
		leadScope = scope
	}
	cands, pl, staysHere, refusal := selection.allowedHere(r, cands, pl)
	if refusal != nil {
		call.Status, call.Error = refusal.status, refusal.reason
		writeError(w, from, refusal.status, refusal.message)
		turnedAway()
		return
	}
	if sealedTask {
		cands, pl = s.sealedReaders(cands, pl, sealers)
	}
	// a compaction a provider set to compact natively sealed goes only to
	// the key or account that sealed it, or is refused saying so: never
	// to another, to be refused, dropped or summarised (#1099). Codex's
	// trigger goes only where it can be asked as Codex sent it.
	var checkpoint *checkpointWriter
	if from == provider.Responses {
		if cp, ok := checkpointOf(body); ok {
			checkpoint = &cp
			kept, keptPl, left := checkpointReaders(cands, pl, cp)
			cands, pl = kept, keptPl
			if !left {
				call.Status, call.Error = 400, "native compaction sealed elsewhere"
				writeError(w, from, 400, checkpointError(refusalNames(access.Caller(r.Context())), call.Model, cp))
				turnedAway()
				return
			}
		}
		if compactionTriggerIn(body) {
			var left bool
			if cands, pl, left = s.compactionCarriers(cands, pl); !left {
				call.Status, call.Error = 400, "native compaction not carried"
				writeError(w, from, 400, carrierError(call.Model))
				turnedAway()
				return
			}
		}
		// /responses/compact goes only where it is the provider's own
		// route, or to a ChatGPT or Copilot account as Codex's trigger
		// (responses_compact.go, #7281, #7285)
		if unaryCompact(r) {
			var left bool
			if cands, pl, left = s.unaryCompactCarriers(cands, pl); !left {
				call.Status, call.Error = 400, "unary compaction not served"
				writeError(w, from, 400, unaryCompactError(call.Model))
				turnedAway()
				return
			}
		}
	}
	var accountHeld bool // every candidate was an account or key the calling key may not use
	if keyHeld || accHeld {
		who := keyWho
		var members []provider.Member
		if chose {
			// magpie's own call for the key — a web search, a picture
			// described, a Codex title: of the models the user picked, so
			// the models don't hold it, but the spend lands on an account,
			// and the accounts hold it too
			who.Models = nil
		} else if isGroup {
			members = keyWho.AllowedMembers(&g, ms)
		}
		spent, anySpent := spentAmong(keyWho, cands)
		cands, pl, accountHeld = allowedCandidates(who, cands, pl, members)
		if len(cands) == 0 && anySpent {
			// every model left is one a spent limit of the key's counts
			// (zola_xynb): said as the limit, not as a model gone
			st, msg := spentRefusal(w, spent)
			call.Status, call.Error, call.Usage.ErrType = st, msg, "gateway_key_limit"
			writeError(w, from, st, msg)
			turnedAway()
			return
		}
	}
	// a conversation that stays strictly where it is goes on on its
	// account past the usage cap set on it, and is refused there, not
	// moved, while the account is held as it won't spend its credits
	// (#1797)
	cands, pl, strictHeld := strictKeep(scope, mode, r.Header, body, plain, cands, pl)
	if len(cands) == 0 && (strictHeld != nil || someOf(pl.left, func(w *Weighed) bool { return w.Capped > 0 }) &&
		!anyOpen(pl.left)) {
		// every account there is is held at its usage cap: used up, as far
		// as routing goes, until a window renews — or the one a strict
		// conversation stays on is
		held := pl.left
		if strictHeld != nil {
			held = strictHeld
		}
		var msg, record string
		var back time.Time
		if sealer := checkpointHeld(checkpoint, held, pl); sealer != nil {
			// only the account that sealed the conversation's native
			// compaction was a candidate, and it is held: the others
			// weren't tried for that, not for being held too (#2517)
			msg, back = checkpointCappedError(r.Context(), call.Model, *checkpoint, sealer, time.Now())
			record = checkpointCappedRecord(sealer)
		} else {
			msg, back = cappedError(call.Model, toldTo(access.Caller(r.Context()), held), time.Now())
			if strictHeld != nil {
				msg += ". The conversation stays strictly on that account (Stays: Strict), so MegaPie doesn't move it to another"
			}
			record = cappedRecord(held)
			call.CapHeld = capHeldOne(held)
		}
		if d := time.Until(back); d > 0 {
			w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds())+1))
		}
		call.Status, call.Error = 429, record
		if from == provider.Anthropic {
			msg = quotaResetHint(msg, cappedQuotaResetBack(held, time.Now()))
		}
		writeError(w, from, 429, msg)
		turnedAway()
		return
	}
	if len(cands) == 0 && accountHeld {
		// every account or key the model had is one the calling key may
		// not use (#905), the plan's left saying so: told before the barred
		// and ready ones it may also have
		call.Status, call.Error = 403, "every account outside the key's accounts"
		if keyWho.AgentOnly() {
			call.Error = "every account outside the agent's accounts"
		} else if keyWho.Group != "" {
			call.Error = "every account outside the group's accounts"
		}
		// those the key or its group may use may leave the model out of
		// their own list, the vendor's for their plan or the user's in
		// magpie: that list is what to change, or the accounts (#8603,
		// #9749)
		msg := keyListsError(keyWho, call.Model, pl)
		writeError(w, from, 403, msg)
		turnedAway()
		return
	}
	if len(cands) == 0 && someOf(pl.left, func(w *Weighed) bool { return w.HeldBy != "" }) &&
		!anyOpen(pl.left) {
		call.Status, call.Error = 403, "every account outside the group's accounts"
		writeError(w, from, 403, groupsHeldError(refusalNames(access.Caller(r.Context())), call.Model, pl.left))
		turnedAway()
		return
	}
	if len(cands) == 0 && someOf(pl.left, func(w *Weighed) bool { return w.Barred }) && !someOf(pl.left, func(w *Weighed) bool { return !w.Barred && !w.StandIn }) {
		// every account or key there is was set not to serve the model
		call.Status, call.Error = 403, "every account barred"
		writeError(w, from, 403, barredError(call.Model, pl.left))
		turnedAway()
		return
	}
	if len(cands) == 0 {
		call.Status, call.Error = 404, "no member ready"
		writeError(w, from, 404, fmt.Sprintf("none of %s's models is ready", call.Model))
		turnedAway()
		return
	}
	// the conversation stays with who answered it last, while its
	// affinity says: what the vendor cached of it is read again. Who
	// answered is remembered with only one to route to as well, so that a
	// key or account added while the conversation runs doesn't take it over
	// (#63): its reasoning, sealed by the account that wrote it, is refused
	// by another.
	inOrder := routingOf(p.Routing) == provider.Ordered
	if isGroup {
		inOrder = routingOf(g.Routing) == provider.Ordered
	}
	// the conversation's id hashes its opening, pictures and all (~2 ms
	// of a request with three): the account it stays on and the turn's
	// trace (convOf) read the one hash
	convID := sync.OnceValue(func() string { return conversationID(r.Header, body) })
	affinity := affinityIDOf(r.Header, convID)
	// the reasoning given back to a client that keeps none is this
	// conversation's own (reasoning_recall.go)
	r = withRecallConversation(r, stickKeyOf("", r.Header, affinity))
	stickAt := stickKeyOf(scope, r.Header, affinity)
	underWay.hold(stickAt)
	if lead, _, sub := strings.Cut(stickAt, "|agent:"); sub {
		// a subagent goes where its session's conversation is (withLead),
		// which waits for it
		underWay.hold(lead)
		underWay.lead = lead
	}
	cands, pl, aff, stuck := affineAt(stickAt, scope, mode, rotate, spread, inOrder, r.Header, from, plain, cands, pl)
	if factsOf(from, plain).summary {
		cands, pl = stayCompacted(scope, stuck, compactedKin(r.Header, affinity, metadata), aff, cands, pl)
	}
	defer opened(stuck)
	leadAccount := ""
	if sealedTask && !aff.Kept {
		parent := metadata.Parent
		if parent == "" {
			parent = r.Header.Get("x-codex-parent-thread-id")
		}
		cands, pl, leadAccount = leadFirst(leadScope, parent, cands, pl)
	}
	efforts := turnEfforts{agent: agent, agentPick: provider.AgentEffort(agent), suffix: askedEffort}
	if isGroup {
		efforts.group = &g
	}
	if isGroup && !textOnly && hasCurrentImage(from, body) {
		cands, pl.order = inputCandidates(cands, pl.order, acceptsImage)
		if len(cands) == 0 {
			call.Status, call.Error = 400, "model does not support image input"
			writeError(w, from, 400, fmt.Sprintf("model %q does not support image input%s", call.Model, textOnlyNote(p, model, g.Name)))
			turnedAway()
			return
		}
	}
	if isGroup && hasCurrentVideo(from, body) {
		cands, pl.order = inputCandidates(cands, pl.order, acceptsVideo)
	}
	pin := strings.TrimSpace(r.Header.Get(AccountHeader))
	if pin != "" {
		var status int
		var msg string
		// an account turned off is reached by this machine, or a key
		// held to nothing (pinOff)
		if cands, pl, status, msg = pinTo(pin, cands, pl, from, !keyHeld && !accHeld, pinScopeOf(r)); status != 0 {
			call.Status, call.Error = status, "account pinned: "+pinnedName(pin)
			writeError(w, from, status, msg)
			finishCapture()
			call.refused = true
			s.record(call)
			return
		}
	}
	path := responsePathOf(r)
	if isGroup && path != nil && path.prior.group == g.ID && path.prior.who != "" {
		cands, pl = candsWithout(cands, pl, func(c *candidate) bool { return c.who() != path.prior.who })
		if len(cands) == 0 {
			call.Status, call.Error = writePrevNotFound(w, path.prevID)
			turnedAway()
			return
		}
	}
	cands, pl, smallW := roomy(cands, pl, from, body)
	maySwitch := isGroup && pin == "" && aff.Why != "strict" && !sealedTask && checkpoint == nil && leadAccount == "" && !compacts && !boundRequest(r, plain)
	if maySwitch {
		var until time.Time
		cands, pl, until = readyGroup(cands, pl, time.Now())
		if len(cands) == 0 && !until.IsZero() {
			call.Status, call.Error = 429, groupSpent
			retryAfterOn(w, time.Until(until))
			writeError(w, from, call.Status, call.Error)
			turnedAway()
			return
		}
	}
	// requests that came together go to as many keys or accounts as are
	// alike for them, each counted where it goes until it ends (#5242);
	// one kept, pinned, sealed to its account, or a new conversation
	// leastHeld spread is counted where it is
	poolRouting := p.Routing
	if isGroup {
		poolRouting = g.Routing
	}
	leastHeldIt := aff.Why == "first" && (rotate || spread)
	reorder := !aff.Kept && aff.Why != "strict" && pin == "" && leadAccount == "" && checkpoint == nil && !leastHeldIt
	cands, pl, unburst := burstSpread(poolRouting, target, reorder, cands, pl)
	defer unburst()
	all := cands
	var cacheReport *Request
	if wantsClientCache(r, from) && someOf(cands, func(c *candidate) bool { return c.p.Account != nil && c.p.Account.Agent == "claude" }) {
		var err error
		cacheReport, err = parseAnthropicRequest(body, true)
		if err != nil {
			call.Status, call.Error = 400, err.Error()
			writeError(w, from, 400, err.Error())
			turnedAway()
			return
		}
		cacheReport.clientCache.fresh = true
	}
	shown := aff
	if len(cands) == 1 && aff.Why != "strict" {
		shown = nil // nobody else to stay away from; strict left one alone (#1797)
	}
	link := s.titlePrompts.observe(r, body, metadata, call.Kind, start)
	tierAsked := bodyTier(from, body)        // the service tier the client asked for (#1784)
	effortAsked := requestEffort(from, body) // as the body asked it, for the route and its row
	tr := s.trace.beginFor(r, Route{dirOf: dirOf(from, plain), imageTurn: drawingTurnID(metadata.Turn), imageCaller: drawingCallerKey(r, call.Agent), TitleLink: link, Pinned: pinnedName(pin), Time: start, Agent: call.Agent, Session: sessionOf(r.Header), Conv: convOfBy(r.Header, call.Agent, plain, convID), LastConvs: dshLastConvs(call.Agent, body), ParentSession: titleParentSession(r.Header, metadata, call.Kind), Kind: call.Kind, For: call.For, Model: call.Model, Effort: effortAsked, Tier: tierAsked, Provider: p.ID, Group: group, SealedTask: sealedTask, LeadAccount: leadAccount, Compaction: compactionWho(checkpoint), Subagent: subagent, Moved: moved, SubagentEffort: subagentEffort, Sub: subOf(r.Header), SubagentID: subagentID, Affinity: shown, Order: pl.order, Left: append(slices.Clip(pl.left), smallW...)})
	call.Route = tr.ID
	if watched != nil {
		watched.routeID = tr.ID
	}
	if !sameSlice(plain, body) {
		endHold(plain)
	}
	promptRead := s.inspectPrompt(tr, from, body)
	skipped := passedOver(staysHere)
	sent := "" // the reasoning the last try's model was asked for
	var bill generationUsage
	mostOutput := 0
	if isGroup {
		mostOutput = g.Output
	}
	var previous *holdWriter
	var firstBegan time.Time // when the first try began
	streams := streamOf(body)
	if from == provider.Gemini {
		streams = strings.Contains(r.URL.Path, "streamGenerateContent")
	}
	// what it asked, for its row (usage.Extra)
	keepAsked(r.Context(), effortAsked, streams)
	// ended is when the last try's reply ended: the request's ms end there,
	// not after what magpie writes down of it once it has (#1939: sticks
	// and the provider's last answer, saved to disk, took seconds on a busy
	// disk, and the reply's speed counted them as its own)
	var ended time.Time
	// the compaction a provider set to compact natively seals, read on the
	// way to Codex, and who sealed it remembered once it has answered
	// (#1099)
	var sealedBy *candidate
	if from == provider.Responses && (compactionTriggerIn(body) || unaryCompact(r)) {
		watch := &compactionWatch{w: w}
		w = watch
		defer func() {
			if sealedBy != nil {
				if enc := watch.sealed(); enc != "" {
					wroteCheckpoint(enc, sealedBy)
				}
			}
		}()
	}
	// the plan as it stands for the tries: whether the one that answers
	// stood in for a member listed ahead of its own (standsInFor)
	plannedCs, plannedOrder := listedAt(cands), pl.order
	nearBehind := map[string]bool{}
	var convo string
	var holds tryHolds
	defer func() {
		holds.finish(&s.acctSessions, convo, call.Status > 0 && call.Status < 400)
	}()
	walk := routeWalk{queue: s.routeQueue(all, isGroup), choices: cands}
	q := &walk.queue
	q.checkQuota = maySwitch
	defer q.close()
	for walk.more() {
		holds.finish(&s.acctSessions, convo, false)
		i, c := walk.take()
		q.follow(&c)
		if cs, ok := signedOutLast(walk.choices, i, q.outBehind); ok {
			// signed out since the request was planned: the next is
			// asked, and this one only once nothing else is left
			s.trace.update(tr, func(t *Route) { t.Order = saidSignedOut(t.Order, &c) })
			walk.choices = cs
			walk.reconsiderOrder()
			continue
		}
		busyHere, busyAt := false, -1
		sessionLimit := c.p.SessionLimit()
		if sessionLimit > 0 {
			if convo == "" {
				convo = capSession(who.agent, r.Header, body)
			}
			busyHere, busyAt = s.convoBusy(walk.choices, i, convo)
		}
		movable := previous == nil && !staysWithin(aff, &c) && !busyHere
		if q.handed.release == nil && movable && walk.preferFree(s, i, &c, busyAt) {
			continue
		}
		if n := sessionLimit; n > 0 {
			leave, full, freeAt := s.acctSessions.enter([]sessionCap{{c.who(), n}}, convo)
			if full != nil {
				if previous != nil {
					previous.release()
					break
				}
				msg := acctSessionsSaid(c.replyLabel(r.Context()), n)
				s.trace.update(tr, func(t *Route) { t.Order = saidSessionsFull(t.Order, &c, n, freeAt) })
				if movable && walk.more() && aff.Why != "strict" && pin == "" && !boundRequest(r, plain) {
					continue
				}
				call.Status, call.Error, call.Usage.ErrType = http.StatusTooManyRequests, msg, "account_sessions"
				w.Header().Set("X-Should-Retry", "false")
				writeError(w, from, call.Status, call.Error)
				break
			}
			holds.leave, holds.owner = leave, c.who()
		}
		turn := capTurn{candidate: &c, holds: &holds, queued: &q.waited, seat: &q.handed}
		near, queueErr := s.planTurn(r.Context(), &turn)
		if queueErr != nil {
			call.Status, call.Error = canceled(r.Context())
			break
		}
		// an account at its cap as its try begins was let in past it on
		// purpose when a reset was spent for it (letPast), and goes. Any
		// other was planned under its cap and came to it since, as the
		// turns of other sessions came back and were read: it is held
		// now, not sent as though let in, counted out nowhere (#6958: two
		// sessions' turns planned at 88.5% of a 90% cap, checked once a
		// reading said 90%, both went, to 93%)
		var atCap *capHold
		gate := near && aff.Why != "strict" && (len(walk.choices) > 1 || userCapped(&c))
		if gate {
			atCap = capHeld(&c.p, &c.p, c.model, time.Now())
		}
		if gate && (atCap == nil || !c.letPast) {
			// within nearCapPoints of its usage cap, the account takes one
			// turn at a time (dyzdyz010 on Discord): busy, the turn goes to
			// the next one first, this one kept behind them, else waits for
			// the turn before it and is held by what that one left. A
			// conversation kept strictly on it goes on past its cap, as
			// strictKeep keeps it; one that goes on from a plain summary
			// waits for its turn here (stayCompacted).
			h := atCap
			if h == nil {
				canMove := walk.more() && !nearBehind[c.who()] && !(aff.compacted && c.rest == aff.Last)
				var later bool
				h, later, queueErr = s.takeNearTurn(r.Context(), tr, &turn, canMove)
				if queueErr != nil {
					call.Status, call.Error = canceled(r.Context())
					break
				}
				if later {
					nearBehind[c.who()] = true
					walk.giveWay(i, len(walk.choices)-1, &c)
					continue
				}
			}
			if h != nil {
				holds.near.release()
				c.capped = h
				ws := barredOf(c.alone(), &c.p, false, from)
				msg, back := cappedError(call.Model, toldTo(access.Caller(r.Context()), ws), time.Now())
				if previous != nil {
					previous.release()
					break
				}
				if d := time.Until(back); d > 0 {
					w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds())+1))
				}
				call.Status, call.Error, call.CapHeld = 429, cappedRecord(ws), capHeldOne(ws)
				if from == provider.Anthropic && i == 0 && len(all) == 1 && len(pl.capped) == 0 && len(pl.held) == 0 {
					msg = quotaResetHint(msg, cappedQuotaResetBack(ws, time.Now()))
				}
				writeError(w, from, 429, msg)
				break
			}
		}
		if c.p.Account == nil && len(c.p.BudgetsOn()) > 0 {
			// a provider's budget is checked again as its try begins, the
			// tries under way counted: tries planned together, or a long
			// wait since, could take it past (provider_budget.go). Held,
			// it goes as one at its budget at plan time does
			let, h := budgetTake(c.p, c.model, access.Caller(r.Context()).KeyID, int64(len(body)), int64(bodyOutput(from, body)), time.Now())
			if h == nil {
				holds.budget = let
			} else {
				c.capped = h
				ws := barredOf(c.alone(), &c.p, false, from)
				msg, back := cappedError(call.Model, toldTo(access.Caller(r.Context()), ws), time.Now())
				if previous != nil {
					previous.release()
					break
				}
				if d := time.Until(back); d > 0 {
					w.Header().Set("Retry-After", strconv.Itoa(int(d.Seconds())+1))
				}
				call.Status, call.Error = 429, cappedRecord(ws)
				writeError(w, from, 429, msg)
				break
			}
		}
		hw := newHoldWriter(w)
		hw.checkQuota = maySwitch
		hw.ctx, hw.proto, hw.streams = r.Context(), from, streams
		if tr != nil {
			// the route the request is in, which its usage row and the
			// Routing page have by id (remote_route.go)
			hw.note(routeHeader, strconv.FormatInt(tr.ID, 10))
		}
		report := cacheReport
		if c.p.Account == nil || c.p.Account.Agent != "claude" {
			report = nil
		}
		cacheReportTry(hw, report)
		attemptBody := withModelSystem(r, c.p, c.model, from, body)
		// Codex's detail "original" goes only where it is taken (qiu_eth)
		if from == provider.Responses && !takesOriginalDetail(c.p) {
			attemptBody = originalAsHigh(attemptBody)
		}
		// a group tells agents the longest reply a member of it gives
		// (groupEntries); each member is asked for no more than its own.
		// Outside a group only the user's own Max output lowers a request
		// (userOutput): a vendor's figure may be stale, the user's is asked
		attemptBody = c.requestOutput(from, attemptBody, isGroup, intent.limitOutput)
		if mostOutput > 0 {
			attemptBody = withMaxOutput(from, attemptBody, mostOutput)
		}
		attemptBody = withThinkingRoom(c.p, c.model, from, attemptBody)
		attemptBody, choice := efforts.apply(&c, from, attemptBody)
		// a member sent fast is, in its vendor's words, where its model
		// has a fast mode; else it goes as the agent asked
		fast := c.fast && provider.CanFast(c.p, c.model)
		ownFast := fast && provider.OwnFast(c.p, c.model)
		if fast && (!ownFast || from == provider.Chat || from == provider.Responses) {
			// the user's own provider is never sent Claude's speed "fast"
			// in the agent's words, which a relay of theirs may turn
			// away: it is asked for priority on its OpenAI API (#1615,
			// forwardTranslated)
			attemptBody = withFast(from, attemptBody)
		}
		// a pick sent Ultrafast (#1954) asks for it in OpenAI's words; in
		// Claude's, which have none, the try carries it (withUltra). So
		// does one sent fast on a provider whose extra body asks for
		// Ultrafast itself (KoiLx0 on X): fast is never sent slower than
		// the user asked of the provider, and a tier the extra body forces
		// ("!service_tier") goes over both as it says (WithExtraBody). On
		// a provider the user added by its address it is asked for as its
		// Fast is (OwnFast).
		ultra := fast && (c.ultra || extraUltra(c.p))
		if ultra && (from == provider.Chat || from == provider.Responses) {
			attemptBody = withFields(attemptBody, map[string]any{"service_tier": "ultrafast"})
		}
		// a member known not to think is sent no reasoning ask (#950): the
		// group reasons for the members that do, and asking one that can't
		// is what some vendors turn away with a 400. Every other field goes
		// as the agent sent it, and which member goes first is unchanged.
		// One the user fixed at an effort is left as it is: that is the
		// user saying this model does think, over a catalog that may be
		// wrong about it (the Trae plugin's own model, #950)
		quiet := isGroup && c.effort == "" && quietTo(c.p.ID, c.model)
		if provider.Reasonless(c.p.ID, c.model) {
			// a model the user said takes no reasoning ask is sent none,
			// in a group or not, at a fixed effort or not: not even
			// reasoning turned off (yuexian7 on Discord: its vendor
			// answers reasoning_effort with 422)
			quiet = true
			attemptBody = withoutAnyReasoning(from, attemptBody)
		} else if quiet {
			attemptBody = withoutReasoningAsk(from, attemptBody)
		} else {
			// within the levels the calling key may use (key_levels.go)
			attemptBody = s.withinKeyLevels(r.Context(), from, attemptBody, c.p, c.model)
		}
		// the reasoning the model is asked for, whoever chose it
		sent = sentEffort(from, attemptBody, c.p, c.model)
		if !takesEffort(&c, sent) {
			if j := effortMate(walk.left(), &c, sent); j >= 0 {
				// its plan doesn't take this level, which another account
				// of its member may (#520): that one first, this one after
				j += i + 1
				walk.giveWay(i, j, &c)
				continue
			}
		}
		openAI := from == provider.Chat || from == provider.Responses
		if (openAI && askedTier(attemptBody) == "ultrafast" || ultra && from == provider.Anthropic) && !takesTier(&c, "ultrafast") {
			if j := tierMate(walk.left(), &c, "ultrafast"); j >= 0 {
				j += i + 1
				walk.giveWay(i, j, &c)
				continue
			}
		}
		seat, seatErr := walk.acquire(r.Context(), s, tr, &c, &holds, movable)
		if errors.Is(seatErr, errMoved) {
			walk.reconsiderOrder()
			continue
		}
		q.handed.discard()
		if seatErr != nil {
			if r.Context().Err() != nil {
				call.Status, call.Error = canceled(r.Context())
				break
			}
			if previous != nil {
				previous.release()
				break
			}
			if !busyHere && pin == "" && aff.Why != "strict" && !boundRequest(r, plain) && walk.moreQueues(i, &c) {
				continue
			}
			msg := laneMessage(r.Context(), &c, seatErr, q.waited.Milliseconds())
			if call.To == "" {
				call.Provider, model = c.p.ID, c.model
			}
			call.Status, call.Error, call.Usage.ErrType = http.StatusTooManyRequests, msg, ""
			w.Header().Set("Retry-After", seatRetryAfter(seatErr))
			writeError(w, from, call.Status, call.Error)
			break
		}
		if call.To != "" {
			bill.handoff(r, &call, &s.trace, tr)
		}
		call.Provider, call.To, call.Usage = c.p.ID, "", Usage{}
		model = c.model
		claimReasoning(hw, r, agent, from, &c)
		if firstBegan.IsZero() {
			firstBegan = q.began
		}
		try := Try{Effort: sent, Fixed: choice.fixed, Fast: fast, Start: q.began, Queued: q.waited.Milliseconds()}
		q.waited = 0
		attempt := generationAttempt{req: r, from: from, member: &c, reply: hw, call: &call, route: tr, try: &try, live: capture.live, prompt: promptRead}
		attempt.begin(&s.trace)
		ctx := r.Context()
		if ownFast {
			ctx = withOwnFast(ctx)
		}
		if ultra && from == provider.Anthropic {
			ctx = withUltra(ctx)
		}
		hw.onceKept(func() { attemptBody = nil })
		if isGroup && path != nil && c.p.Account != nil {
			path.served = groupAccount{group: g.ID, who: c.who()}
		}
		attempt.send(s, ctx, seat, attemptBody)
		if hw.status > 0 && hw.status < 400 && !hw.refused {
			heardReasoning(r, agent, call.Kind, from, &c, call.To, call.Usage, hw.saidHeader(reasoningIncludedHeader))
		}
		call.Error = c.p.MaskError(call.Error)
		ended, bill = attempt.finish(firstBegan, tierAsked)
		if r.Context().Err() != nil && !hw.ended {
			// the agent went away: nobody failed, and nobody else is asked
			call.Status, call.Error = canceled(r.Context())
			try.Status, try.Error, try.Fail = call.Status, call.Error, failCanceled
			watched.attempt(call, try, c.p.ID, sent, hw, capture)
			s.trace.finishTry(tr, &try)
			break
		}
		if hw.stuck != "" {
			call.Status, call.Error = http.StatusGatewayTimeout, hw.stuck
			try.Status, try.Error = call.Status, call.Error
			watched.attempt(call, try, c.p.ID, sent, hw, capture)
			s.trace.finishTry(tr, &try)
			break
		}
		watched.attempt(call, try, c.p.ID, sent, hw, capture)
		if hw.retired && !autoPicks(&c) {
			provider.Retire(c.p.ID, c.model)
		}
		if hw.quota != nil && call.Status == http.StatusTooManyRequests && !hw.passing && !hw.ended && call.Usage.Input == 0 && call.Usage.Output == 0 {
			try.Fail = failQuota
			try.Rest = c.rememberQuota(hw.quota.ResetsAt)
			if previous == nil && r.Context().Err() == nil {
				if next := quotaMate(&c, walk.left(), time.Now()); next != nil {
					s.trace.finishTry(tr, &try)
					skipped = append(skipped, c.label()+": "+call.Error)
					previous = hw
					walk.replace(next.alone())
					q.planned = walk.left()
					continue
				}
			}
		}
		hw.release()
		if hw.passing {
			clientResponseID = call.Usage.ResponseID
		}
		if call.Status < 400 && call.Error != "" && (r.Context().Err() == nil || hw.errored && hw.ended) {
			s.finishStreamFailure(&attempt)
			unanswered(stuck, &c)
		} else if call.Status < 400 {
			servedCandidate(&c)
			stoodIn := standsInFor(&c, plannedCs, plannedOrder)
			answeredStanding(stuck, &c, aff.Turn, call.Usage, stoodIn, aff.Within, start, aff.summed)
			underWay.ended = turnEnded(call.Usage.Stop) && !compacts
			sealedBy = &c
		} else if try.Fail == "" {
			text := readError([]byte(call.Error))
			try.Fail = text.failureLabel(&c, call.Status, call.Usage.ErrType)
		}
		if note := hw.refusalNote(&call.Usage); note != "" {
			try.Fail, try.Error = failRefused, c.p.MaskError(note)
		} else if anthropicSafeguardsText(call.Error) {
			try.Fail = failRefused
		}
		s.trace.finishTry(tr, &try)
		break
	}
	if len(skipped) > 0 {
		call.Fallback = strings.Join(skipped, "; ")
	}
	call.Millis = time.Since(start).Milliseconds()
	if !ended.IsZero() {
		call.Millis = ended.Sub(start).Milliseconds()
	}
	call.Usage.ResponseID = clientResponseID
	finishCapture()
	replyDigest := ""
	if link != nil && isTitleKind(call.Kind) && call.Status < 400 && call.Error == "" && !call.ResponseTruncated {
		replyDigest = titleReplyDigest([]byte(call.ResponseBody))
	}
	prompt := promptRead()
	tries := 0 // the request's tries, as its route lists them
	s.trace.update(tr, func(t *Route) {
		t.Done, t.Status, t.Error, t.Millis, t.CapHeld = true, call.Status, call.Error, call.Millis, call.CapHeld
		// the id the agent reads beside the reply, so the session that
		// keeps it can be found after the fact (dsh's replays)
		t.ResponseID = call.Usage.ResponseID
		tries = len(t.Tries)
		if t.TitleLink != nil && isTitleKind(t.Kind) && call.Status < 400 && call.Error == "" && !call.ResponseTruncated {
			link := *t.TitleLink
			link.Reply = replyDigest
			t.TitleLink = &link
		}
		if call.To != "" {
			t.Usage = append(t.Usage, bill.charges(&call)...)
		}
		t.Tokens = call.Usage.Input + call.Usage.Output + call.Usage.CacheRead + call.Usage.CacheWrite
		t.FirstReasoning, t.ReasoningHidden = call.FirstReasoning, call.ReasoningHidden
		t.Output, t.Reasoning, t.TTFT, t.FirstText, t.Flow = call.Usage.Output, call.Usage.Reasoning, call.TTFT, call.FirstText, call.Flow
		t.Sent, t.Own, t.Retried, t.Queued = bill.sent, bill.own, bill.retried, bill.queued
		if prompt != nil {
			t.Prompt = prompt.calibrated(promptCounted(t.Usage), t.window)
		}
		if n := len(t.Tries); n > 0 && call.Status < 400 {
			t.Served, t.Swapped, t.Routed = t.Tries[n-1].Served, t.Tries[n-1].Swapped, t.Tries[n-1].Routed
			t.Upstream, t.Counted = t.Tries[n-1].Upstream, t.Tries[n-1].Counted
		}
		t.Archive = call.archiveName()
	})
	s.record(call)
	if call.To != "" {
		bill.finish(r, &call, tries, prompt)
	} else if call.Status >= 400 {
		logTurnedAway(r, &call, model, "")
	}
}

// sinceStart is a time d into a try that began before into the request,
// as ms from the request's start; 0 for none.
func sinceStart(before, d time.Duration) int64 {
	if d <= 0 {
		return 0
	}
	return (before + d).Milliseconds()
}

// attempt sends a request to one provider. call.To stays empty when the
// provider has no endpoint to send it to.
func (s *Server) attempt(w http.ResponseWriter, r *http.Request, from provider.Protocol, p provider.Provider, model string, body []byte, call *Call) (int, string) {
	if heldOnly(r, p, model) {
		return writeError(w, from, http.StatusBadGateway, heldOnlyRefused), heldOnlyRefused
	}
	liveOfInflight(inflightOf(r.Context())).routed(p.ID, unprefixed(model))
	// the tier the reply said, unknown where the vendor's word tells
	// nothing (servedTierAt)
	defer func() { call.Usage.Tier = servedThere(w, p, servedTierAt(p.VendorHost(), call.Usage.Tier)) }()
	// An answer on the Anthropic wire whose input held its cache is booked
	// with the cache counted once (cache_in_input.go). Deferred before
	// real, so it runs after it, on the vendor's own counts.
	defer func() {
		if call.To == provider.Anthropic {
			call.Usage = s.cacheOnce(p, model, from, body, call.Usage)
		}
	}()
	if h, ok := w.(*holdWriter); ok {
		// the agent has the reply: the body isn't asked with again, and
		// only cacheOnce may read it yet
		id := p.ID
		h.onceKept(func() {
			if call.To != provider.Anthropic || s.countsApart(id, model) {
				body = nil
			}
		})
	}
	// What a plugin estimated (Usage.Estimated, plugins#1615) went to the
	// client with the reply; from here on the try's usage is what its
	// vendor counted alone, for the ledger, prices, routing and every other
	// reader of call.Usage. Only a plugin and another magpie are believed
	// that a count is one (usage_marks.go)
	defer func() { call.Usage = call.Usage.saidBy(p).real() }()
	// A call naming no function, and its answer, go to nobody
	// (nameless_calls.go, #7565), relayed or translated.
	if from == provider.Responses {
		body = namelessItemsOut(body)
	}
	// Native ChatGPT accounts accept standalone tool outputs themselves
	// (joinToolRuns, orphanedToolOutputs), but not a call with no result
	// after it: the ChatGPT backend refuses it "No tool output found for
	// function call <id>" as OpenAI's API does, on every turn after
	// (JiYiice on X, Pi on a ChatGPT account's model), so pairToolItems
	// runs for every account. Codex sends every call answered, so its own
	// request goes byte for byte.
	if from == provider.Responses {
		relayed := p.Account == nil || p.Account.Agent != "codex"
		body = mendToolItems(body, relayed, relayed)
	}
	if from == provider.Chat {
		// a call kept with an empty id, which a strict upstream turns
		// the whole request away for (#2611); before the relay, the
		// translation and a plugin's fetch alike
		body = chatCallIDs(body)
		// a call naming no function, and its answer, by the ids just
		// given (nameless_calls.go, #7565)
		body = namelessChatCallsOut(body)
	}
	if from == provider.Gemini {
		// a functionResponse with no name, which Google turns the
		// whole request away for (#9765)
		body = geminiResultNamesOut(body)
	}
	// a response the request named that magpie doesn't hold goes only to
	// a provider it is relayed to as written (prev_response.go): Claude's
	// and the ChatGPT backend's accounts drop it, as a translation does
	noteAnswered(r, "", "")
	if id := prevLost(r); id != "" && p.Account != nil && (p.Account.Agent == "claude" || p.Account.Agent == "codex") {
		return writePrevNotFound(w, id)
	}
	// every request to the provider goes through its own proxy, if it has
	// one (#237), or the model's own (rigentei on X): Via reads the model
	// off the ctx, so it is said first
	r = r.WithContext(p.Via(provider.WithModel(r.Context(), p.ID, model)))
	// the reply says who answered it (#822)
	noteMember(w, r, p, model)
	// A Claude Code subscription must run through the genuine binary. Direct
	// OAuth HTTP requests are content-classified as third-party traffic when
	// they carry another agent's harness (Pi, OpenCode, and others).
	if p.Account != nil && p.Account.Agent == "claude" {
		call.To = provider.Anthropic
		// the user asked for no Claude request to leave while its way out
		// is in a region Anthropic doesn't list (egress.Hold): it goes no
		// further, and as a request that never left, nobody rests for it
		// and the next member is asked
		if err := egress.Hold(r.Context()); err != nil {
			msg := nameOnce(p, err.Error())
			return writeError(w, from, http.StatusBadGateway, msg), msg
		}
		return s.serveClaudeSubscription(w, r, from, p, model, body, &call.Usage)
	}
	// Copilot's Auto (all a Student plan may pick) is asked which model it
	// picks, as Copilot's clients do, and the request goes to that model on
	// the APIs it is served on, with the session's token
	if model == provider.CopilotAuto && p.Account != nil && p.Account.Agent == "copilot" {
		r = r.WithContext(provider.WithAutoPrompt(r.Context(), lastUserText(from, body)))
	}
	if ctx, m, err := p.ResolveAuto(r.Context(), model); err != nil {
		msg := nameOnce(p, err.Error())
		return writeError(w, from, 502, msg), msg
	} else if m != model {
		// the model Auto picked, through its own proxy if it has one
		r, model = r.WithContext(p.Via(provider.WithModel(ctx, p.ID, m))), m
		noteMember(w, r, p, model)
	}
	// an OpenAI model a relay lists on Responses, where the user gave its
	// Chat URL alone, may be asked on Responses at that URL (#2822)
	p.AskResponsesAtChatBase(model)
	// Mistral's Responses API, for a Studio key alone: the key's kind is
	// asked of whoami for a Responses request, as a Chat one asks it, and
	// a request with more images than Mistral takes goes on Chat, where
	// the oldest are left out (mistral_responses.go)
	if from == provider.Responses && p.MistralResponses() {
		p.MistralKindAsked(r.Context())
		if mistralImagesOver(body) {
			p.Responses = ""
		}
	}
	// a request asked on the Interactions route, for a Copilot model that
	// lists /interactions, goes there as the Copilot CLI asks it
	// (copilot_interactions.go); what it can't say there goes on Chat
	if from == provider.Gemini && ixAsked(r.Context()) {
		if status, msg, done := s.copilotInteractions(w, r, p, model, body, call); done {
			return status, msg
		}
	}
	// a backend that only streams gets a non-streaming request translated
	// (the provider is always streamed on that path) rather than relayed,
	// except a plugin's on Responses, which is relayed streamed and given
	// back whole (gathers)
	to := modelProtocols(p, model)
	relayable := slices.Contains(to, from) && (p.Account == nil || !p.Account.Stream || streamOf(body) || gathers(p, from, body))
	relay := relayable
	// a subagent's task its lead sealed (#1109) is lost by a translation,
	// as a native compaction is (#1099): responsesParts reads an
	// agent_message's text and images alone, so the sealed body would be
	// dropped and the NEW_TASK header asked alone. Every downgrade below
	// leaves a sealed task with who can open it, as it came, or the request
	// fails saying so
	sealed := from == provider.Responses && hasSealedAgentMessage(body)
	// a Claude model is asked on Messages whatever API the client spoke,
	// for the cache breakpoints the translation adds: OpenCode speaks Chat
	// for every model, and a relay drops cache_control on Chat, so every
	// turn was billed uncached (ReturnTrue on Discord, after #997)
	if relay && from != provider.Anthropic && p.OnMessages(model) && slices.Contains(to, provider.Anthropic) {
		relay = false
	}
	// nor is one its relay lists on Responses alone relayed on Chat, where
	// New API's Codex channel turns every request away (#2822)
	if relay && from == provider.Chat && p.OnDeclaredResponses(model) && slices.Contains(to, provider.Responses) {
		relay = false
	}
	// a web search offered is done by the provider, or by magpie for it,
	// which a relayed request can't. The request is translated on the
	// client's own API all the same, not on Chat: Codex offers web_search
	// on every turn, and on a provider serving Responses each went out as
	// Chat (#997, Xiaomi MiMo)
	ownAPI := false
	// except a subagent's task its lead sealed (#1109): only the server
	// that sealed it reads it, and a translation would drop it; and Codex's
	// turn to a relay that takes it as Codex sent it (codexAsSent): the
	// translation merged the developer message into instructions, sent
	// apply_patch as a function, left web_search out and added
	// max_output_tokens, the shape such a relay turns away (maralica on
	// Discord). Its web_search goes to the relay as sent.
	if relay && searchedForIt(r.Context(), p, from, model, body) && !(sealed || codexAsSent(p, r.Header)) {
		relay, ownAPI = false, true
	}
	// Claude Code's advisor, which magpie runs for a model whose upstream
	// can't (advisor_serve.go): a relay would leave it out (advisorTools)
	if relay && advisedHere(r, p, from, from, model, body, modelIDsOf(r.Context())) {
		relay, ownAPI = false, true
	}
	// Copilot seals an argument the tools mark "encrypted" (spawn_agent's
	// message, MultiAgentV2) and then can't open what it sealed: the
	// subagent's turn came back "Encrypted function output content could
	// not be decrypted or decoded" (2026-10-17, a real account). Translated,
	// the marks are left out and the call goes back to Codex unsealed.
	if relay && from == provider.Responses && p.Account != nil && p.Account.Agent == "copilot" && asksSealing(body) {
		relay, ownAPI = false, true
	}
	// Zen's free models, and Go's own, are asked as OpenCode asks them
	// (zenfree.go)
	if p.OpenCodeShaped(model) {
		relay = false
	}
	// a Gemini client that asked for one body is asked on the first API
	// usable gives, Chat where the provider has one too; but one asking an
	// image's size or shape (imageConfig) or a tier on the Gemini API, the
	// only one that takes it: on Chat the picture came at the model's
	// default size (#3820)
	if relay && from == provider.Gemini && !streamOf(body) && !p.IsVertex() && to[0] != from &&
		!topGet(body, "generationConfig").Get("imageConfig").IsObject() && bodyTier(from, body) == "" {
		relay = false
	}
	// a Qwen model that thinks gives one JSON body only with its thinking
	// off: DashScope turns the request away with "parameter.enable_thinking
	// must be set to false for non-streaming calls". One asked for whole is
	// asked streamed on Chat and given back whole, its thinking as the
	// model would have done it (ZekeXiao on X: a request of magpie's own on the
	// Qwen Token Plan, which magpie asks for one body)
	if relay && from == provider.Chat && !streamOf(body) && dashScope(p) {
		relay, ownAPI = false, true
	}
	// a Chat client's custom tool (Cursor's ApplyPatch,
	// chat_custom_tool.go): no Chat API takes the flat one Cursor sends,
	// and a relay hands the client the call's arguments as the model
	// wrote them, not the input it runs. Translated, it is offered as a
	// function, and the call gives its input back
	if relay && from == provider.Chat && chatHasCustomTool(body) {
		relay, ownAPI = false, true
	}
	// Codex's compaction trigger, or a compaction sealed where native
	// compaction is on, goes as it came: a translation would leave it out
	// (#1099)
	keep := s.keepsCompaction(from, p, model, body)
	// /responses/compact goes as it came to a provider that has the
	// route, or as Codex's trigger to an account that carries it
	// (responses_compact.go)
	compact := from == provider.Responses && unaryCompact(r)
	if compact {
		keep, relayable = true, s.compactsUnary(p, model)
		relay = relayable
	}
	if relay && !keep {
		if from == provider.Responses {
			if p.MistralResponses() {
				ownAPI = mistralToolsOff(body) || !inCompaction(r.Context()) && hasOtherItem(body)
			} else if p.Account != nil && p.Account.Agent == "copilot" && grokModel(model) {
				ownAPI = hasCustomTool(body)
			}
		}
		if ownAPI || p.AsksStreamOnly() && !streamOf(body) {
			relay, ownAPI = false, true
		}
	}
	if (keep || sealed) && relayable {
		relay, ownAPI = true, false
	}
	// a plugin that wants the agent's request as it came is sent it
	// whatever magpie would have changed for it above: a search, an
	// advisor, a stream asked for (plugin_as_sent.go)
	if !relay && asSentFor(r.Context(), p, from) != nil && slices.Contains(to, from) {
		relay, ownAPI = true, false
	}
	if relay {
		call.To = from
		// a web search magpie ran for the model, replayed to a provider
		// that runs none: left out, as a translation leaves it, since the
		// provider's own chat form answers it with nothing (withoutSearchCalls).
		// A relay Codex's turns go to as sent, and a native compaction,
		// keep what Codex sent.
		if from == provider.Responses && !keep && !searchesModel(p, from, model) && !codexAsSent(p, r.Header) {
			body = withoutSearchCalls(body)
		}
		if from == provider.Responses && !keep {
			body = customCallsAsFunctions(p, model, body)
		}
		return s.passthrough(w, r, p, from, model, body, &call.Usage)
	}
	if keep {
		msg := fmt.Sprintf("%s doesn't serve %s on the Responses API, so Codex's native compaction can't be asked of it", p.Name, model)
		if compact {
			msg = unaryCompactError(model)
		}
		return writeError(w, from, 400, msg), msg
	}
	if len(to) == 0 {
		msg := p.Name + " has no endpoint configured"
		return writeError(w, from, 502, msg), msg
	}
	target := to[0]
	switch {
	case from == provider.Gemini && p.IsPlugin() && slices.Contains(to, provider.CodeAssist):
		// @ai-sdk/google receives the Gemini request inside a Code Assist
		// envelope even when Google is listed as a secondary API (#11904).
		target = provider.CodeAssist
	case ownAPI && slices.Contains(to, from) && !firstElsewhere(&p, model, from):
		target = from
	}
	if id := prevLost(r); id != "" {
		return writePrevNotFound(w, id)
	}
	call.To = target
	return s.translate(w, r, p, from, target, model, body, &call.Usage)
}

// firstElsewhere is whether model is best asked on an API other than
// from at p, which modelProtocols puts first: Responses for an OpenAI model on
// OpenAI's API, or one its relay lists there alone, Messages for a Claude
// model where it is served.
func firstElsewhere(p *provider.Provider, model string, from provider.Protocol) bool {
	return (p.ResponsesFirst(model) || p.OnDeclaredResponses(model)) && from != provider.Responses || p.MessagesFirst(model) && from != provider.Anthropic
}

// autoPicks is whether c is Copilot's Auto, which picks the model itself.
func autoPicks(c *candidate) bool {
	return c.model == provider.CopilotAuto && c.p.Account != nil && c.p.Account.Agent == "copilot"
}

// lastUserText is what the user said last (userSaid), which Copilot's Auto
// picks a model for — not a notice or reminder the agent put in after it.
func lastUserText(from provider.Protocol, body []byte) string {
	req, err := parse(from, body)
	if err != nil {
		return ""
	}
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if m := req.Messages[i]; m.Role == "user" {
			if said := userSaid(m); said != "" {
				return said
			}
		}
	}
	return ""
}

var connFailed = lazyre.New(`dial tcp |dial udp |lookup [^ ]+|TLS handshake timeout|network is unreachable|no route to host|Unable to connect|ConnectionRefused|FailedToOpenSocket|ENOTFOUND|EAI_AGAIN|ECONNREFUSED|ENETUNREACH|EHOSTUNREACH`)

func (s *Server) forward(ctx context.Context, p provider.Provider, to provider.Protocol, model, path string, payload upstreamBody, in http.Header) (res *http.Response, err error) {
	body := payload.data
	defer func() {
		if err == nil {
			heardReplyFor(ctx, p, model, in, res)
			// nor in the stream's events (served_events.go)
			codexEventsOnlyMovedFor(ctx, model, in, res)
			noteWireModel(ctx, p, res)
			if res != nil {
				res.Header.Del(provider.ShapeRefusedHeader)
				res.Header.Del(shapeToldHeader)
			}
		}
	}()
	// a way of a key's request that asks outside serve's tries waits for
	// the key's slot here (key_slots.go); taken already, it goes on
	if _, err := keySlot(ctx); err != nil {
		return nil, err
	}
	if sendingAsSent(ctx) {
		// as the agent sent it, nothing refitted (plugin_as_sent.go) but
		// for the image size the user set (image_shrink.go)
		body = imagesShrunk(p, to, body)
		res, err = s.forwardAsSent(ctx, p, to, path, body, in)
		if err != nil {
			if ctx.Err() == nil {
				// what to check on the other magpie's computer (remote_reach.go)
				err = provider.WithRemoteReachHint(p, err)
			}
		}
		return res, err
	}
	if p.ImageFilesAt(to) {
		// which images a try named by file (deepseek_files.go)
		ctx = context.WithValue(ctx, dsSentKey{}, &dsSent{})
	}
	// the reasoning a client that doesn't keep it was given with its
	// calls, back on them (reasoning_recall.go); and this reply's
	// remembered for the next
	wire := payload.name()
	body = s.recalledReasoning(ctx, p, to, model, wire, body)
	defer func() {
		if err == nil {
			s.tapReasoning(ctx, p, to, model, wire, body, res)
		}
	}()
	payload.data = body
	res, err = s.forwardOnce(ctx, p, to, path, payload, in)
	if err != nil && ctx.Err() == nil && connFailed.MatchString(err.Error()) && !proxyDown.MatchString(err.Error()) {
		err = provider.WithRemoteReachHint(p, err)
	}
	return res, err
}

// forwardOnce is one request to the provider, as forward makes it.
func (s *Server) forwardOnce(ctx context.Context, p provider.Provider, to provider.Protocol, path string, payload upstreamBody, in http.Header) (*http.Response, error) {
	body, wire := payload.data, payload.name()
	reqCtx := ctx
	ctx = s.metered(p.Via(ctx), p, "")
	body = deepseekToolPatterns(p, to, body)
	body = grokToolPatterns(p, to, wire, body)
	body = deepseekTokenField(p, to, wire, body)
	body = chatTokenField(p, to, body)
	body = toolOneOfAsAnyOf(p, to, body)
	body = geminiToolJSON(wire, body)
	body = copilotGeminiToolsFit(p, to, body)
	body = copilotGeminiToolShapes(p, to, body)
	body = copilotGrokFlat(p, to, body)
	body = kimiToolTypes(p, to, body)
	// tool schemas whose $refs loop where Vertex AI turns the request
	// away, broken (ref_loops.go, #9463)
	body = googleToolRefLoops(to, wire, body)
	body = geminiTypes(wire, body, copilotGemini(p, body))
	body = kimiLockedSampling(p, to, wire, body)
	body = clinePin(p, to, wire, body)
	// the upstream provider the user picked for the model at OpenRouter
	// (openrouter_upstream.go)
	body = openRouterUpstream(ctx, p, to, path, body)
	body = codexImagesFit(p, to, body)
	// every inline image fitted to the size the user set (image_shrink.go)
	body = imagesShrunk(p, to, body)
	body = withinImageCap(p, to, path, wire, body)
	// a Copilot account's sealed reasoning back on the tool turns it came
	// with (copilot_opaque.go)
	body = withCopilotOpaque(p, to, body)
	// DeepSeek's own API: inline images it holds for this key named by
	// file id, uploaded once (deepseek_files.go)
	body, byFile := s.withDeepSeekFiles(reqCtx, p, to, path, wire, body)
	if to == provider.Responses {
		// whatever the route, Claude's blocks never reach a Responses API
		body = withoutClaudeSeals(body)
	}
	if to == provider.Responses && !keepsAccessPrograms(p, in) {
		// Codex's Cyber program, relayed or built, goes to OpenAI alone
		// (#3172); before the user's own fields, which may name one
		body = withoutAccessPrograms(body)
	}
	if to == provider.Gemini && p.GeminiRelay() {
		// a relay's Gemini API is given the model the path names in the
		// body too: GMI's answered a body naming none "400 Missing model"
		// (provider/gemini_relay.go, #9764)
		if m := provider.GeminiPathModel(path); m != "" {
			body = withFields(body, map[string]any{"model": m})
		}
	} else if to == provider.Gemini && !p.FactoryGemini() {
		// the model is in a Gemini API's and Vertex AI's path
		// (upstreamPath), as Google's own SDK asks it; Factory's generate
		// route reads it from the body
		body = withoutFields(body, "model")
	}
	var betas []string
	if to == provider.Anthropic {
		body = s.bodyBetas(p, body)
		body = adaptiveThinking(body)
		body = withThinkingBudget(body)
		// display is Claude's: pi-ai (DeepSeek Harness) asks it of every
		// model that reasons, and Alibaba Cloud's Qwen turns it away
		body = withoutForeignDisplay(body)
		body = withoutForeignThinking(p, body)
		if deferredOutUpFront(p, to, body) {
			// Claude Code's deferred-tool blocks, for which Kimi's
			// Anthropic endpoint turns the whole request away with a 400
			// that names nothing to learn from (#2042) and Alibaba
			// Cloud's DashScope / Bailian Anthropic endpoints answer with
			// a generic 400 "Request body format invalid" (#7776).
			// DeepSeek's own
			// Anthropic endpoint now takes a tool_addition at no position
			// it can appear in (#5404, a 2026-11-05 check against
			// api.deepseek.com), so its blocks come out up front too,
			// not after a refusal taught it. OpenCode's
			// DeepSeek route hides the refusal behind a 422 "Endpoint
			// is unavailable."; other OpenCode models keep their blocks.
			body = withoutDeferredTools(body)
		}
		if declaresDeferred(p, to) {
			// a plugin's provider, unless its config hook says its
			// upstream loads them in place (#7350): Devin's plugin writes
			// the tools into its vendor's prompt, where the placeholder
			// was a tool to call and a tool_reference said nothing
			body = withToolsDeclared(body)
		}
		body = thinkingOffAsTaken(body, path)
		body = samplingAsTaken(body, path)
		asked := askedBetas(in)
		if topGet(body, "speed").String() == "fast" && provider.HostOf(p.Base(to)) == "api.anthropic.com" {
			asked = append(slices.Clone(asked), claudeFastBeta) // a group's member sent fast
		}
		// auto mode's review goes to Claude alone (automode.go)
		betas, body = s.serverReview(p, asked, body)
		if byFile {
			betas = dsBeta(betas)
		}
	}
	// the conversation ${sessionId} and ${threadId} stand for in the
	// user's own fields and headers for the provider (conversation.go);
	// its Subagent is the request's Claude Code subagent, for
	// ${subagentId} in an extra body value (yetone/magpie#2937)
	// the id derived from the conversation hashes its first user message,
	// screenshots and all (~3 ms of a request with three), so it is
	// derived only for a provider that sends it: Mistral's affinity, or a
	// header or extraBody value naming it. Elsewhere nothing reads it: an
	// empty Session expands nowhere (provider.SentHeaders)
	namedSession := sessionOf(in)
	conv := provider.Conversation{Session: namedSession, Subagent: subOf(in)}
	if conv.Session == "" && (isMistral(p) || p.NamesConversation(ctx)) {
		conv.Session = conversationID(in, body)
	}
	if p.AsksThread(ctx) {
		conv.Thread = threadOf(in, body)
	}
	ctx = provider.WithConversation(ctx, conv)
	// the agent's own headers the provider lists, which Sign passes on to
	// it alone (PassHeaders)
	ctx = provider.WithClientHeaders(ctx, p.ID, in)
	if !countsTokens(path) {
		// the user's own fields for the provider (#1604), last, so the
		// body is as it goes out when they fill in what it lacks, and
		// before it is signed
		extra := p.WithExtraBody(body, conv)
		if to == provider.Chat {
			extra = llamaCppTemplate(ctx, p, extra)
		}
		if to == provider.Anthropic && !bytes.Equal(extra, body) {
			extra = adaptiveThinking(extra)
		}
		// StepFun's step-5 asked for its reasoning where Chat clients
		// read it, unless the client or the user's fields chose (#8408)
		body = p.WithStepFunReasoningFormat(to, wire, extra)
		// an OpenAI reasoning model's sampling, which it takes at effort
		// none alone, left out where OpenAI's rules run
		// (reasoning_sampling.go, #6388, #7867)
		body = openAIReasoningSampling(p, to, wire, body, ownSampling(ctx))
		// Ark's Flex tier, which the provider is set to, where the body
		// names no tier of its own (ark_flex.go)
		body = withArkFlex(p, to, path, body)
		// at no level above the calling key's highest, whatever step
		// above, or the user's own fields, asked for more (key_levels.go)
		body = s.toppedForKey(ctx, p, to, wire, body)
	}
	if !countsTokens(path) {
		// the tier it goes at, the user's own fields in it (#1784), and a
		// Gemini's thinking level as it goes (#7400)
		noteWireTier(ctx, to, body)
		noteWireLevel(ctx, p, to, body)
	}
	whole := false
	if p.AsksWhole() && !countsTokens(path) {
		// a provider asked for its replies whole (stream_off.go), before
		// Vertex's path says whether Claude streams
		path, body, whole = askedWhole(to, path, body)
	}
	if to == provider.Anthropic && p.IsVertex() {
		// Claude at the project, as Anthropic's Vertex SDK asks it: the
		// model and whether it streams in the path, anthropic_version in
		// the body; last, as the body goes out, and every route to it
		// alike (relayed, built, counted)
		at, b, ok := provider.VertexClaudeRequest(path, body)
		if !ok {
			return nil, errors.New("a request to Claude on Vertex AI names no model")
		}
		path, body = at, b
	}
	base := p.Base(to)
	// Go's own free models too (provider.OpenCodeShaped), at Go
	if to == provider.Gemini || to == provider.Anthropic && p.IsVertex() {
		wire = topGet(body, "model").String()
	}
	zenFree := p.OpenCodeShaped(wire)
	if zenFree {
		// Zen's free tier answers at OpenCode 2's paths alone (zenfree.go)
		base = provider.OpenCodeFreeURL(base, to)
	}
	if mantleRoutes(p, to) {
		// Bedrock Mantle serves each model under /v1 or /openai/v1
		// (mantle.go)
		base = provider.MantleBase(base, wire, false)
	}
	// a Mistral Vibe key's completion said to be Vibe's, as Vibe sends it,
	// so it is billed to the Vibe month (mistral_vibe.go); after the user's
	// own fields, whose metadata it joins
	target := base + path
	// one of Zen's free models an OpenCode Go key lists is asked at Zen's
	// free tier, signed with the user's key, as OpenCode holding the key
	// asks it, never at Go, which doesn't serve it (opencode_go_zen.go)
	if zenFree && to != provider.Gemini && p.ZenFreeOnGo(wire) {
		if u := provider.ZenFreeOnGoURL(target, to); u != "" {
			target = u
		}
	}
	body = p.VibeAttributed(ctx, target, body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, nil)
	if err != nil {
		return nil, err
	}
	// the body goes once it is answered, not when a stream ends (#3383)
	payload.data = body
	sentBody := payload.set(req, p)
	plainSize := int(req.ContentLength)
	defer provider.LetGo(req)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if whole {
		req.Header.Set("Accept", "application/json")
	} else {
		// the agent's own, on a body relayed in its own API
		// (accept_as_sent.go, #8954)
		agentAccept(ctx, in, req.Header)
	}
	// the agent's own where the provider passes it on, else magpie's
	// (#1851); a signed-in account's signing, a client the vendor serves
	// (OpenCode's, Cline's, Kilo's) and the user's own header put theirs
	// on after
	ua := agentUA(ctx, in)
	// Orca's Codex as the Codex TUI, when the user asked for it; another
	// magpie is passed on Orca's own (passOnUA) and does as it is set
	req.Header.Set("User-Agent", userAgentFor(p, orcaUAAsTUI(ua)))
	if v := mistralAffinity(p, in, conv.Session); v != "" {
		req.Header.Set(mistralAffinityHeader, v)
	}
	if v := commandCodeSession(p, in, body, namedSession, conv.Session); v != "" {
		req.Header.Set(provider.CommandCodeSessionHeader, v)
	}
	if to == provider.Anthropic {
		req.Header.Set("anthropic-version", "2023-06-01")
		for _, h := range []string{"anthropic-version", "anthropic-beta"} {
			if v := in.Get(h); v != "" {
				req.Header.Set(h, v)
			}
		}
		if p.Account == nil && claudeCodeUA(ua) {
			// a relay that serves only Claude Code (#179: "only accessible
			// via the official Claude CLI") knows it by its own headers,
			// which go on as it sent them; its key to magpie never does.
			// Its User-Agent is the agent's (agentUA): from another
			// magpie, the one that magpie named, not magpie's own
			for k, vs := range in {
				if claudeCodeHeader(k) {
					req.Header[k] = slices.Clone(vs)
				}
			}
			req.Header.Set("User-Agent", ua)
		}
		if len(betas) > 0 {
			req.Header.Set("anthropic-beta", strings.Join(betas, ","))
		} else {
			req.Header.Del("anthropic-beta")
		}
	}
	if p.Account == nil && (to == provider.Responses || to == provider.Chat) && codexSentTurn(p, in) {
		// a relay that serves only Codex (Discord: "This account only
		// allows Codex official clients") knows it by its User-Agent,
		// originator and x-codex- headers, which go on as Codex sent them,
		// as they do when Codex talks to the relay itself; its key to
		// magpie never does. A test asked as Codex asks with them
		// (provider.TestAs)
		seen := http.Header{}
		lite := liteKept(p, to, true, wire)
		for k, vs := range in {
			if !lite && strings.EqualFold(k, liteHeader) {
				// the body left Lite (fromLite), so does its header
				continue
			}
			if codexClientHeader(k) {
				req.Header[k] = slices.Clone(vs)
				seen[k] = vs
			}
		}
		if ua != "" {
			// the agent's, as agentUA has it: from another magpie, the
			// one that magpie named, not magpie's own
			req.Header.Set("User-Agent", ua)
			seen.Set("User-Agent", ua)
		}
		if codexNamed(in) && in.Get("X-Openai-Subagent") == "" {
			// a turn of the conversation, not a call Codex makes for
			// itself (callKind), and the client_metadata of its body,
			// which a relay that serves Codex alone can ask for too
			var meta []byte
			if to == provider.Responses {
				if v, found, ok := topMember(body, "client_metadata"); found && ok {
					meta = v
				}
			}
			provider.SawClient(provider.ClientCodex, seen, meta)
		}
	}
	if p.IsRemoteMagpie() && codexTurnHeaders(in) {
		// to another magpie, what Codex says of the turn goes on as it
		// sent it (codexHeader), the session, window and turn metadata,
		// as it would had Codex asked that magpie itself: a Codex an app
		// runs under the app's own name (an ACP client's clientInfo, a
		// host's) is known there by them alone, and its Codex account
		// gets them (GokoShiki on Discord). Never a key or sign-in; the
		// Lite marker only where the body stays Lite
		lite := liteKept(p, to, codexSentTurn(p, in), wire)
		for k, vs := range in {
			if codexHeader(k) && (lite || !strings.EqualFold(k, liteHeader)) {
				req.Header[k] = slices.Clone(vs)
			}
		}
	}
	if p.Account == nil && biliProxied(req.URL.Path) {
		// a billion-context proxy put in front of the provider (#3052)
		// knows a cooperative plugin's session by its x-bili- headers,
		// which go on as the agent sent them: the plugin's name, the
		// conversation and the context window it serves. None of them is
		// a key. Only to a URL in bili's /bili/<upstream> form, the one
		// its README gives for a gateway: a vendor or a signed-in
		// account is never sent them.
		for k, vs := range in {
			if biliHeader(k) {
				req.Header[k] = slices.Clone(vs)
			}
		}
	}
	if provider.OpenCodeRequest(req) {
		if zenFree {
			// only what OpenCode 2.4.4 sends its gateway: an agent's own
			// headers (Claude Code's x-stainless-*, Codex's originator)
			// would mark the request as not OpenCode's (#3491)
			kept := http.Header{}
			for _, k := range []string{"Content-Type", "Anthropic-Version", "Anthropic-Beta"} {
				if v := req.Header.Values(k); len(v) > 0 {
					kept[k] = v
				}
			}
			req.Header = kept
		}
		// as OpenCode itself sends it, which Zen's free tier asks for,
		// with the conversation's own session, which Zen and Go route and
		// cache by and answer 400 without, from the folder the agent says
		// it works in; a subagent's as OpenCode sends a child session's
		session, parent := openCodeLineage(in, body)
		if dir := factsOf(to, body).dir; askerElsewhere(ctx) {
			provider.OpenCodeClientAt(req.Header, session, parent, provider.OpenCodePlace{Dir: dir})
		} else {
			provider.OpenCodeClient(req.Header, session, parent, openCodeDir(dir))
		}
		if v := in.Get("x-opencode-project"); v != "" {
			// OpenCode's own, asking through magpie
			req.Header.Set("x-opencode-project", v)
		}
	}
	if p.IsCline() {
		// as Cline's desktop app sends it: its free models are 403'd
		// ("only available via Cline product surfaces") without
		provider.ClineClient(req.Header)
	}
	if p.IsKilo() {
		// as the Kilo CLI sends it, signed out when the provider has no
		// key: the gateway serves its free models to anyone
		provider.KiloClient(req.Header, p.Key, conversationID(in, body))
	}
	if p.Account != nil && p.Account.Agent == "codex" {
		// what Codex says about the request goes on as codexUpstream
		// relays it — a subagent's kind, the turn's metadata, a turn on
		// Luna Reserve — the account signing it being the pool's
		for k, vs := range in {
			if codexHeader(k) {
				req.Header[k] = slices.Clone(vs)
			}
		}
		// and the Codex client that sent it by its own name, the app's
		// "Codex Desktop" not magpie's codex_cli_rs, as a turn relayed to
		// its own sign-in goes; signing keeps it unless another client is
		// set in Settings (provider.keepCodexClient, AdamLin on Discord)
		// Orca's Codex is the Codex TUI's when the user asked for it in
		// Orca's row (orcaAsTUI), so its name is kept the same way
		h := http.Header{"Originator": in.Values("originator"), "User-Agent": in.Values("User-Agent")}
		orcaAsTUI(h)
		if o, ua := h.Get("originator"), h.Get("User-Agent"); provider.CodexOwnClient(o, ua) {
			req.Header.Set("originator", o)
			req.Header.Set("User-Agent", ua)
		}
	}
	if p.Account != nil && p.Account.Agent == provider.ChatGPTAPIID && codexTurnHeaders(in) {
		// OpenAI's API gets none of Codex's headers but the two signing
		// names the conversation in: a subagent's thread is its own there
		// too, not its parent's (provider.sessionHeaders)
		for _, k := range []string{"Session-Id", "Thread-Id"} {
			if v := in.Get(k); v != "" {
				req.Header.Set(k, v)
			}
		}
	}
	if p.IsPlugin() {
		req.Header.Set(provider.ConversationHeader, conversationID(in, body))
		// the session and subagent the agent named, for a plugin that
		// keeps state per conversation (plugins#620)
		tellPluginSession(ctx, req.Header, in, body)
		tellWorkPlace(ctx, req.Header, to, body)
		// the agent it came from, here or through another magpie
		tellCaller(ctx, req.Header)
		req.Header.Del(provider.FallbackHeader)
	}
	if p.IsRemoteMagpie() {
		// as magpie, whatever a copy above put on (Claude Code's or
		// Codex's own, #179): the other magpie takes X-Magpie-* — the
		// agent, the computer, the hops that stop a loop, the cache
		// lifetime, the agent's User-Agent — only from a magpie's request
		// (magpieAsks; linkaww)
		req.Header.Set("User-Agent", magpieUA())
		passOnCaller(ctx, req)
		passOnUA(req, ua)
		if err := passOnHold(ctx, req, p); err != nil {
			return nil, err
		}
	}
	if err := p.Sign(ctx, req, to, sentBody); err != nil {
		if provider.SignedOut().Out(&p) {
			// it couldn't be signed for, and is marked signed out by
			// that: answered as its sign-in's refusal, for the next
			// member to be asked at once (signed_out.go)
			return signedOutReply(req, err.Error()), nil
		}
		return nil, err
	}
	// a request to Zen's free tier is signed as OpenCode signs it: with
	// the OpenCode account signed in to in magpie, else the user's key,
	// and what OpenCode's Console gives either (x-opencode-org-id)
	// (opencode_account.go, opencode_console.go)
	provider.OpenCodeFreeAuth(req)
	// the turn's routing goes on to the account that was given it, as
	// Codex's own client sends it (codex_turnstate.go)
	turnAcct, turnOf := codexTurnAccount(p, req.Header), ""
	if turnAcct != "" {
		turnOf = codexTurnOf(in, body)
	}
	if v := codexTurnStateOf(in, turnAcct, turnOf); v != "" {
		req.Header.Set("X-Codex-Turn-State", v)
	}
	// and the backend's load-balancer pin and Cloudflare cookies the
	// account's replies set, as Codex's jar sends them (codex_cookies.go)
	sendCodexCookies(req, turnAcct)
	if why, ok := provider.RevokedSignIn(p.Account, req); ok {
		return revokedReply(req, why), nil
	}
	if to == provider.Anthropic {
		s.fitUserBetas(p, req.Header)
	}
	sent := plainSize
	// to another magpie, against a body it kept before (remote_dict.go)
	dict, dsent := sendDict(p, req, sentBody)
	if dict != nil {
		sent = dsent
	}
	if p.Account != nil && p.Account.Agent == "codex" {
		// a turn goes zstd-compressed, as Codex's own client sends it;
		// sent plain, ChatGPT answered a 1.1 MB one 503 (ylorn on X)
		sent = provider.CodexCompressed(req, sentBody)
	}
	if provider.OpenCodeRequest(req) {
		// gzipped, as OpenCode 2.4.3 and later send their gateway every
		// body: a plain one under 2.4's User-Agent is no OpenCode's
		// (opencode_gzip.go; CorrectRoad on X)
		sent = provider.OpenCodeCompressed(req, sentBody)
	}
	transport := p.Transport(s.client)
	res, err := measuredSend(ctx, transport.Do, saidBody(p, req, sentBody), sent, plainSize)
	if dict != nil {
		dict.heard(res, err)
	}
	if err != nil {
		return res, err
	}
	res = providerReply(&p, req, res)
	// what a Codex account's reply says it has used, for its cap (#1295)
	heardCodexLimits(ctx, p, res)
	heardCodexTurnState(turnAcct, turnOf, res)
	heardCodexCookies(turnAcct, req, res)
	// and a Copilot account's sealed reasoning, kept by its tool calls
	heardCopilotOpaque(p, to, body, res)
	noteSignIn(ctx, p.Account, req, res)
	if whole {
		// the stream it was asked as, built from the whole reply
		res = streamedWhole(to, res)
	}
	// a vendor that repeats the key it was sent in its refusal: the key
	// masked before anything reads the refusal, so neither the agent (or
	// a key holder on another computer) told the vendor's words, nor the
	// usage log, nor a rest's saved words, holds it (#9733)
	return keyUnsaid(p, res), nil
}

// keyUnsaidMax is as much of a refusal as keyUnsaid reads to mask the key
// in: a refusal is a few KB; what is past this goes on as it came.
const keyUnsaidMax = 1 << 20

// keyUnsaid is res with the provider's key, wherever a refusal (a status
// of 400 or more) repeats it, as provider.Mask shows it.
func keyUnsaid(p provider.Provider, res *http.Response) *http.Response {
	if res == nil || res.Body == nil || res.StatusCode < 400 || p.Key == "" {
		return res
	}
	head, err := io.ReadAll(io.LimitReader(res.Body, keyUnsaidMax))
	masked := head
	if m := p.MaskError(string(head)); m != string(head) {
		masked = []byte(m)
	}
	rest := res.Body
	var tail io.Reader = rest
	if err != nil {
		tail = errReader{err}
	}
	res.Body = struct {
		io.Reader
		io.Closer
	}{io.MultiReader(bytes.NewReader(masked), tail), rest}
	if len(masked) != len(head) {
		res.ContentLength = -1
		if res.Header != nil {
			res.Header.Del("Content-Length")
		}
	}
	return res
}

// countsTokens is a path that only counts a request's tokens (Anthropic's
// count_tokens): no reply is asked, so a provider's extra body fields, for
// asking one, aren't sent there.
func countsTokens(path string) bool {
	return strings.Contains(path, "count_tokens")
}

// fromClaudeCode is a request Claude Code sent, by the User-Agent it gives
// (claude-cli/2.1.0 (external, cli)).
func fromClaudeCode(in http.Header) bool {
	return claudeCodeUA(in.Get("User-Agent"))
}

// claudeCodeUA is Claude Code's User-Agent.
func claudeCodeUA(ua string) bool {
	return strings.HasPrefix(ua, "claude-cli/")
}

// claudeCodeAsks is whether r is Claude Code's: by its User-Agent, or,
// from another magpie, by the agent's that magpie named (agentUA).
func claudeCodeAsks(r *http.Request) bool {
	return claudeCodeUA(agentUA(r.Context(), r.Header))
}

// claudeCodeHeader is one of the headers Claude Code tells itself by: its
// User-Agent, x-app, the anthropic- ones, its SDK's X-Stainless- ones and
// its x-claude-code- ones. Never the key it was given.
func claudeCodeHeader(k string) bool {
	k = strings.ToLower(k)
	if k == "user-agent" || k == "x-app" {
		return true
	}
	for _, p := range []string{"anthropic-", "x-stainless-", "x-claude-code-"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// fromCodex is a request Codex sent — its CLI, exec, the IDE extension,
// desktop app or an ACP adapter — by the User-Agent (codex_cli_rs/0.159.2
// (Mac OS 26.6.0; arm64) kitty, Codex Desktop/0.162.3 …) or the originator it gives
// (codex_cli_rs, codex_exec, codex_vscode, Codex Desktop, codexNames).
// VS Code's Agents window runs `codex app-server` under the name
// vscode_agent_host, which Codex sends as both: those are Codex's turns
// too, though they are counted under VS Code (agent.vscodeAgentHostUA).
// Without it one of Codex's own models asked there was answered 404
// "magpie knows no model" rather than going on Codex's sign-in
// (codexOwnOffMagpie; justruman on Discord).
func fromCodex(in http.Header) bool {
	return codexNamed(in) || hostedCodex(in)
}

// codexNamed is a request whose User-Agent or originator is one of Codex's
// own names, not an app's that runs it: only those are Codex's shape for
// a test asked as Codex (provider.SawClient).
func codexNamed(in http.Header) bool {
	return codexName(in.Get("User-Agent")) || codexName(in.Get("Originator"))
}

// codexName is whether v, a User-Agent or originator, begins with one of
// codexNames.
func codexName(v string) bool {
	v = strings.ToLower(strings.TrimSpace(v))
	return slices.ContainsFunc(codexNames, func(n string) bool { return strings.HasPrefix(v, n) })
}

// codexNames are the names, lower-cased, Codex's requests begin their
// User-Agent and originator with: its own (codex_cli_rs, codex_exec,
// codex-tui, Codex Desktop…), and the ACP adapters', whose default client
// name `codex app-server` takes for both (set_default_originator):
// Zed's acp-extension-codex, and the official
// @agentclientprotocol/codex-acp ("@agentclientprotocol/codex-acp/0.172.0
// (Mac OS 26.2.0; arm64) unknown (@agentclientprotocol/codex-acp;
// 2.12.1)"), whose turns went as no Codex's (GokoShiki on Discord).
var codexNames = []string{"codex", "acp-extension-codex", "@agentclientprotocol/codex-acp"}

// hostedCodex is a Codex an app runs under the app's own name and that
// name only Codex is run under: VS Code's agent host (its codexAgent.ts
// CLIENT_INFO). An app that runs Codex as its own engine under a name it
// uses for more than that (Lody) is not told apart this way.
func hostedCodex(in http.Header) bool {
	for _, v := range []string{in.Get("User-Agent"), in.Get("Originator")} {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "vscode_agent_host") {
			return true
		}
	}
	return false
}

// codexSentTurn says in is a Codex turn magpie keeps in Codex's own shape
// for p: one Codex itself sent (fromCodex), or a Codex turn an app ran
// under its own name (codexForHost) when p explicitly takes Codex's
// requests as sent (CodexAsSent, #10447: Orca's Codex).
func codexSentTurn(p provider.Provider, in http.Header) bool {
	return fromCodex(in) || p.CodexAsSent && codexForHost(in)
}

// codexAsSent says a Responses request goes to p as Codex sent it, its
// model name alone swapped: Codex's own, or a Codex turn an app ran under
// its own name (codexForHost: Orca, #10447), to a relay set codex=as-sent,
// which checks that a request is Codex's own (#1758).
func codexAsSent(p provider.Provider, in http.Header) bool {
	return p.CodexAsSent && p.Account == nil && codexSentTurn(p, in)
}

// codexClientHeader is one of the headers Codex tells itself by to an API
// it talks to with a key: its User-Agent and originator, the session and
// thread (session-id, thread-id), and what codexHeader lets through. Never
// the key it was given, nor its sign-in's attestation.
func codexClientHeader(k string) bool {
	switch strings.ToLower(k) {
	case "user-agent", "originator", "session-id", "thread-id":
		return true
	}
	return codexHeader(k)
}

// biliHeader is one of the headers a billion-context (bili) proxy put in
// front of the provider asks a cooperative plugin by: x-bili-plugin, its
// conversation and its context window, all x-bili- prefixed and none a key.
func biliHeader(k string) bool {
	return strings.HasPrefix(strings.ToLower(k), "x-bili-")
}

// biliProxied is whether a request's path goes through a billion-context
// proxy in its prefix form, http://host:8787/bili/<the upstream's URL>.
func biliProxied(path string) bool {
	return strings.HasPrefix(path, "/bili/")
}

// passthrough relays a request the provider understands as-is, with the
// model name swapped for the provider's own. The token counts the reply
// carries are read on the way past into u.
func (s *Server) passthrough(w http.ResponseWriter, r *http.Request, p provider.Provider, proto provider.Protocol, model string, body []byte, u *Usage) (status int, msg string) {
	if a := asSentFor(r.Context(), p, proto); a != nil {
		// a plugin that wants the agent's request as it came
		// (plugin_as_sent.go)
		return s.relayAsSent(w, r, p, proto, model, a, u)
	}
	// the headers the user gave the model, on p's requests for it
	r = r.WithContext(provider.WithModel(r.Context(), p.ID, model))
	// the reply limit the client named, read before the body is rewritten:
	// a reply cut at its length that said nothing is a void to fail at
	// once, unless it was asked for little (#2972)
	capped := 0
	if proto == provider.Chat || proto == provider.Anthropic {
		capped = int(topGet(body, "max_tokens").Int())
		if capped == 0 && proto == provider.Chat {
			capped = int(topGet(body, "max_completion_tokens").Int())
		}
	} else if proto == provider.Responses {
		capped = int(topGet(body, "max_output_tokens").Int())
	}
	// a relay's effort family goes as the id of the effort asked
	// (effort_variants.go); any other model as magpie knows it
	upstream := provider.UpstreamNameAsIn(modelIDsOf(r.Context()), p.ID, model, sentIDFor(r.Context(), p, model, sentEffortIf(p, model, proto, body)))
	// the other models the request names, for a key held to some, and for
	// those the user turned off (key_model_fields.go)
	body = heldBody(r, p, proto, upstream, body)
	var relModel func()
	cuts := passthroughCuts(p, proto, model, upstream)
	var sendModel string
	if (proto == provider.Chat || proto == provider.Responses) && p.Account == nil {
		sendModel = upstream
	} else if proto == provider.Anthropic && !anthropicModel.MatchString(model) && !provider.Reasonless(p.ID, model) &&
		!anthropicReplaysThinking(p.VendorHost(), model) && !anthropicReplaysThinking(p.VendorHost(), upstream) {
		body, relModel = rewriteModelAndThinkingOffHeldCut(body, upstream, cuts)
	} else {
		body, relModel = rewriteModelHeldCut(body, upstream, cuts)
	}
	if relModel != nil {
		defer relModel()
	}
	// the name it goes out as, for ${modelProvider} and ${modelName} in
	// the user's headers (modelparts.go)
	r = r.WithContext(withSentModel(r.Context(), p.ID, upstream))
	if proto == provider.Chat || proto == provider.Responses {
		body = withMistralCacheKey(p, r.Header, body)
	}
	if proto == provider.Responses {
		// Claude's blocks magpie gave a Responses client go back to Claude
		// alone; to this API the item is its summary, as before
		body = withoutClaudeSeals(body)
		// and Mistral's takes only the values its schema has room for
		// (mistral_responses.go)
		body = mistralResponsesFit(p, body)
	}
	// a Messages client that asked for one body, of a remote magpie:
	// asked streamed, so a proxy in front of it (a Cloudflare Tunnel's 524
	// at about 100s) sees the remote's keepalives while the model is
	// quiet, and the stream gathered into the body (gatherMessages, #8484).
	wholeMessages := proto == provider.Anthropic && p.IsRemoteMagpie() && !streamOf(body)
	if wholeMessages {
		body = withFields(body, map[string]any{"stream": true})
	}
	// a Gemini client that asked for one body: its request goes as the
	// streamed one does, and the stream every Gemini API is asked for
	// (upstreamPath) is gathered into the body (gatherGemini). Vertex AI
	// is asked for the one body.
	wholeGemini := proto == provider.Gemini && !p.IsVertex() && !streamOf(body)
	// a client that asked for one body, of an account that only streams:
	// asked streamed, the stream read here (gathered)
	var gather *gathered
	// a /responses/compact to an account is asked on /responses with
	// Codex's compaction_trigger, streamed, and gathered into the
	// response.compaction (responses_compact.go, #7285)
	byTrigger := proto == provider.Responses && unaryCompact(r) && compactsByTrigger(p)
	if gathers(p, proto, body) || byTrigger {
		gather = &gathered{h: http.Header{}, status: http.StatusOK, capped: int(topGet(body, "max_output_tokens").Int())}
		if byTrigger {
			gather.compact, gather.kept = true, compactKept(body)
			body = withCompactionTrigger(body)
		}
		body = withFields(body, map[string]any{"stream": true})
	}
	if proto == provider.Responses && codexAudioAccount(p) {
		// a sound in Chat's shape, in the shape Codex sends one
		// (codex_audio.go)
		body = codexAudio(body)
	}
	if !wholeMessages && !wholeGemini && gather == nil {
		// the reply the agent asked, so its own Accept goes with it
		// (accept_as_sent.go, #8954)
		r = r.WithContext(withAgentAccept(r.Context()))
	}
	searchFn := false      // Codex's tool search sent as a function
	searchInPlace := false // and as a function, what it found in additional_tools
	geminiWhole := false   // a Gemini client's generateContent
	usageUnasked := false  // a Chat client's stream it asked no usage of
	var toolSeen *heldIDs  // the call ids the client holds (tool_use_ids.go)
	var advisor advisorNames
	// a model that wants its reasoning text back (#388, #1104)
	must := proto == provider.Responses && !p.IsAzure() && (replaysReasoning(model, p.VendorHost()) || replaysReasoning(upstream, p.VendorHost()))
	// another Responses upstream outside the seal-readers, on no Codex
	// sign-in, that has refused neither the text nor the unsealed items,
	// is offered the text of the turns it wrote itself (#10761): what
	// magpie handed the client of one is a summary alone, which it reads
	// nothing of, silently
	offered := proto == provider.Responses && !must && !p.IsAzure() && replaysReasoningOffered(p.VendorHost()) &&
		(p.Account == nil || p.Account.Agent != "codex")
	replay := must || offered
	switch proto {
	case provider.Responses:
		if codexAsSent(p, r.Header) {
			// as Codex sent it, its model name alone swapped: a relay
			// that checks it is Codex's own turns away the shape fitted
			// for other backends (#1758)
			break
		}
		if p.RejectsTemperature(model) {
			// a model whose list refuses them (a plugin's temperature:
			// false, #2492), as the translation of one leaves them out
			body = withoutFields(body, "temperature", "top_p")
		}
		// Responses Lite's shape, its tools as an input item (#350) and its
		// reasoning context, goes only to OpenAI; anyone else is sent what
		// Codex sends a model that isn't Lite
		if !liteKept(p, proto, codexSentTurn(p, r.Header), upstream) {
			body = fromLite(body)
		}
		// only the ChatGPT backend runs Codex's tool search as Codex sends
		// it, and DeepSeek's own API for deepseek-flash (searchesAsSent).
		// Anyone else is sent it as a function, and one that takes an
		// additional_tools item the tools it found there, after its
		// result, so the tools and the earlier items keep the cached
		// prefix (tourweint on X)
		switch {
		case p.Account != nil && p.Account.Agent == "codex":
		case searchesAsSent(p, upstream):
		default:
			searchInPlace = loadsInPlace(p)
			body, searchFn = searchAsFunctionIn(body, searchInPlace)
		}
		body = forVendor(p, body, asksCompaction(r.Context()))
		// Ark takes web_search in the shape its docs give, and only the include
		// values it knows (search_ark.go)
		body = forArkSearch(p, body)
		if replay {
			// its reasoning goes back as text, never left out: DeepSeek
			// refuses a request without it (#1104); a step given magpie's
			// own placeholder is marked, so the turn after is matched
			// against its reply without it (#10684)
			var placed bool
			if body, placed = withReasoningText(body, must); placed {
				r = r.WithContext(withPlacedReasoning(r.Context()))
			}
		} else {
			if strings.HasSuffix(p.VendorHost(), "openai.com") || p.IsAzure() {
				// reasoning magpie gave Codex, an id with nothing sealed in
				// it, which they'd look up and not find (#1008), nor does an
				// upstream that has turned it away before (#1044)
				body = withoutBareReasoning(body)
			}
			if strings.HasSuffix(p.VendorHost(), "openai.com") || p.IsAzure() || p.Account != nil && p.Account.Agent == "codex" {
				// another vendor's reasoning with its text in it (a
				// routing group's DeepSeek turn), which OpenAI and the
				// ChatGPT backend take only empty, nor does an upstream
				// that has turned it away before (#1411)
				body = withoutReasoningText(body)
			}
		}
		if strings.HasSuffix(p.VendorHost(), "openai.com") || p.IsAzure() || p.Account != nil && p.Account.Agent == "codex" {
			// a citation another vendor's reply wrote without the
			// offsets OpenAI's schema wants (Volcengine Ark's
			// url_citation, #4921), which the ChatGPT backend
			// refuses the whole replay over, nor does an upstream
			// that has turned one away before
			body = withoutOffsetlessCitations(body)
		}
		// a call's id with the marks magpie put on it for another API's
		// turn taken off (call_id_marks.go)
		body = ownCallIDsOut(p, proto, body)
		// Relays enforce OpenAI's item ID prefixes too, including during
		// compaction. call_id stays unchanged so tool outputs remain paired.
		body = callItemIDs(body)
		// and an item id with a character OpenAI's don't have, another
		// vendor's (Muse Spark's "rs_…:rs_…"), to an upstream that checks
		// them (echo_ts)
		if validatesItemIDs(p) {
			body = plainItemIDs(boundCallIDs(body))
		}
		// xAI's API turns away a tool_choice with no tools beside it ("A
		// tool_choice was set on the request but no tools were specified"),
		// and Copilot's /responses, in front of it for Grok, with a bare
		// 400: Codex's compaction summary goes without its tools (#378).
		// Anywhere else it goes as asked, which a relay checking Codex's
		// shape wants (#292).
		if refusesLoneToolChoice(p) {
			body = withoutLoneToolChoice(body)
		}
		// Open Design's amr-link answers Codex's compaction summary, its
		// one request with no tools, 400 upstream_error: it is sent no
		// empty tools and no choice beside them (opendesign_tools.go)
		if openDesign(p) {
			body = withoutEmptyTools(body)
		}
	case provider.Chat:
		if p.RejectsTemperature(model) {
			// a model whose list refuses them (a plugin's temperature:
			// false, #2492): a translation leaves them out (build), so
			// does the relay of one the provider understands as it came
			body = withoutFields(body, "temperature", "top_p")
		}
		body = developerAsSystem(body, "messages")
		// a content of text parts, which a vendor's server that takes a
		// string alone turns the whole request away for (Atria on Discord)
		body = textPartsAsString(body)
		// images that a tool put in its result, which some backends take
		// there only as text and turn the request away for (#8457)
		body = toolImagesFollowToolMessages(body)
		// a turn the client cut off before it said anything, which
		// DeepSeek and Kimi turn every later request away for (#2599)
		body = silentAssistantsOut(body)
		// a call no tool message answers, or an answer to no call, which
		// Kimi and OpenAI turn the whole request away for: what a fork
		// at an earlier turn or a stopped reply leaves (Paidaixinbao on X)
		body = toolPairsOut(body)
		if mistral := p.VendorPreset() == "mistral" || p.VendorHost() == "api.mistral.ai"; !mistral && (chatWantsReasoning(buildHost(p), model) || chatWantsReasoning(buildHost(p), upstream)) {
			// a tool call the client kept no thinking for, which DeepSeek
			// turns the whole request away for (#1462), and which an
			// official Moonshot or Kimi host asks back the same way
			body = withReasoningOnToolTurns(body)
		}
		// a client that took the gateway for an Ollama server (its
		// /api/tags and /api/show are answered in Ollama's shape) sends
		// Ollama's per-request options beside its Chat fields: Hermes
		// Agent's {"num_ctx": …} from /api/show's context length. No Chat
		// API reads them, Ollama's own /v1 included (its
		// ChatCompletionRequest has no options), and a strict one turns
		// the whole request away: Gemini's OpenAI-compatible API over a
		// name it doesn't know (#3097), Mistral with 422 extra_forbidden
		// (lijiho96940561 on X). Their runner settings have no place
		// there, as the Ollama route's own body builder judges
		// (ollamaChatBody), so no upstream is sent them
		body = withoutOllamaOptions(body)
		compat := geminiCompat(p.VendorHost(), model)
		// Gemini's thought signatures, which came to the client in its
		// calls' ids, go back where Gemini wants them; another upstream
		// gets the calls' own ids (#687), and so does a Gemini-looking
		// route whose backend said it takes no google field (#7935)
		body = chatCallSignatures(body, compat, p.ID, true)
		// and the key of a Responses upstream's sealed reasoning, with what
		// is left of a signature magpie no longer has (call_id_marks.go)
		body = ownCallIDsOut(p, proto, body)
		if p.VendorPreset() == "mistral" || p.VendorHost() == "api.mistral.ai" {
			// an earlier turn's reasoning_content, which Mistral turns
			// away, as the thinking part it takes (#494)
			body = mistralThinking(body)
			body = mistralImageLimit(body)
			// and without the OpenAI fields its schema has no room for,
			// store first (CyberCaius on Discord, DeepSeek Harness)
			body = mistralChatFit(body)
		}
		if isKimi(p, proto) {
			// another vendor's reasoning_details (MiMo's, with a stream's
			// index in each entry), which Kimi turns away in any shape:
			// its thinking as the reasoning_content Kimi takes (#1765)
			body = reasoningDetailsAsContent(body)
		}
		if strings.HasSuffix(p.VendorHost(), "openai.com") || p.IsAzure() {
			// Qwen's switch and Kimi Code's (thinking: {type: …}), which
			// OpenAI turns away as arguments it doesn't know, and Azure
			// OpenAI as well
			body = withoutFields(body, "enable_thinking", "thinking")
		}
		if p.IsBedrock() || p.IsAzure() {
			// Azure's reasoning deployments (o4-mini, gpt-5) turn
			// max_tokens away as Bedrock's GPT models do
			body = asCompletionTokens(body)
		}
		if streamOf(body) {
			options := topGet(body, streamOptions)
			usageUnasked = !asksUsage(options) && !magpieAsks(r)
			body = askingUsage(body) // chat_usage_asked.go
		}
	case provider.Gemini:
		// the handler put stream in the body so serve can tell a
		// streamGenerateContent from a generateContent. droid's generate
		// body has no such field, and Factory ignores it.
		geminiWhole = !streamOf(body)
		body = withoutFields(body, "stream")
		// a signature another provider gave goes to none (ownSignatures)
		body = geminiBodySignatures(body, p.ID, true)
		// a call's id with the marks magpie put on it for another API's
		// turn taken off (call_id_marks.go)
		body = ownCallIDsOut(p, proto, body)
		if p.IsVertex() {
			// contents ending with the model's turn, which Vertex AI
			// turns away (#8872, prefill.go)
			body, _ = geminiUserLastBody(body)
		}
	case provider.Anthropic:
		// what the client holds, taken before the upstream gets its own
		// call ids back below, and those given back to it (tool_use_ids.go,
		// #4910)
		toolSeen = clientToolUseIDs(body)
		body = saltedCallIDsBack(body)
		// and the marks magpie put on a call's id for another API's turn
		// taken off: the key of a Responses upstream's sealed reasoning
		// made Claude Code's ids 69 characters long, and a relay checking
		// them at 64 turned the whole turn away (smithereens on Discord,
		// call_id_marks.go)
		body = ownCallIDsOut(p, proto, body)
		// a call no result answers, or a result answering no call, which
		// Anthropic turns the whole request away for, and every later
		// one of the conversation with it (tool_blocks_paired.go); a
		// call naming no function, and its answer, first
		// (nameless_calls.go, #7565)
		// the cards magpie showed the client, of searches and fetches no
		// upstream ran or was offered, and those cards sent back as the
		// client's own calls (search_fetch_card.go), first
		body = toolBlocksPaired(namelessBlocksOut(ownCardsOut(body)))
		// Drop client-replayed srvtoolu_ card pairs (e.g. Kelivo's search_web /
		// web_fetch) before sending to DeepSeek's Anthropic API: DeepSeek
		// rejects srvtoolu_ client ids with 400, and keeping renamed pairs
		// makes DeepSeek imitate those undeclared tools (search_deepseek.go)
		body = deepseekReplayedCardsOut(p, proto, body)
		body, advisor = advisorTools(r, body, p, upstream, modelIDsOf(r.Context()), keyAllows(r, p))
		if p.IsBedrock() {
			// Claude Code's metadata.user_id, a JSON string these days, is
			// not the plain id Bedrock checks it against (#176)
			body = withoutFields(body, "metadata")
		}
		if dropsBillingLine(p, proto, model, upstream) {
			// Claude Code's billing line, which changes every turn, to a
			// vendor's model: its prompt cache missed from the first
			// byte (#1600, billing_line.go)
			body = withoutBillingLine(body)
		}
		// a tool_use turn with no thinking, or Claude's redacted thinking (a
		// routing group's Claude turn), which DeepSeek turns the whole
		// request away for (#1611), and an unsigned one, which OpenRouter does
		replays := anthropicReplaysThinking(p.VendorHost(), model) || anthropicReplaysThinking(p.VendorHost(), upstream)
		body = thinkingAsRead(body, replays, signedThinkingWanted(p, upstream))
		if !anthropicModel.MatchString(model) && !provider.Reasonless(p.ID, model) {
			var relThink func()
			body, relThink = thinkingOffUnlessAskedHeld(body)
			if relThink != nil {
				defer relThink()
			}
			// Claude Code's auto mode classifier, on a vendor's model that
			// may think whatever it is told (#250); a Claude model's request
			// goes as it was sent, safeguards and all
			body = autoModeClassifierBody(model, body)
		}
		// a model whose list says it takes no sampling, as the Chat and
		// Responses relays leave it out
		body = withoutFixedSampling(p, model, body)
		if outputEffortAt(p.VendorHost(), model) {
			levels := p.Efforts(model)
			if len(levels) == 0 && p.VendorHost() == deepseekHost {
				levels = deepseekEfforts
			}
			body = withOutputEffort(body, levels)
		}

	}
	// the effort as the agent sent it, fitted to the model's levels: Qoder's
	// permission check asks "none", which Command Code turns away; and
	// reasoning off at a level the model turned away before (below), at its
	// lowest
	asked := bodyEffort(proto, body)
	// Codex's persistent, which it sends as the Responses API's
	// "disabled" (responsesEffort), fitted as one level whatever the word
	want := asked
	if strings.EqualFold(strings.TrimSpace(asked), "persistent") || proto == provider.Responses && responsesEffort(asked) == "persistent" {
		want = "persistent"
	}
	effort := fitFor(p, model, want)
	if effort == "persistent" {
		// in the API's own word, or the model's strongest where the API
		// has none (persistentOn)
		effort = persistentOn(p, model, proto)
	}
	if asked != "" && effort != asked {
		body = withBodyEffort(proto, body, effort)
		// A learned refusal refitted this relayed try too: log the level
		// that leaves, as a translated retry does (noteWireEffort).
		if at, _ := r.Context().Value(wireAtKey{}).(*wireAt); at != nil {
			at.effort, at.set = effort, true
		}
	}
	path := upstreamPath(p, proto, model, upstream)
	if proto == provider.Responses && unaryCompact(r) && !byTrigger {
		path += "/compact" // responses_compact.go
	}
	if proto == provider.Gemini && p.IsVertex() && geminiWhole {
		path = provider.VertexWholePath(upstream) // answered as one JSON body
	}
	if proto == provider.Anthropic && p.Account == nil && claudeCodeAsks(r) && r.URL.Query().Get("beta") == "true" {
		path += "?beta=true" // as Claude Code asks it
	}
	// a tool with a union at its parameters' root, to an upstream that
	// takes none (object_root.go, #1271)
	if foldsRoots(p, proto) {
		body, _ = objectRootsBody(proto, body)
	}
	// xAI's own API takes neither a sealed reasoning item's null content
	// nor a system turn in Messages (xai_body.go, #3392)
	body = xaiBody(p, proto, body)
	// DeepSeek's own Anthropic API runs web_search_20250305 as a plain search
	// without reading pages; swap in its own web tools when NativeFetch is on,
	// thinking is enabled, and the request has no client tools (search_deepseek.go)
	body, _ = withDeepSeekWebTools(r.Context(), p, proto, upstream, body)
	// a Gemini 3 or later on an Anthropic or Chat relay is asked a
	// thinking level, never a budget (gemini_level_body.go), and the log
	// says the level that went (noteWireLevel, #7400)
	body = geminiLevelBody(p, proto, model, body)
	// and a Gemini 4 on Gemini's own API a level for the budget its
	// client named, Antigravity CLI's -1 among them (gemini_budget_level.go,
	// #9964)
	body = geminiBudgetAsLevel(p, proto, model, upstream, body, false)
	noteRelayedGemini(r.Context(), proto, model)
	// a Grok subscription is given Codex's namespaced functions flat
	// (grokBody), and Zed's plugin likewise (ZedBody); a call to one goes
	// back under its namespace (#404). Any vendor asked as Codex sends it
	// has its namespaced calls read by Codex: one without the empty
	// encrypted_function_args list reads as sealed (#3183). OpenAI's own
	// API and a ChatGPT account answer the mark themselves, and their
	// replies go back as they came.
	var named map[string]nsTool
	if proto == provider.Responses && !sealsItsOwn(p) {
		named = namespacedIn(body)
	}
	// a call a relay's model made to a tool the client declared custom
	// (Pi's codemode, Codex's apply_patch), given back as a function call
	// by a relay that offered it as one, goes back as the custom tool's
	// call (customsIn)
	if proto == provider.Responses {
		named = customsIn(named, body)
	}
	// a ChatGPT account is given a declared tool whose name its backend
	// refuses under another; a call to it goes back by the agent's
	// (codex_names.go)
	var renamed map[string]string
	if proto == provider.Responses && accountAgent(p) == "codex" {
		renamed = codexRenamedIn(body)
	}
	// the new input alone, after the id the provider keeps the previous
	// response under, when it answered that one (prev_response.go)
	// and when not, the items it brought back without the ids that name
	// them where they were made, when that was another provider or key
	var delta bool
	var remote *remoteTurn
	if proto == provider.Responses {
		sentWhole := prevElsewhere(r, p, body, false)
		if body, delta = prevDelta(r, p, body); !delta {
			body = sentWhole
		}
		// and to another magpie, which Codex's store false would leave
		// sent whole each turn: asked to keep it, and sent the input after
		// the turn it kept last (remote_delta.go)
		if remote = remoteTurnFor(r, p, body); !delta && remote != nil {
			r = r.WithContext(withKeepTurn(r.Context()))
			body = remote.delta(body)
		}
	}
	res, err := s.forward(r.Context(), p, proto, model, path, upstreamBody{data: p.Prepare(body), model: sendModel}, r.Header)
	if err != nil {
		return writeForwardError(w, proto, p, err)
	}
	defer res.Body.Close()
	u.RequestID = requestID(res.Header)
	if res.StatusCode >= 400 {
		refusal := readRefusal(res)
		if remote != nil && remote.from != nil && res.StatusCode == http.StatusBadRequest && topGet(refusal.body, "error").Get("code").String() == "previous_response_not_found" {
			remoteTurns.forget(remote.from)
		}
		status, msg = refusal.pass(w, p, proto, proto, u)
		return status, msg
	}
	if proto == provider.Responses {
		if delta && remote == nil && res.StatusCode == http.StatusOK && prevRelay(p) {
			if id := topGet(body, "previous_response_id").String(); id != "" && !prevEchoed(res, id) {
				msg := nameOnce(p, "provider did not acknowledge previous_response_id")
				return writeError(w, proto, http.StatusBadGateway, msg), msg
			}
		}
		route := ""
		if prevKeptBy(p) && !storeOff(body) {
			route = prevRoute(p)
		}
		noteAnswered(r, route, prevRoute(p))
	}
	if (wholeMessages || wholeGemini) && res.StatusCode < 400 {
		// the stream a client that asked for one body was relayed
		// (wholeMessages, wholeGemini), gathered into that body: the
		// reply, or the error its stream ended with as the status a JSON
		// reply would have had, and from here on either is read as one
		// (gather_messages.go, gather_gemini.go)
		one := gatherMessages
		if wholeGemini {
			thoughts := topGet(body, "generationConfig").Get("thinkingConfig.includeThoughts").Bool()
			one = func(rd io.Reader) ([]byte, int, error) { return gatherGemini(rd, thoughts) }
		}
		gb, sse := eventStream(res)
		if !sse {
			res.Body = io.NopCloser(gb)
		} else {
			message, status, err := one(gb)
			if err != nil {
				msg := nameOnce(p, err.Error())
				if r.Context().Err() != nil {
					status = 499
				}
				return writeError(w, proto, status, msg), msg
			}
			res.StatusCode = status
			res.Status = strings.TrimSpace(strconv.Itoa(status) + " " + http.StatusText(status))
			res.ContentLength = int64(len(message))
			res.Header.Set("Content-Type", "application/json")
			res.Body = io.NopCloser(bytes.NewReader(message))
		}
	}
	if remote != nil && res.Header.Get(KeptTurnHeader) != "" {
		// the other magpie kept the turn: what it answered is kept here
		// once relayed, for the next turn's delta (remote_delta.go)
		var kept func()
		res.Body, kept = remote.tee(res.Body, res.Header.Get("Content-Type"))
		defer kept()
	}
	rd, sse := eventStream(res)
	client := w
	if gather != nil {
		w = gather
	}
	h := w.Header()
	for _, k := range []string{"Content-Type", "Request-Id", "X-Request-Id"} {
		if v := res.Header.Get(k); v != "" {
			h.Set(k, v)
		}
	}
	if sse {
		h.Set("Cache-Control", "no-cache")
		h.Set("X-Accel-Buffering", "no")
	}
	// a reply given whole is written once it has ended: whether all of it
	// came (wholeCut), and for Chat whether it was a void cut at its length
	// (#2972), is told at its end, and the error said in its place wants the
	// status too
	wholeHold := proto == provider.Chat && !sse
	if sse {
		w.WriteHeader(res.StatusCode)
	}
	f, _ := w.(http.Flusher)
	sniff := newSniffer(proto, res.Header.Get("Content-Type"))
	if sse && gather == nil && endsAtProbeCap(proto, capped, true) {
		sniff.probe = &probeTail{proto: proto}
	}
	defer func() { u.add(sniff.usage().advisedAs(advisor)) }()
	stages := make(relayStages, 0, 12)
	var full replyBody
	edit := func(t relayEdit) {
		if sse {
			stages = append(stages, t)
		} else {
			full.edits = append(full.edits, t.whole)
		}
	}
	var ends *unendedTidy
	if proto == provider.Responses && sse && !chatGPTAccount(p) {
		// Open items must be ended before the other stages see them.
		ends = &unendedTidy{}
		ends.empty = func() []byte {
			sniff.failed, sniff.u.ErrType, sniff.u.Stop = emptyCompleted, "server_error", "failed"
			tail := sniff.resp
			tail.model = model
			return streamFailureAt(provider.Responses, emptyCompleted, tail)
		}
		defer ends.buf.free()
		stages = append(stages, ends)
	}
	if proto == provider.Chat && sse {
		chat := &chatTidy{object: p.Account != nil && p.Account.Agent == "copilot", usageUnasked: usageUnasked}
		defer chat.buf.free()
		stages = append(stages, chat)
	}
	if named != nil || renamed != nil {
		ns := &nsTidy{named: named, back: renamed}
		defer ns.buf.free()
		edit(ns)
	}
	var wholeChat bool
	switch proto {
	case provider.Chat:
		ct := res.Header.Get("Content-Type")
		wholeChat = !sse && (strings.Contains(ct, "json") || ct == "" || strings.HasPrefix(ct, "text/plain"))
		if wholeChat {
			full.edits = append(full.edits, tidyWholeChat)
		}
	case provider.Responses:
		if searchFn && sse {
			search := &searchTidy{}
			defer search.buf.free()
			stages = append(stages, search)
		}

	}
	if proto == provider.Responses || proto == provider.Chat || proto == provider.Anthropic {
		args := &argTidy{proto: proto, stitched: glmFlash(model) || glmFlash(upstream), integers: true}
		if geminiNamed(model) || geminiNamed(upstream) {
			if tools := freeObjectPathsOf(body); len(tools) > 0 {
				// An alias can match both models. Remove stitched CR before
				// opening JSON objects (#4256), then normalize numbers inside.
				if args.stitched {
					cr := &argTidy{proto: proto, stitched: true}
					defer cr.buf.free()
					edit(cr)
					args.stitched = false
				}
				free := &freeTidy{proto: proto, tools: tools}
				defer free.buf.free()
				edit(free)
			}
		}
		if proto == provider.Responses {
			made := &reasoningTidy{}
			defer made.buf.free()
			edit(made)
		}
		defer args.buf.free()
		edit(args)
	}
	switch proto {
	case provider.Chat:
		if sse || wholeChat || geminiCompat(p.VendorHost(), model) {
			sign := &sigTidy{by: p.ID}
			defer sign.buf.free()
			edit(sign)
		}
	case provider.Anthropic:
		ids := &toolUseIDs{client: toolSeen}
		defer ids.buf.free()
		sigs := &sigFieldTidy{}
		defer sigs.buf.free()
		edit(ids)
		edit(sigs)
	case provider.Responses:
		if sse {
			ids := &idTidy{}
			defer ids.buf.free()
			stages = append(stages, ids)
		}
		phases := &phaseTidy{}
		defer phases.buf.free()
		edit(phases)
		if sse && !fromCodex(r.Header) && agentOf(r) != "codex" {
			enum := &responsesEnumTidy{}
			defer enum.buf.free()
			stages = append(stages, enum)
		}
	}

	if !sse {
		stages = append(stages, &full)
	}
	if proto == provider.Gemini && sse {
		sign := &sigTidy{by: p.ID, native: true}
		defer sign.buf.free()
		stages = append(stages, sign)
	}
	bufp := passBufs.Get()
	defer putPassBuf(bufp)
	buf := *bufp
	var rerr error
	// atLine says whether what the client has ends a line, so what is
	// appended below begins one of its own: appended after a line still
	// pending, an event's name lands inside that line's data, and the
	// client reads one event it can't parse where the protocol's error was
	// meant (TestPassthroughStreamCutMidLine)
	atLine := true
	// pending is the line the upstream has begun but not ended: a stream
	// read stops there on a failure, and what of it went out already is
	// data the client's SSE parser dies on — a half event's JSON doesn't
	// parse — so the error event appended after it is never reached
	// (#2580: a stream Z.ai reset mid-line reached pi as "malformed
	// server-sent event JSON"). Only lines that ended go out as they
	// come; the half line waits for its rest, unheld puts it out when
	// the reply ends whole, and dropHalf throws it away when the failure
	// is appended, for no client can read it and the error is what there
	// is left to say
	var pending []byte
	// a Chat stream's tail, from the read whose chunk says why the reply
	// ended while nothing has been said in it: whether that end is a void
	// to fail at once (#2972) is told when the stream is over, and the
	// end itself goes out only then. And a Chat reply asked whole, held
	// for the same verdict.
	var heldTail []byte
	holdTail := false
	var heldBody []byte
	// a message_start that counts no prompt tells the request's estimate
	// to a client that reads the prompt from it alone, Grok Build
	// (start_usage.go)
	fill := startFillFor(r, proto, sse && gather == nil, body)
	// the reply is copied from here on, and the body it was asked with is
	// read no more: a stream lasts minutes, and each kept a copy of its
	// conversation for all of it
	if relModel != nil {
		relModel()
	}
	write := func(b []byte) (int, error) {
		if wholeHold {
			// A whole Chat reply is delivered in one write by replyBody.
			if len(b) <= 8<<20 {
				heldBody = b
				return len(b), nil
			}
			wholeHold = false
			w.WriteHeader(res.StatusCode)
		}
		if !sse {
			if len(b) > 0 {
				atLine = b[len(b)-1] == '\n'
			}
			return w.Write(b)
		}
		if holdTail {
			heldTail = append(heldTail, b...)
			return len(b), nil
		}
		// the lines ended go on from b itself when nothing was pending,
		// and the half line after them moves to the front of pending's
		// array: pending[i+1:] left that array's front behind, so a long
		// reply's appends kept outgrowing it (~320 KB of one,
		// BenchmarkScratchLongStream). No writer keeps what it is given.
		src := b
		if len(pending) > 0 {
			pending = append(pending, b...)
			src = pending
		}
		i := lineEnded(src, len(b))
		if i < 0 {
			if len(pending) == 0 {
				pending = append(pending, b...)
			}
			return len(b), nil
		}
		lines := src[:i+1]
		if fill != nil {
			lines = fill.lines(lines)
		}
		_, err := w.Write(lines)
		pending = append(pending[:0], src[i+1:]...)
		atLine = true
		return len(b), err
	}
	// unheld puts out the half line a whole reply ended inside: it goes
	// as it came, as a stream the upstream itself ended short
	unheld := func() {
		if len(pending) > 0 {
			w.Write(pending)
			pending = nil
		}
	}
	// dropHalf throws the line still pending away, unless it is a whole
	// event's data the upstream stopped short of ending (its JSON parses,
	// or [DONE]): that one is no half event, and goes out as before, with
	// apart putting the blank line after it
	dropHalf := func() {
		if l := bytes.TrimSpace(pending); bytes.HasPrefix(l, []byte("data:")) {
			if d := bytes.TrimSpace(l[5:]); string(d) == "[DONE]" || json.Valid(d) {
				unheld()
				atLine = false
				return
			}
		}
		pending = pending[:0]
		atLine = true
	}
	// apart is what goes before an event magpie appends: a blank line,
	// after the line still pending if the upstream's last write stopped
	// inside one
	apart := func() []byte {
		if atLine {
			return []byte("\n")
		}
		return []byte("\n\n")
	}
	for {
		n, err := rd.Read(buf)
		if n > 0 && !sse {
			full.write(buf[:n])
		}
		if n > 0 && sse {
			sniff.write(buf[:n])
			if proto == provider.Chat && sse && gather == nil && sniff.u.Stop != "" && !sniff.tail.said() {
				// the reply's end is in this or a later read, and nothing
				// has been said in it: hold what follows for the void's
				// verdict (#2972). A reply that has said something is
				// never held: its cut is the truncation it always was.
				holdTail = true
			}
			if proto == provider.Chat && sse && gather == nil && sniff.ended && sniff.failed == "" && sniff.u.Stop == "" &&
				(sniff.tail.midCall() || sniff.tail.void() && (sniff.tail.usage || !saysItsEnd(p, proto, upstream))) {
				// [DONE] with nothing before it, not even a finish_reason,
				// or inside a call: held, for the empty reply's error
				// (chatTail.void), or the cut one's, to go in its place, not
				// after the end a client stops at
				holdTail = true
			}
			out := stages.write(buf[:n])
			if _, werr := write(out); werr != nil {
				return res.StatusCode, ""
			}
			if f != nil {
				f.Flush()
			}
			if sniff.failed != "" {
				break
			}
		}
		if err != nil {
			rerr = err
			break
		}
	}
	if !sse {
		if err := wholeCut(full.buf, rerr); err != nil && r.Context().Err() == nil {
			msg := cutMidReply(p.Name, err)
			return writeError(client, proto, 502, msg), msg
		}
		sniff.useWhole(full.buf)
		if !wholeHold {
			w.WriteHeader(res.StatusCode)
		}
	}
	if err := stages.flush(write); err != nil {
		return res.StatusCode, ""
	}
	if ends != nil && ends.listed+ends.cut > 0 {
		log.Printf("gateway: %s listed %d item(s) of a reply for %s only in its last event, given to the agent as events; %d call(s) there weren't whole and were left out", p.ID, ends.listed, model, ends.cut)
	}
	if sse {
		sniff.drain()
	} else {
		if proto == provider.Gemini && !sniff.over {
			noteGeminiSigners(sniff.buf, p.ID)
		}
		sniff.settleWhole()
	}
	if sniff.failedNamed != 0 {
		// the stream's error frame named its own status: the failure is
		// booked and rested as it (saidStatusHeader, #4855), while the
		// frame itself goes to the client as it came
		noteSaidStatus(w, sniff.failedNamed)
	}
	if gather != nil {
		// the gathered stream is read here, not by the client: it gets
		// every byte, a last line the upstream never ended included, as
		// readSSE reads an event that ends with the body
		unheld()
		cut := ""
		if rerr != nil && rerr != io.EOF {
			cut = cutMidReply(p.Name, rerr)
		}
		status, msg := gather.finish(client, p, sse, cut, sniff.failed)
		return status, msg
	}
	if sniff.probe != nil && !sniff.ended && sniff.failed == "" && sniff.u.Stop == "" &&
		(rerr == nil || rerr == io.EOF) && r.Context().Err() == nil {
		if tail := sniff.probe.end(sniff.resp.next, sniff.u); len(tail) > 0 {
			dropHalf()
			w.Write(append(apart(), tail...))
			if f != nil {
				f.Flush()
			}
			sniff.u.Stop = "length"
			return res.StatusCode, ""
		}
	}
	if proto == provider.Chat && sse && sniff.failed == "" && sniff.u.Stop == "" && sniff.tail.void() &&
		(sniff.tail.usage || !saysItsEnd(p, proto, upstream)) &&
		(rerr == nil || rerr == io.EOF) && r.Context().Err() == nil {
		// a 200 that ended, [DONE] or not, having carried nothing — no
		// text, no call, no reasoning, no finish_reason — is no reply: an
		// empty one, as a translated Chat reply is (28b8244d4). Relayed
		// as it came, dsh read it as "Stream ended without
		// finish_reason" (@yuushabu_buyinn on X, Copilot's
		// gemini-4-hydrogen). The held end is dropped and the error said
		// in its place, [DONE] after: held, the try fails for the next
		// candidate as an empty reply, resting nobody; let through, the
		// client is told why its reply ended. Read before the Gemini
		// fill-in below, which gave such a reply a "stop" for its usage.
		// Where a reply says its end (saysItsEnd), one that counted no
		// usage either was cut, not empty: Command Code's killed worker
		// ends after its role chunk, told below as a cut
		msg := emptyReplyFailed(p.Name, sniff.u)
		// the line left pending is a usage frame's or [DONE]: dropped too
		holdTail, heldTail, pending = false, nil, nil
		w.Write(append(apart(), streamFailure(provider.Chat, msg)...))
		w.Write([]byte("data: [DONE]\n\n"))
		if f != nil {
			f.Flush()
		}
		return res.StatusCode, msg
	}
	// a Chat stream of Gemini's OpenAI-compatible API is whole only with
	// its finish_reason, [DONE] or not (saysItsEnd), and nobody's is inside
	// a call (chatTail.midCall)
	unfinished := proto == provider.Chat && sniff.failed == "" && sniff.u.Stop == "" && (sniff.tail.midCall() || saysItsEnd(p, proto, upstream))
	if fin := sniff.tail.finish(); sse && unfinished && fin != "" && (rerr == nil || rerr == io.EOF) && r.Context().Err() == nil {
		// only the finish_reason was lost, after the generation was done
		// (chatTail): the client gets it, and the reply is whole. The
		// event the upstream began and never ended has no rest coming:
		// dropped when it is nothing a client can parse (dropHalf)
		dropHalf()
		w.Write(append(apart(), "data: "+string(finishChunk(fin))+"\n\n"...))
		if !sniff.ended {
			w.Write([]byte("data: [DONE]\n\n"))
		}
		if f != nil {
			f.Flush()
		}
		sniff.u.Stop, unfinished = fin, false
	}
	if sse && r.Context().Err() == nil && (!sniff.whole() || unfinished) {
		// the upstream died mid-reply, or ended it short of its last
		// event: say so in the stream rather than end it as if whole,
		// which a client reads as a reply cut off for no reason (#370:
		// dsh's "stream ended before message_stop", not retried). A Chat
		// stream may end without [DONE] and be whole, so only a read that
		// failed counts there, and one unfinished; a Gemini one ends on a
		// candidate's finishReason (#1644).
		var failed string
		switch {
		case rerr != nil && rerr != io.EOF:
			failed = cutMidReply(p.Name, rerr)
		case proto == provider.Anthropic || proto == provider.Responses || proto == provider.Gemini || unfinished:
			failed = p.Name + ": " + errEndedShort.Error()
		}
		if failed != "" {
			// what is appended begins after a blank line, as an event of
			// its own (TestPassthroughStreamEndsOnLineEnd); the half
			// event the upstream left is dropped (#2580): a client
			// reading it dies on its JSON before the error is reached
			dropHalf()
			tail := sniff.resp
			tail.model = cmp.Or(sniff.served, model)
			w.Write(append(apart(), streamFailureAt(proto, failed, tail)...))
			if proto == provider.Chat && rerr != nil && rerr != io.EOF {
				// a Chat stream the upstream severed ends on [DONE] too: a
				// client that reads to it stops there and says the error it
				// read, instead of waiting on a connection that only
				// closes (#3197). One that ended cleanly ends at the error,
				// as a cut reply is not to end as if whole
				// (TestGeminiCompatRelayEndedShort).
				w.Write([]byte("data: [DONE]\n\n"))
			}
			if f != nil {
				f.Flush()
			}
			return res.StatusCode, failed
		}
	}
	if holdTail {
		if cutVoid(sniff.u.Stop, !sniff.tail.said(), sniff.u.Output, capped) {
			msg := cutVoidFailed(p.Name, capped, 0)
			dropHalf()
			w.Write(append(apart(), streamFailure(provider.Chat, msg)...))
			w.Write([]byte("data: [DONE]\n\n"))
			if f != nil {
				f.Flush()
			}
			return res.StatusCode, msg
		}
		if chatThoughtEmpty(proto, sniff.tail.thought, sniff.tail.hasUsage, sniff.u.Stop) &&
			!sniff.tail.said() {
			// reasoned and counted usage, yet emitted no text or tool call and
			// stopped cleanly (#7446): drop the held end and say the empty
			// reply's error in its place, [DONE] after
			msg := emptyReplyFailed(p.Name, sniff.u)
			holdTail, heldTail = false, nil
			dropHalf()
			w.Write(append(apart(), streamFailure(provider.Chat, msg)...))
			w.Write([]byte("data: [DONE]\n\n"))
			if f != nil {
				f.Flush()
			}
			return res.StatusCode, msg
		}
		// not a void, or a short probe's answer: the end goes as it came
		holdTail = false
		if _, err := write(heldTail); err != nil {
			return res.StatusCode, ""
		}
		if f != nil {
			f.Flush()
		}
		heldTail = nil
	}
	if wholeHold {
		// the reply was held whole: its own words tell the verdict
		sniff.tail.see(heldBody)
		var v struct {
			Usage *cUsage `json:"usage"`
		}
		spent := 0
		if decodeReply(heldBody, &v); v.Usage != nil {
			spent = v.Usage.CompletionTokens
		}
		stop := upstreamStop(heldBody)
		if cutVoid(stop, !sniff.tail.said(), spent, capped) {
			msg := cutVoidFailed(p.Name, capped, 0)
			return writeError(w, proto, 502, msg), msg
		}
		if chatThoughtEmpty(proto, sniff.tail.thought, sniff.tail.hasUsage, stop) &&
			!sniff.tail.said() {
			eu := sniff.u
			if eu.Output == 0 {
				eu.Output = spent
			}
			msg := emptyReplyFailed(p.Name, eu)
			return writeError(w, proto, 502, msg), msg
		}
		w.WriteHeader(res.StatusCode)
		w.Write(heldBody)
		heldBody = nil
	}
	if sse {
		unheld()
	}
	return res.StatusCode, sniff.failed
}

// cutMidReply is what a stream whose read failed mid-reply is ended with:
// the connection lost, said in so many words. Go's own "unexpected EOF"
// (every stream on an HTTP/2 connection that dropped ends so) was taken by
// dsh's pi-ai for an error it doesn't retry, and the turn failed (#470).
func cutMidReply(name string, err error) string {
	return name + ": connection lost mid-reply (" + err.Error() + ")"
}

// wholeCut is what cut short b, a reply given as one body, read until err:
// nothing when err is the body's end, or when all of a JSON body was there
// before it, as a stream is over at its last word (replyRead).
func wholeCut(b []byte, err error) error {
	if err == nil || err == io.EOF || jsonCheck(b) {
		return nil
	}
	return err
}

// breakOff ends, as the vendor's was ended, a reply cut short with some of
// it at the client already, status and all: the connection is broken off,
// as httputil.ReverseProxy does it, since a handler that returns says the
// reply is whole.
func breakOff() { panic(http.ErrAbortHandler) }

func noteSaidStatus(w http.ResponseWriter, status int) {
	if h, ok := w.(*holdWriter); ok {
		h.note(namedStatusHeader, strconv.Itoa(status))

	}
}

// streamFailure is an error event ending a stream in proto, as each
// protocol's own server sends one mid-reply.
func streamFailure(proto provider.Protocol, msg string) []byte {
	return streamFailureAt(proto, msg, respTail{})
}

// streamFailureAt is streamFailure after what a Responses stream said of
// its response (tail). A response.failed is a whole Response, as OpenAI's
// own is: Grok Build reads it as async-openai's, which needs the
// response's id, created_at, model and output, and the event's
// sequence_number (one without created_at was "serialization error:
// missing field `created_at`", plugins#852). The response is the one the
// stream began, numbered after its last event.
func streamFailureAt(proto provider.Protocol, msg string, tail respTail) []byte {
	var name string
	var v map[string]any
	switch proto {
	case provider.Chat:
		v = map[string]any{"error": map[string]any{"message": msg, "type": "api_error"}}
	case provider.Responses:
		name = "response.failed"
		id := cmp.Or(tail.id, "resp_"+newID())
		created := tail.created
		if created <= 0 {
			created = time.Now().Unix()
		}
		v = map[string]any{"type": name, "sequence_number": tail.next, "response": map[string]any{
			"id": id, "object": "response", "created_at": created, "status": "failed",
			"model": tail.model, "output": []any{}, "parallel_tool_calls": true, "tool_choice": "auto", "tools": []any{},
			"error": map[string]any{"code": "server_error", "message": msg}}}
	case provider.Gemini:
		// Gemini's own mid-stream error, as geminiEncoder writes it: a
		// data line alone, Google's SDK reads no event names
		v = map[string]any{"error": map[string]any{"code": 502, "message": msg, "status": "UNAVAILABLE"}}
	default:
		name = "error"
		v = map[string]any{"type": name, "error": map[string]any{"type": "api_error", "message": msg}}
	}
	b, _ := json.Marshal(v)
	var out []byte
	if name != "" {
		out = append(out, "event: "+name+"\n"...)
	}
	out = append(out, "data: "...)
	out = append(out, b...)
	return append(out, "\n\n"...)
}

// eventStream reports whether a reply is server-sent events. The header
// says so for most vendors; where it doesn't, the body's first bytes
// decide, and the header is set right for whoever reads it. The ChatGPT
// backend sends no type at all, and a vendor's stream may come under
// another one (application/octet-stream, application/json): read as a
// whole reply, it reached the agent only at its end, its thinking all at
// once (uk.jent on Discord: MiniMax Code to Grok Build, "Thought for
// 0.0s"). A JSON or binary body never begins with a line of an event
// stream.
func eventStream(res *http.Response) (io.Reader, bool) {
	// an error the upstream wrote as a JSON line of its own goes on as
	// the data event it means (bareErrors): to a decoder, a sniffer and
	// a client the stream is relayed to alike
	if strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
		return bareErrors(res.Body), true
	}
	br := bufio.NewReaderSize(res.Body, 4<<10)
	head, _ := br.Peek(16)
	if eventsStart(bytes.TrimLeft(head, " \t\r\n")) {
		res.Header.Set("Content-Type", "text/event-stream")
		return bareErrors(br), true
	}
	return br, false
}

func modelProtocols(p provider.Provider, model string) []provider.Protocol {
	apis := p.APIs(model)
	var out []provider.Protocol
	for _, proto := range p.Speaks() {
		if apis == nil && !p.NamedOnlyOn(proto) || slices.Contains(apis, proto) {
			out = append(out, proto)
		}
	}
	if p.ResponsesFirst(model) || p.OnDeclaredResponses(model) {
		sort.SliceStable(out, func(i, j int) bool { return out[i] == provider.Responses && out[j] != provider.Responses })
	}
	if p.MessagesFirst(model) {
		sort.SliceStable(out, func(i, j int) bool { return out[i] == provider.Anthropic && out[j] != provider.Anthropic })
	}
	// a remote magpie's model is translated to the API that magpie asks it
	// on best, so it isn't translated there a second time
	if pr := p.RemotePrefers(model); pr != "" {
		sort.SliceStable(out, func(i, j int) bool { return out[i] == pr && out[j] != pr })
	}
	if p.IsPlugin() && len(apis) > 1 {
		// a plugin's model is translated to its own API, the first it
		// lists: the others its vendor serves it on (Open Design's) take a
		// client's request as it was sent, and are no default
		own := apis[0]
		sort.SliceStable(out, func(i, j int) bool { return out[i] == own && out[j] != own })
	}
	return out
}

func (s *Server) forwardTranslated(ctx context.Context, p provider.Provider, to provider.Protocol, req *Request, model string, in http.Header) (*http.Response, error) {
	// the headers the user gave the model, on p's requests for it
	ctx = provider.WithModel(ctx, p.ID, model)
	if req.ThinkOff && req.Effort != "none" && slices.Contains(p.Efforts(model), "none") {
		// the client turned reasoning off (Effort reads that as low), and
		// the model can stop thinking: asked for none (#899)
		r := *req
		r.Effort, req = "none", &r
	}
	if provider.Reasonless(p.ID, model) {
		// the user said it takes no reasoning ask: built with none, not
		// even reasoning turned off (yuexian7 on Discord)
		r := *req
		r.Effort, r.ThinkOff, r.Thinking, r.OutputEffort, req = "", false, false, "", &r
	}
	if req.Effort != "" {
		e := fitFor(p, model, req.Effort)
		if e == "minimal" && len(p.Efforts(model)) == 0 {
			// Gemini's own level, to a model not known to have it: low, as
			// a Chat or Responses client's minimal is read (effortOf)
			e = "low"
		}
		if e != req.Effort {
			r := *req
			r.Effort, req = e, &r
		}
	}
	// Gemini's signatures another provider gave go to none (ownSignatures)
	req = ownSignatures(req, p.ID)
	if p.IsVertex() && !provider.VertexPartner(model) && !provider.VertexClaude(model) {
		// Gemini's levels; a partner model on chat completions, and
		// Claude on Anthropic's Messages API, are sent their effort as
		// at any vendor of that API
		req = vertexEffort(req, p.Efforts(model))
	}
	modelIDs := modelIDsOf(ctx)
	web := req.WebSearch
	ownKey := ""
	if req.CacheKey == "" && ownCacheKey(p) {
		ownKey = cacheKeyOf(in, req)
	}
	// Anthropic's Messages are folded as they're built (objectSchema)
	if to != provider.Anthropic && foldsRoots(p, to) {
		req, _ = objectRootsReq(req)
	}
	// only a provider that searches by itself is asked to
	if want := web && searchesFor(p, to, model, req); want != req.WebSearch {
		r := *req
		r.WebSearch, req = want, &r
	}
	if ownKey != "" {
		// only Chat and Responses carry it
		want := ""
		if to == provider.Chat || to == provider.Responses {
			want = ownKey
		}
		if req.CacheKey != want {
			r := *req
			r.CacheKey, req = want, &r
		}
	}
	if want := to == provider.Responses && loadsInPlace(p); want != req.LoadedInPlace {
		r := *req
		r.LoadedInPlace, req = want, &r
	}
	// asked no level, where the model would think above the calling
	// key's highest (key_levels.go)
	req = s.keyLevelUnasked(ctx, req, p, model, to)
	if req.Effort == "persistent" && to != provider.Responses {
		// Codex's persistent, which only the Responses API can say
		// (buildResponses): the model's strongest elsewhere
		r := *req
		r.Effort, req = persistentOn(p, model, to), &r
	}
	if to == provider.Anthropic && p.IsBedrock() && req.Metadata != nil {
		// not the plain id Bedrock checks metadata.user_id against (#176)
		r := *req
		r.Metadata, req = nil, &r
	}
	if want := to == provider.Chat && geminiCompat(p.VendorHost(), model); want != req.GeminiCompat {
		r := *req
		r.GeminiCompat, req = want, &r
	}
	if req.GeminiCompat {
		// Gemini 3 turns away a thinking level the model hasn't
		// (gemini-3.8-flash has no minimal): reasoning off goes at the
		// least it has, and an effort at the nearest, of the levels
		// not turned away before
		levels := geminiLevels(p, model)
		if req.ThinkOff {
			if l := fitEffort("minimal", levels); l != req.OffLevel {
				r := *req
				r.OffLevel, req = l, &r
			}
		} else if e := fitEffort(req.Effort, levels); (slices.Contains(gemini4Levels, req.Effort) || req.Effort == "max") && e != req.Effort {
			r := *req
			r.Effort, req = e, &r
		}
	}
	// the tier the client asked for goes to a provider the user added
	// by its address as it was asked (Request.Tier), and to another
	// magpie, which offered it and serves it as its own Codex would be
	// (#1234), and to a provider plugin, on its Chat or Responses, when
	// it is one the plugin says the model is served at (#2514)
	own := p.Preset == "" && p.Account == nil || p.IsRemoteMagpie()
	if p.IsPlugin() {
		// fast mode in Claude's words (speed "fast", a fast pick from
		// an agent on its API) is the priority tier, or ultrafast for
		// a pick sent Ultrafast, on a plugin that says the model is
		// served at it (Lovest on Discord)
		tier := req.Tier
		if tier == "" && req.Fast {
			tier = "priority"
			if req.Ultrafast || isUltra(ctx) {
				tier = "ultrafast"
			}
		}
		own = tier != "" && (to == provider.Chat || to == provider.Responses) && slices.Contains(provider.PluginTiers(p, model), tier)
		if own && tier != req.Tier {
			r := *req
			r.Tier, req = tier, &r
		}
	}
	if p.IsRemoteMagpie() && req.Tier == "" && req.Fast && (to == provider.Chat || to == provider.Responses) {
		// fast mode in Claude's words (a fast pick from an agent on
		// its API, littlekk88 on Discord) is the tier another magpie
		// offers it at: priority, or ultrafast for a pick sent
		// Ultrafast. Its Chat or Responses reads
		// service_tier alone
		tiers := provider.RemoteTiers(p, model)
		tier := "priority"
		if req.Ultrafast || isUltra(ctx) {
			tier = "ultrafast"
		}
		if slices.Contains(tiers, tier) {
			r := *req
			r.Tier, req = tier, &r
		}
	}
	if !own && (to == provider.Chat || to == provider.Responses) && provider.FastOffered(p, model) {
		// a model the user said serves Fast (#8107), of a preset's
		// provider too: sent the priority tier as it was asked, or for
		// a pick or member sent fast, and no other
		own = req.Tier == "priority" || req.Tier == "" && isOwnFast(ctx) && !isUltra(ctx)
	}
	if own != req.OwnTier {
		r := *req
		r.OwnTier, req = own, &r
	}
	// a member or pick the user sent fast on a provider they added is
	// asked for priority (ultrafast, sent Ultrafast) on its OpenAI API whatever API the agent
	// spoke (#1615); one that turned the field away isn't (own is
	// false then)
	if req.OwnTier && req.Tier == "" && isOwnFast(ctx) && (to == provider.Chat || to == provider.Responses) {
		tier := "priority"
		if isUltra(ctx) {
			tier = "ultrafast" // a member sent Ultrafast there
		}
		r := *req
		r.Tier, req = tier, &r
	}
	// a pick sent Ultrafast from an agent on Claude's API, whose words
	// for it are speed "fast" (#1954): on the ChatGPT backend alone
	// (buildResponses)
	if req.Fast && !req.Ultrafast && isUltra(ctx) && to == provider.Responses {
		r := *req
		r.Ultrafast, req = true, &r
	}
	// Anthropic's API needs a reply limit: one the client didn't name
	// is the model's own, not a flat 16384 (#1792, askedOutput). So on
	// a vendor's Chat or Responses, which may read none as less than
	// the model gives (fillsOutput), unless it turned the one filled
	// in away before
	if req.MaxTokens <= 0 && fillsOutput(p, to) {
		n := askedOutput(p, model)
		if to != provider.Anthropic {
			// the window holds the prompt and the reply together
			n = ownOutput(p, model, estimate(req))
		}
		if n > 0 {
			r := *req
			r.MaxTokens, req = n, &r
		}
	}
	// a relay's effort family goes as the id of the effort the
	// request was built at (effort_variants.go)
	wire := provider.UpstreamNameAsIn(modelIDs, p.ID, model, sentIDFor(ctx, p, model, req.Effort))
	sent := req
	if dropsBillingLine(p, to, model, wire) && billingHeader.MatchString(req.System) {
		// Claude Code's billing line, which changes every turn, as the
		// first words of another API's prompt or a vendor's model's:
		// its prompt cache missed from the first byte (#1600,
		// billing_line.go)
		r := *req
		r.System, sent = withoutBillingHeader(r.System), &r
	}
	body, err := buildFor(p, to, sent, model)
	if err != nil {
		return nil, err
	}
	noteWireEffort(ctx, to, sent, model)
	if to == provider.Chat && (p.IsBedrock() || p.IsAzure()) {
		body = asCompletionTokens(body)
	}
	if to == provider.Chat && (p.VendorPreset() == "mistral" || p.VendorHost() == "api.mistral.ai") {
		// an earlier turn's reasoning, which the build replays in
		// reasoning_content for a model whose name says DeepSeek
		// wherever it is served (chatReplaysReasoning), and Mistral
		// turns that field away (#494): the thinking part it takes,
		// as the relayed route converts it. The Chat route alone had
		// it; every follow-up of a Codex tool loop was refused, 422
		// extra_forbidden (#4906)
		body = mistralThinking(body)
		body = mistralImageLimit(body)
		body = mistralChatFit(body)
	}
	if to == provider.Responses && !keepsLoneNone(p) {
		// the "none" buildResponses keeps for a request that turned
		// tools off with none declared goes to the Grok plugin alone,
		// which reads it before adding x_search and drops it before
		// Grok (0.1.18, #3110). Any other upstream was never sent it:
		// xAI turns it away (#378), and no other plugin's vendor has
		// been tried with it
		body = withoutLoneToolChoice(body)
	}
	if to == provider.Responses && validatesItemIDs(p) {
		// and the input items' ids go as an upstream that checks them
		// takes them, as a relayed one's do: the built request replays
		// upstream-minted ids, including Copilot's 420-character seals
		// (#4525, #5812), and another provider's call_ids can exceed
		// OpenAI's 64-character limit (#6941, IotXws97689 on X).
		// A call and its result are bounded alike only for known or
		// learned validators; other Responses upstreams may carry
		// opaque state in long call_ids, which must go back unchanged.
		body = plainItemIDs(boundCallIDs(body))
	}
	if to == provider.Chat && req.WebSearch && (p.IsRemoteMagpie() || chatPluginSearches(p)) {
		// the other magpie, or a chat plugin whose upstream searches, searches for it
		body = withFields(body, map[string]any{"web_search_options": map[string]any{}})
	}
	// xAI's own API takes neither a sealed reasoning item's null
	// content nor a system turn in Messages (xai_body.go, #3392) —
	// the built body as the relayed one
	body = xaiBody(p, to, body)
	// Drop client-replayed srvtoolu_ card pairs before sending to
	// DeepSeek's Anthropic API (search_deepseek.go)
	body = deepseekReplayedCardsOut(p, to, body)
	// DeepSeek's own Anthropic API web tools when NativeFetch is on
	// (search_deepseek.go), sharing the passthrough rule after thinking
	// adjustments; skip if the client scoped web_search by domain
	if !sent.WebSearchScoped {
		body, _ = withDeepSeekWebTools(ctx, p, to, wire, body)
	}
	// a Gemini 3 or later on an Anthropic or Chat relay is asked a
	// thinking level, never a budget (gemini_level_body.go)
	body = geminiLevelBody(p, to, model, body)
	// and a Gemini 4 on Gemini's own API — or a generationless model
	// that turned a budget away before (budgetRefused, #10778) — a
	// level for the budget built for it (gemini_budget_level.go, #9964)
	body = geminiBudgetAsLevel(p, to, model, wire, body, false)
	if to == provider.CodeAssist && p.Account != nil {
		// the envelope is named in there, where the id it carries is
		// known: on Antigravity that is the variant the effort picked,
		// not the model magpie knows. It is built from what goes
		// (sent), the billing line left out as for buildFor
		body, wire = codeAssistBody(p, sent, model)
	} else if wire != model {
		// the vendor's own name for the model goes in the model field
		// and nowhere else: everything above shaped the request from
		// the model magpie knows, which is what those decisions are
		// about
		body = rewriteModel(body, wire)
	}
	path := upstreamPath(p, to, model, wire)
	fctx := ctx
	if p.IsPlugin() && req.Effort != "" {
		// the effort picked, which a plugin's model with variants is
		// told in X-Magpie-Effort: the body says only what Gemini's
		// thinkingConfig can, and loses minimal and xhigh
		fctx = provider.WithEffort(ctx, req.Effort)
	}
	if p.IsPlugin() && to == provider.CodeAssist && !p.AsksWhole() && streamsGeminiArgs(sent, model) {
		// the client asked for its call arguments in pieces (#9072):
		// the plugin's fetch knows where its Gemini request goes, and
		// asks for them only of Vertex AI (gcp-ai's project endpoint)
		fctx = provider.WithStreamedArgs(fctx)
	}
	// the name it goes out as, for ${modelProvider} and ${modelName}
	// in the user's headers (modelparts.go)
	fctx = withSentModel(fctx, p.ID, wire)
	return s.forward(fctx, p, to, model, path, upstreamBody{data: p.Prepare(body)}, in)
}

const additionalToolsItem = "additional_tools"

// loadsInPlace is whether p's Responses API is sent a tool an Anthropic
// client's tool search loaded in an additional_tools item at the place it
// was loaded (#2660): OpenAI's own API with a key, whose tool search guide
// documents the item and that its tools load at the end of the context
// so the cached prefix is kept, and a ChatGPT (Codex) account:
// the ChatGPT backend takes the item where it was loaded, the model calls
// the tools in it, and the cached prefix is kept (#4738: 7680 tokens read
// from cache on each load where it read none with the tools moved up).
// Nothing else is: xAI's Responses API answers
// 422 "unknown item type" (#350), and a relay, another vendor's sign-in
// or a plugin's vendor hasn't been tried.
func loadsInPlace(p provider.Provider) bool {
	if p.Account != nil {
		return p.Account.Agent == "codex"
	}
	h := p.VendorHost()
	return !p.IsPlugin() && !p.IsAzure() && (h == "api.openai.com" || strings.HasSuffix(h, ".api.openai.com"))
}

const cacheKeyField = "prompt_cache_key"

// ownCacheKey says a request translated for p goes with a prompt cache
// key for its conversation when the client sent none (an Anthropic
// client's never has one): OpenAI's API routes a conversation by it to
// where its prompt is cached, and a relay in front of it can refuse a
// request without it ("prompt_cache_key is required", CyberCaius's
// AnyRouter on Discord). Only OpenAI's own API with a key, Mistral's
// (its prompt_cache_key keeps a conversation on the server that holds its
// cache; daoche_wuzui on X), and a provider
// the user added by its address, which may be such a relay: a vendor's
// preset, a signed-in account (the ChatGPT backend gets its own, as Codex
// CLI sends it), a plugin, Bedrock and Vertex are sent nothing they didn't
// get before, nor is a provider whose extraBody names the field: the
// user's value is the one sent.
func ownCacheKey(p provider.Provider) bool {
	if p.Account != nil || p.IsPlugin() || p.IsBedrock() || p.IsVertex() {
		return false
	}
	if _, ok := p.ExtraBody[cacheKeyField]; ok {
		return false // the user's own extraBody key (#1604) is theirs to fill
	}
	if _, ok := p.ExtraBody["!"+cacheKeyField]; ok {
		return false
	}
	if p.AddedByAddress() || isMistral(p) {
		return true
	}
	h := p.VendorHost()
	return h == "api.openai.com" || strings.HasSuffix(h, ".api.openai.com")
}

func isMistral(p provider.Provider) bool {
	return p.Preset == "mistral" || p.Host() == "api.mistral.ai"
}

// mistralAffinityHeader is the header Mistral routes a conversation's
// requests by, to the server that holds its KV cache. Mistral's own Vibe
// sends it every turn (its CHANGELOG: "KV cache warming via x-affinity";
// vibe/_runtime_config.py request_headers), and pi-ai's
// buildMistralHeaders sets it from the session id unless the model's or
// the call's headers name one (daoche_wuzui on X).
const mistralAffinityHeader = "x-affinity"

// mistralAffinity is the x-affinity a request to Mistral's API goes with:
// the client's own, as it sent it, else a hash of its session or
// conversation, never the id itself, the same for every turn of it. Empty
// for any other vendor, and for a request with no conversation to name.
// The user's own headers for the provider are put on after it.
func mistralAffinity(p provider.Provider, in http.Header, session string) string {
	if !isMistral(p) || p.Account != nil || p.IsPlugin() {
		return ""
	}
	if v := strings.TrimSpace(in.Get(mistralAffinityHeader)); v != "" {
		return v[:min(len(v), 128)]
	}
	if session == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("mistral-affinity\x00" + session))
	return hex.EncodeToString(sum[:16])
}

// withMistralCacheKey gives a Chat or Responses body bound for Mistral the
// prompt_cache_key Mistral routes a conversation by to where its prompt is
// cached (daoche_wuzui on X: poor cache hits). The key is a hash of the
// session or conversation, never the id itself, and a key the client sent,
// or the user's extraBody, is the one kept. A body with no conversation to
// name gets none.
func withMistralCacheKey(p provider.Provider, in http.Header, body []byte) []byte {
	if !isMistral(p) || !ownCacheKey(p) || topGet(body, cacheKeyField).Exists() {
		return body
	}
	id := cmp.Or(sessionOf(in), conversationID(in, body))
	if id == "" {
		return body
	}
	sum := sha256.Sum256([]byte("mistral\x00" + id))
	// written in ahead of the first member, so the client's own bytes
	// (and the order its messages were sent in, for the cache) stay as sent
	i := bytes.IndexByte(body, '{')
	if i < 0 || len(bytes.TrimSpace(body[:i])) > 0 {
		return body
	}
	rest := bytes.TrimLeft(body[i+1:], " \t\r\n")
	sep := ","
	if len(rest) == 0 || rest[0] == '}' {
		sep = ""
	}
	out := make([]byte, 0, len(body)+96)
	out = append(out, body[:i+1]...)
	out = append(out, `"`+cacheKeyField+`":"`+hex.EncodeToString(sum[:])+`"`+sep...)
	return append(out, body[i+1:]...)
}

// cacheKeyOf is the prompt cache key of the conversation req is a turn
// of: the session the client names (sessionOf), else its first user
// message, which every later turn repeats, hashed into a UUID's shape, so
// it is the same for every turn and names nothing of the client, the
// user or magpie.
func cacheKeyOf(in http.Header, req *Request) string {
	h := sha256.New()
	if v := sessionOf(in); v != "" {
		io.WriteString(h, "session\x00"+v)
	} else {
		io.WriteString(h, "first\x00")
		for _, m := range req.Messages {
			if m.Role != "user" {
				continue
			}
			for _, pt := range m.Parts {
				fmt.Fprintf(h, "%v\x00%s\x00%s\x00%s\x00%s\x00", pt.Kind, pt.Text, pt.MediaType, pt.Data, pt.URL)
			}
			break
		}
	}
	x := hex.EncodeToString(h.Sum(nil)[:16])
	return x[:8] + "-" + x[8:12] + "-" + x[12:16] + "-" + x[16:20] + "-" + x[20:]
}

const tierField = "service_tier"

// cacheControlField is the mark a Messages client of Anthropic's puts on a
// block of its own.
var cacheControlField = []byte("cache_control")

// parseTranslated parses the request a translation rebuilds. An Anthropic
// request to an Anthropic-speaking upstream that carries cache_control of
// its own is read with its marks (#4571), so the rebuild can keep them
// where the client put them: a turn whose history only grew then reads
// the turn before at the boundary the client marked, instead of writing
// the whole history again. A set that fails the checks any Messages
// request must pass goes the default way, its marks dropped as before,
// not refused with a 400 the old translation never gave (#3835). Every
// other request is one bytes.Contains away from this, a scan next to the
// parse of the same body.
func parseTranslated(p provider.Provider, from, to provider.Protocol, body []byte, advised bool) (*Request, error) {
	keepServer := from == provider.Anthropic && isDeepSeekOwnAnthropic(p, to)
	if keepServer {
		body = deepseekReplayedCardsOut(p, to, body)
		if hasDeferredTools(body) {
			body = withoutDeferredTools(body)
		}
	}
	// a Messages request rebuilt for a Messages upstream keeps what the IR
	// has no words for (Claude Code's deferred tools, its system's blocks),
	// as the relayed request does (Request.asSent, #9906); a request for
	// any other API is flattened as before. DeepSeek's own API had its
	// deferred tools taken out above, and is built as before.
	asSent := from == provider.Anthropic && to == provider.Anthropic && !keepServer
	if from == provider.Anthropic && to == provider.Anthropic && bodyHasBytes(body, cacheControlField) {
		if req, err := readAnthropicOpts(body, true, false, advised, keepServer, asSent); err == nil {
			return afterParse(from, body, req)
		}
	}
	if (advised || keepServer || asSent) && from == provider.Anthropic {
		req, err := readAnthropicOpts(body, false, false, advised, keepServer, asSent)
		if err != nil {
			return nil, err
		}
		return afterParse(from, body, req)
	}
	return parseRequest(from, body, false, to == provider.Responses)
}

// translate serves a client API the provider lacks by speaking another
// one to it. The provider is always streamed; the client gets whichever
// it asked for.
func (s *Server) translate(w http.ResponseWriter, r *http.Request, p provider.Provider, from, to provider.Protocol, model string, body []byte, u *Usage) (int, string) {
	// These clients cannot return a Responses reasoning item with a text answer.
	if from == provider.Chat || from == provider.Anthropic || from == provider.Gemini {
		r = r.WithContext(context.WithValue(r.Context(), translatedSocketInputKey{}, true))
	}
	r = r.WithContext(context.WithValue(r.Context(), rebuiltSocketInputKey{}, true))
	if from == provider.Responses && hasUnportableCurrentImage(body) {
		msg := "input_image without image_url cannot be translated; send an image_url or use a native Responses route"
		return writeError(w, from, 400, msg), msg
	}
	// Claude Code's advisor, run by magpie for a model whose upstream
	// can't (advisor_serve.go)
	advised := advisedHere(r, p, from, to, model, body, modelIDsOf(r.Context()))
	request, err := parseTranslated(p, from, to, body, advised)
	if err != nil {
		return writeError(w, from, 400, err.Error()), err.Error()
	}
	if request.Advisor != "" {
		request.Advisor = advisorNamed(r, request.Advisor)
	}
	upstream := provider.UpstreamNameIn(modelIDsOf(r.Context()), p.ID, model)
	if request.WebSearch {
		usable := modelProtocols(p, model)
		if p.NativeFetch && slices.Contains(usable, provider.Anthropic) && deepseekWebToolsModel(p, provider.Anthropic, upstream) {
			if from == provider.Responses && to == provider.Responses {
				request, err = parseTranslated(p, from, provider.Anthropic, body, advised)
				if err != nil {
					return writeError(w, from, 400, err.Error()), err.Error()
				}
			}
			to = provider.Anthropic
		} else {
			for _, t := range usable {
				if searchesFor(p, t, model, request) {
					if from == provider.Responses && (to == provider.Responses) != (t == provider.Responses) {
						request, err = parseTranslated(p, from, t, body, advised)
						if err != nil {
							return writeError(w, from, 400, err.Error()), err.Error()
						}
					}
					to = t
					break
				}
			}
		}
	}
	// a glm-5.3-flash* replica's CR stitched into a call's arguments
	// (tool_args_cr.go, #4256)
	request.CR = glmServed(modelIDsOf(r.Context()), p, model)
	// a Gemini model's objects of any fields, sent as JSON text, read
	// back in its calls (gemini_free_objects.go, #7363)
	if geminiServed(modelIDsOf(r.Context()), p, model) {
		request.Free = freeObjectPaths(request.Tools)
	}
	// Grok's reasoning, carried in its calls' ids (reasoning_carry.go)
	askSealedReasoning(p, from, request)
	// a model's 2500.0 in a call's arguments, which Codex turns away, is
	// rewritten at the encoder and at render (grok_integral.go, #1431,
	// #3152)
	if from == provider.Anthropic {
		// Claude Code's auto mode classifier, on a model that reasons
		// whatever it is told (#250)
		fitAutoModeClassifier(p, model, request)
	}
	var zen *zenReply
	if p.OpenCodeShaped(model) {
		zen = &zenReply{z: zenFreeTools(request)}
		zenPrompt(request, p, model, askerElsewhere(r.Context()))
		request.openCodeOut = p.OpenCodeOutput(model)
	}
	if request.Advisor != "" {
		ask := s.askTranslated(p, to, model, r.Header)
		if zen != nil {
			ask = zenRound(zen.z, ask)
		}
		return s.advisorReply(w, r, from, to, p, request, u, ask)
	}
	if msg := unportableVideo(to, request); msg != "" {
		// told, not left out for the model to answer the words alone (#6135)
		return writeError(w, from, 400, msg), msg
	}
	stream := request.Stream
	request.Stream = true
	if stream {
		return s.streamTranslated(w, r, p, from, to, request, model, zen, u)
	}
	// asked whole of a provider the user added, as the client asked
	// (wholeAsAsked), unless its backend turned that away for the model
	whole := zen == nil && wholeAsAsked(p, to)
	asked := p
	if whole {
		asked.StreamOff = true
	}
	res, err := s.forwardTranslated(r.Context(), asked, to, request, model, r.Header)
	if err != nil {
		return writeForwardError(w, from, p, err)
	}
	defer res.Body.Close()
	u.RequestID = requestID(res.Header)
	if to == provider.Gemini || to == provider.CodeAssist {
		request.Free = nil
	}
	if res.StatusCode >= 400 {
		return passError(w, p, from, to, res, u)
	}
	dec := carryReasoning(decoderFor(p, to, request), from, to)
	rd, sse := eventStream(res)
	if !sse {
		// the provider ignored stream:true; read the whole reply as one
		// event stream would be wrong, so give up cleanly
		b, _ := io.ReadAll(io.LimitReader(rd, 1<<20))
		msg := p.Name + " " + didNotStream + ": " + provider.APIError(b, "unexpected reply")
		return writeError(w, from, 502, msg), msg
	}
	// a Gemini reply that says nothing is a failure, not a turn's end
	// (#667)
	empty := emptyFails(to)
	var col collector
	reply := newReplyRead(p, to, model, request.MaxTokens, dec, zenSee(zen, col.add), u)
	err = readSSE(rd, func(_, data string) error {
		if err := reply.event(data); err != nil {
			return err
		}
		if col.err != "" {
			return errStreamCut // the failure is in hand
		}
		return nil
	})
	err = reply.over(r.Context(), err)
	// what it counted is spent, whatever becomes of the reply
	u.add(col.res.Usage)
	u.add(Usage{Served: col.res.Model})
	if err != nil {
		// a partial answer is not an answer
		msg := nameOnce(p, err.Error())
		return writeError(w, from, 502, msg), msg
	}
	if col.err != "" {
		col.err = streamRefusal(p, cmp.Or(topGet(col.errSaid, "error").Get("code").String(), col.errCode, col.errVendor), col.err)
	}
	if col.err != "" {
		said := col.err
		if col.errType != "" {
			u.ErrType = col.errType
		}
		if code := topGet(col.errSaid, "error").Get("code").String(); code != "" {
			e, _ := json.Marshal(map[string]string{"code": code, "message": col.err})
			if note, ok := policyRefusal(e); ok {
				// Anthropic's error shape loses the policy code (#3274).
				w.Header().Set(refusedHeader, note)
			}
		}
		// a request the vendor refused in its stream is answered as
		// refused, with its code (magpie-releases#18); anything else is
		// the vendor failing, with the status its words would have come
		// with: a minute limit in a 200 stream is a 429, not a 502
		resetsOn(w, col.errResets)
		told := col.errSaid
		if col.errVendor != "" && !topGet(told, "error").Get("code").Exists() {
			// the vendor's own code for a failure of no request's fault,
			// as the same reply relayed says it (#9421)
			told, _ = json.Marshal(map[string]any{"error": map[string]string{"code": col.errVendor}})
		}
		return writeVendorError(w, from, cmp.Or(col.errStatus, streamStatus(said)), nameOnce(p, said), told), said
	}
	// a Chat reply that said nothing and never gave a finish_reason — or only
	// reasoned with counted usage and stopped cleanly (#7446) — is empty too,
	// as streamTranslated has it (28b8244d4)
	if (empty || repliesCounted(to) && uncounted(col.res.Usage) || cutVoidAt(to) && col.res.Stop == "" || chatThoughtEmpty(to, reply.tail.thought, reply.tail.hasUsage, col.res.Stop)) && !saidAnything(col.res.Parts) && answersNothing(col.res.Stop) {
		msg := emptyReplyFailed(p.Name, col.res.Usage)
		return writeError(w, from, 502, msg), msg
	}
	if cutVoidAt(to) &&
		cutVoid(col.res.Stop, !saidAnything(col.res.Parts), col.res.Usage.Output, request.MaxTokens) {
		msg := cutVoidFailed(p.Name, request.MaxTokens, 0)
		return writeError(w, from, 502, msg), msg
	}
	if zen != nil {
		zen.end(col.add)
	}
	res2 := col.finish()
	res2.Usage.searches = max(res2.Usage.searches, u.searches)
	request.toldTo(r, p)
	out := renderUsage(from, res2, request, u)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(200)
	w.Write(out)
	return 200, ""
}

// emptyReply is what a reply that says nothing fails with.
const emptyReply = "an empty reply (the model answered nothing; try again)"

// emptyReplyFailed is what p's reply that said nothing fails with: the
// empty reply's error, and, when its usage counted output tokens, how
// many, of them how many reasoning. Copilot's gemini-4-hydrogen ended a
// reply with no text, call or finish_reason having counted 2351 reasoning
// tokens of its 2359, six times running for one conversation
// (yuushabu_buyinn on X), and "try again" alone said nothing of that. The
// words are only what the usage counted: what to do when trying again
// ends the same way is said as a choice, not as the cause.
func emptyReplyFailed(name string, u Usage) string {
	msg := name + ": " + emptyReply
	switch {
	case u.Reasoning > 0 && u.Output >= u.Reasoning:
		msg += fmt.Sprintf(" — the model reasoned for %d of the %d output tokens it counted, and its reply carried no text or tool call", u.Reasoning, u.Output)
	case u.Reasoning > 0:
		msg += fmt.Sprintf(" — the model counted %d reasoning tokens, and its reply carried no text or tool call", u.Reasoning)
	case u.Output > 0:
		msg += fmt.Sprintf(" — the model counted %d output tokens, and its reply carried no text or tool call", u.Output)
	default:
		return msg
	}
	return msg + "; if trying again ends the same way, switch to another model or compact the conversation"
}

// emptyFails tells whether a reply in proto that says nothing is a
// failure. Gemini's, Antigravity's among them, now and then ends with
// nothing, or only reasoning, and a STOP — or with no finishReason at all
// — which went to the agent as a turn ended as it should, content [] and
// no usage, and the agent's run stopped mid-task (#667). Gemini CLI takes
// such a stream for an invalid one and asks again. Claude ending a turn
// with nothing after a tool's result is its answer, so no other
// protocol's is.
func emptyFails(proto provider.Protocol) bool {
	return proto == provider.CodeAssist || proto == provider.Gemini
}

// repliesCounted tells whether every whole reply in proto counts its tokens:
// Anthropic's message_start counts the prompt, Responses' response.completed
// its usage. One of these that says nothing and counted nothing is no reply
// at all, whatever its end says: #2086's proxy ended a Codex turn with a
// stop and no tokens, which went to Codex as a completed turn with no
// message, and Codex didn't ask again. Claude's own empty end_turn counts
// its prompt and stays an answer.
func repliesCounted(proto provider.Protocol) bool {
	return proto == provider.Anthropic || proto == provider.Responses
}

// uncounted tells whether a reply's usage counted no token at all.
func uncounted(u Usage) bool {
	return u.Input+u.Output+u.CacheRead+u.CacheWrite == 0
}

// answersNothing tells whether a reply with nothing said ended for no
// reason of its own: not cut at its length (all reasoning), nor by a
// safety filter (told as a refusal, #248).
func answersNothing(stop string) bool {
	return stop != "length" && stop != "filter"
}

// chatThoughtEmpty tells whether a Chat reply that carried reasoning and
// counted usage, yet emitted no text or tool call and stopped cleanly, is
// an empty reply (#7446). stop is the upstream's own finish_reason
// (passthrough) or the translated one (streamTranslated, translate): a
// cut at its length, a filter's refusal ("content_filter", InternLM's
// "sensitive", every filterReasons word) and an "error" are no clean
// stop, and say why themselves (endsEmptyChat).
func chatThoughtEmpty(proto provider.Protocol, thought, hasUsage bool, stop string) bool {
	return proto == provider.Chat && thought && hasUsage && endsEmptyChat(stop) && answersNothing(stop)
}

// cutVoidTokens is a short probe's worth of output tokens. A reply capped
// at, or cut having spent no more than, this said nothing because it was
// asked for little — a title's, a probe's (probeTranslated asks 16) —
// not because the model went void (#2972 review).
const cutVoidTokens = 1024

// cutVoidAt tells whether a reply in proto cut at its length that says
// nothing is a void: a Chat upstream's is (#2972: qoder/dfmodel ended
// four replies of one turn with 48,000 tokens each, every one of them
// reasoning, and the agent, told the output limit was reached, went on
// at the user's "continue" and burned the same void again). A Gemini's
// and a Code Assist's goes as it came (#667), and a title, description
// or prediction asked of the reply keeps the response.incomplete it was
// (#1466): its cut is wanted, a small budget at a time.
func cutVoidAt(proto provider.Protocol) bool {
	return proto == provider.Chat
}

// cutVoid says whether this reply was one: cut at its length having said
// nothing — no text and no call, only thinking, or nothing at all — and
// no short probe's answer: the reply spent past a probe's worth, or the
// request hadn't capped its reply small (#2972 review).
func cutVoid(stop string, saidNothing bool, spent, cappedAt int) bool {
	return saidNothing && stop == "length" &&
		(spent > cutVoidTokens || cappedAt <= 0 || cappedAt > cutVoidTokens)
}

const cutVoidWords = "cut at its length, the whole output spent on reasoning"

// CutVoid tells whether a failed reply's body is a reply cut at its length
// having said nothing (cutVoidFailed), for a caller inside magpie that can
// ask again with more room.
func CutVoid(body []byte) bool { return bytes.Contains(body, []byte(cutVoidWords)) }

// cutVoidFailed is what a reply cut at its length that said nothing fails
// with: the empty reply's error — a group asks its next member for one
// and rests nobody (#1221) — said with why, for the agent to try again or
// ask for less reasoning rather than go on (#2972).
//
// raised is the larger limit it was cut at when magpie had asked for that in
// the place of the request's own (voidTurn), 0 when it hadn't.
func cutVoidFailed(name string, cappedAt, raised int) string {
	msg := name + ": " + emptyReply + " — " + cutVoidWords
	switch {
	case raised > cappedAt && cappedAt > 0:
		// more of it was asked for already: raising it is no advice
		msg += fmt.Sprintf(" (the request's limit was %d tokens, and %d were asked for in its place: ask for less reasoning)", cappedAt, raised)
	case cappedAt > 0:
		// the limit the request itself named, and what to do about it
		msg += fmt.Sprintf(" (the request's limit was %d tokens: raise max_tokens in the agent, or ask for less reasoning)", cappedAt)
	}
	return msg
}

// saysSomething tells whether an event is any of a reply an agent shows or
// acts on: text, a call, a search, an image.
func saysSomething(ev Event) bool {
	switch ev.Kind {
	case KText:
		return ev.Text != ""
	case KToolStart, KSearch, KImage, KAdvice:
		return true
	}
	return false
}

// shownTo tells whether a client speaking from is shown anything of a
// card event: a search, a page read, the advisor each have a place in
// some protocols only, and the others' encoders pass them by.
// TestShownToIsWhatEncodersDraw holds it to the encoders.
func shownTo(from provider.Protocol, ev Event) bool {
	switch ev.Kind {
	case KSearch:
		return from != provider.Chat
	case KAdvice:
		return from != provider.Chat && from != provider.Responses && from != provider.Gemini
	case KServerBlock:
		return false
	}
	return true
}

// ---- protocol tables --------------------------------------------------------

func pathOf(proto provider.Protocol) string {
	switch proto {
	case provider.Chat:
		return "/chat/completions"
	case provider.Responses:
		return "/responses"
	case provider.CodeAssist:
		return "/v1internal:streamGenerateContent?alt=sse"
	case provider.Gemini:
		// Factory's generateContent; a Gemini API's and Vertex AI's paths
		// name the model (upstreamPath)
		return "/generate"
	case ixProto:
		// Copilot's Interactions API (copilot_interactions.go)
		return "/interactions"
	}
	return "/v1/messages"
}

// upstreamPath is the path under p's base for proto a request for model
// goes to, sent as sent (the vendor's name for it): a Gemini API's names
// the model, and is always the stream, as Factory's generate route always
// answers one; any other API's is pathOf's. Vertex AI's names its
// publisher too (provider.VertexPath). A Gemini API whose headers carry
// the provider part of the name is asked for the rest of it
// (provider.GeminiURLModel).
func upstreamPath(p provider.Provider, proto provider.Protocol, model, sent string) string {
	if proto == provider.Gemini && p.IsVertex() {
		return provider.VertexPath(sent)
	}
	if proto == provider.Gemini && !p.FactoryGemini() {
		return provider.GeminiPath(p.GeminiURLModel(model, sent), true)
	}
	return pathOf(proto)
}

// parse is shared by translated routes and account/subscription backends.
// Only the allowlist contracts below promise a required callable function:
// other protocols have server, custom and MCP tools the IR cannot render.
func parse(proto provider.Protocol, body []byte) (*Request, error) {
	return parseIn(proto, body, false)
}

// parseIn is parse, for facts only as readResponses, readChat and
// readAnthropic say.
func parseIn(proto provider.Protocol, body []byte, facts bool) (*Request, error) {
	return parseRequest(proto, body, facts, false)
}

// parseRequest keeps native instruction messages for Responses-to-Responses
// turns. Routing facts and subscription backends keep their existing mapping.
func parseRequest(proto provider.Protocol, body []byte, facts, keepInstructions bool) (*Request, error) {
	req, err := readRequest(proto, body, facts, keepInstructions)
	if err != nil {
		return nil, err
	}
	return afterParse(proto, body, req)
}

// readRequest is what proto's reader makes of body, before afterParse.
func readRequest(proto provider.Protocol, body []byte, facts, keepInstructions bool) (*Request, error) {
	switch proto {
	case provider.Chat:
		return readChat(body, facts)
	case provider.Responses:
		return readResponsesFor(body, facts, keepInstructions)
	case provider.Gemini:
		return parseGemini(body)
	}
	return readAnthropic(body, false, facts)
}

// afterParse is what every parse of a client's request does after reading
// it, whichever reader read it (parseRequest, parseTranslated).
func afterParse(proto provider.Protocol, body []byte, req *Request) (*Request, error) {
	// a call's id may carry Gemini's thought signature (gemini_signature.go)
	unsignCalls(req)
	// and the sealed reasoning a Responses upstream gave before it
	// (reasoning_carry.go)
	unreasonCalls(req)
	// a call naming no function, which an upstream turns the whole
	// request away for, and its answer (nameless_calls.go, #7565)
	withoutNamelessCalls(req)
	req.LastIsTurn = proto == provider.Chat || proto == provider.Responses
	if req.ToolChoice == "required" && len(req.Tools) == 0 && !req.WebSearch && requiredAllowlist(proto, body) {
		return nil, fmt.Errorf("required tool choice has no callable tools after filtering")
	}
	return req, nil
}

func requiredAllowlist(proto provider.Protocol, body []byte) bool {
	switch proto {
	case provider.Responses:
		var q struct {
			ToolChoice struct{ Type, Mode string } `json:"tool_choice"`
		}
		return decodeJSON(body, &q) == nil && q.ToolChoice.Type == "allowed_tools" && q.ToolChoice.Mode == "required"
	case provider.Gemini:
		var q struct {
			ToolConfig struct {
				FunctionCallingConfig struct {
					Mode                 string   `json:"mode"`
					AllowedFunctionNames []string `json:"allowedFunctionNames"`
				} `json:"functionCallingConfig"`
			} `json:"toolConfig"`
		}
		return decodeJSON(body, &q) == nil && strings.EqualFold(q.ToolConfig.FunctionCallingConfig.Mode, "ANY") && len(q.ToolConfig.FunctionCallingConfig.AllowedFunctionNames) > 0
	}
	return false
}

// buildFor is build for p: Vertex AI's Gemini request has the model in its
// path, and its own thinking and signatures (buildVertex).
func buildFor(p provider.Provider, proto provider.Protocol, r *Request, model string) ([]byte, error) {
	if r.streamFunctionCallArguments && proto == provider.Gemini &&
		(p.AsksWhole() || (!p.IsVertex() && (provider.HostOf(p.Base(provider.Gemini)) == aiStudioHost || p.VendorHost() == aiStudioHost))) {
		// askedWhole changes streamGenerateContent to generateContent, and
		// Google's Gemini API (AI Studio) does not support
		// streamFunctionCallArguments (Vertex AI only).
		c := *r
		c.streamFunctionCallArguments = false
		r = &c
	}
	if proto == provider.Gemini && p.IsVertex() {
		return buildVertex(r, model)
	}
	if proto == provider.Responses && p.Account != nil && p.Account.Agent == "codex" && !r.instructionsKept {
		// the account's send shapes the instructions itself (codexBody):
		// the client's system rides first as a developer item and the
		// input's system items stand as developer ones, in place — the
		// fold would move them out of conversation order (#4632)
		c := *r
		c.instructionsKept = true
		r = &c
	}
	if !r.videoOff && anyPart(r, isVideo) && noVideo(p.ID, model) {
		// a video of an earlier turn, to a model that takes none, is told
		// of in words (#6135)
		c := *r
		c.videoOff = true
		r = &c
	}
	if hearsOn(p, proto) && anyPart(r, isAudio) && takesAudio(p.ID, model) {
		c := *r
		c.audioOn = true
		if proto == provider.Chat {
			c.chatAudio = chatAudioOf(p)
		}
		r = &c
	}
	if chatPDFOn(p, proto) && anyPart(r, isPDF) && takesPDF(p.ID, model) {
		c := *r
		c.pdfOn = true
		r = &c
	}
	if proto == provider.Anthropic && !r.serverBlocks && isDeepSeekOwnAnthropic(p, proto) && anyPart(r, isServerBlock) {
		c := *r
		c.serverBlocks = true
		r = &c
	}
	if proto == provider.Chat && r.signer != p.ID {
		c := *r
		c.signer = p.ID
		r = &c
	}
	if proto == provider.Chat && p.ReplayReasoning && !r.replayReasoning {
		c := *r
		c.replayReasoning = true
		r = &c
	}
	out, err := build(proto, r, model, buildHost(p), p.RejectsTemperature(model))
	if err == nil && proto == provider.Responses {
		// Mistral's takes only the values its schema has room for
		// (mistral_responses.go)
		out = mistralResponsesFit(p, out)
	}
	return out, err
}

func build(proto provider.Protocol, r *Request, model, host string, rejectTemp bool) ([]byte, error) {
	switch proto {
	case provider.Chat:
		return buildChat(r, model, host, rejectTemp), nil
	case provider.Responses:
		return buildResponses(r, model, host, rejectTemp), nil
	case provider.Gemini:
		return buildGemini(r, model)
	}
	if rejectTemp && (r.Temp != nil || r.TopP != nil) && !anthropicModel.MatchString(model) {
		// as withoutFixedSampling leaves a relayed one
		c := *r
		c.Temp, c.TopP, r = nil, nil, &c
	}
	replay := anthropicReplaysThinking(host, model)
	out := anthropicBody(r, model, host, replay)
	if replay {
		// a tool call with no thinking before it, which DeepSeek turns
		// the whole request away for (#1611)
		out = withThinkingOnToolTurns(out)
	}
	if r.Fast && host == "api.anthropic.com" && provider.ClaudeFast(model) {
		// Claude's fast mode, on the models that have it (its beta header
		// goes with it: forwardOnce)
		out = withFields(out, map[string]any{"speed": "fast"})
	}
	return out, nil
}

// decoderFor is decoder for p's replies. A plugin's Chat text is read as
// OpenCode reads it, as it came: the plugin knows its vendor and gives its
// reasoning apart, so a <think> at the head of its text is the model's
// words, not a block of thinking to take out (Qoder's, #2634).
//
// A ChatGPT account is given a declared tool whose name its backend
// refuses under another (provider.CodexToolName); the model's call to it
// comes back by the name the agent declared, from r's tools.
//
// Each Gemini thought signature the reply gives is noted as p's
// (signersNoted), so it goes back to p alone (ownSignatures).
func decoderFor(p provider.Provider, proto provider.Protocol, r *Request) func(data string, emit func(Event)) error {
	return signersNoted(decoderOf(p, proto, r), p.ID)
}

func decoderOf(p provider.Provider, proto provider.Protocol, r *Request) func(data string, emit func(Event)) error {
	if proto == provider.Chat && p.IsPlugin() {
		d := &chatDecoder{past: true}
		return d.decode
	}
	dec := decoder(proto)
	if proto == provider.Responses && accountAgent(p) == "codex" {
		if back := codexNamesBack(r.Tools); back != nil {
			return func(data string, emit func(Event)) error {
				return dec(data, func(ev Event) {
					if n, ok := back[ev.Name]; ok {
						ev.Name = n
					}
					emit(ev)
				})
			}
		}
	}
	return dec
}

func decoder(proto provider.Protocol) func(data string, emit func(Event)) error {
	switch proto {
	case provider.Chat:
		d := &chatDecoder{}
		return d.decode
	case provider.Responses:
		d := &responsesDecoder{}
		return d.decode
	case provider.CodeAssist, provider.Gemini:
		// Factory's generateContent is the same Gemini chunks, without
		// Code Assist's {response} wrapper, which the decoder also reads.
		d := &codeAssistDecoder{}
		return d.decode
	}
	d := &anthropicDecoder{server: map[int]bool{}, whole: map[int]bool{}}
	return d.decode
}

type streamEncoder interface {
	event(Event)
	finish()
	// keepalive tells the client the reply goes on, as its protocol does
	// with no answer to give: one its idle timeout counts (#436)
	keepalive()
}

// keepaliveGap is how long a translated reply's client may hear nothing
// while its provider is heard from (a keepalive, an event that has nothing
// for the client) before it is sent a keepalive of its own.
var keepaliveGap = time.Second

// keepaliveEvery is how often a relayed reply that has gone quiet is kept
// alive, and keepaliveLongest how long it is kept so with no event: a
// reply stuck longer is left for the client's own idle timeout to end.
var keepaliveEvery, keepaliveLongest = 15 * time.Second, 5 * time.Minute

// translatedQuietLongest is how long a translated reply's upstream may
// say nothing at all, its stream open, while magpie keeps the client
// alive every keepaliveEvery (keepThroughSilence). The same limit applies
// to an open SSE stream (holdWriter.keepAlive). A reply that comes in
// one burst at its end (claude-opus-5-5 at effort max, a relay that
// buffers) is silent for its whole generation, which runs past 10
// minutes, longer than the 10 minutes magpie gives a vendor for its
// headers (upstreamHeaderWait); a dead connection ends sooner by itself
// (HTTP2Health, TCP keepalive). Past it the client's own idle timeout
// ends the wait: Claude Code's, 300s after its last ping counted.
var translatedQuietLongest = 30 * time.Minute

// pingEvery is the least time between two of Anthropic's ping events
// magpie sends one client; a keepalive due sooner is a comment. Claude
// Code (2.1.311) starts its 300s stream watchdog again on a ping only
// for 30 in a row (Gcr): pings a second apart, as magpie sent them
// while an upstream sent its own keepalives, spend those in 30s, and the
// watchdog ends the reply 300s later. One a minute lasts
// translatedQuietLongest,
// and the comments between keep the bytes going for a proxy and for
// Claude Code's byte watchdog.
var pingEvery = time.Minute

// keepThroughSilence keeps a translated reply's client alive while its
// upstream, its 200 and stream begun, says nothing at all: keep is
// called every every (keepaliveEvery, read by the caller on its
// request's own goroutine, since this one can outlive it), until stop, while the upstream was last
// heard (heard, at each event or comment it sends) less than
// translatedQuietLongest ago. keep is called holding lock, which the
// caller holds around everything else it writes to the client. Before,
// such a reply sent its client nothing until the upstream spoke, and
// Claude Code's watchdog ended it (youyo.p on Discord).
func keepThroughSilence(every time.Duration, lock sync.Locker, keep func()) (heard, stop func()) {
	var mu sync.Mutex
	last := time.Now()
	done, over := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(over)
		tick := time.NewTicker(every)
		defer tick.Stop()
		for {
			select {
			case <-done:
				return
			case <-tick.C:
				mu.Lock()
				quiet := time.Since(last)
				mu.Unlock()
				if quiet >= translatedQuietLongest {
					continue
				}
				lock.Lock()
				keep()
				lock.Unlock()
			}
		}
	}()
	heard = func() {
		mu.Lock()
		last = time.Now()
		mu.Unlock()
	}
	stop = func() {
		close(done)
		<-over
	}
	return heard, stop
}

// relayEvents hands see each of events until they end or see says stop,
// keeping the client of sw alive while none comes (keepaliveEvery, for up
// to keepaliveLongest since the last).
func relayEvents(events <-chan Event, sw *sseWriter, enc streamEncoder, see func(Event) bool) {
	tick := time.NewTicker(keepaliveEvery)
	defer tick.Stop()
	last := time.Now()
	for {
		select {
		case ev, ok := <-events:
			if !ok {
				return
			}
			last = time.Now()
			if !see(ev) {
				return
			}
		case <-tick.C:
			if time.Since(last) < keepaliveLongest && sw.quiet() >= keepaliveEvery/2 {
				enc.keepalive()
			}
		}
	}
}

func encoder(proto provider.Protocol, w *sseWriter, r *Request, usage ...*Usage) streamEncoder {
	enc := makeEncoder(proto, w, r)
	if len(usage) > 0 && usage[0] != nil {
		enc = &usageEncoder{streamEncoder: enc, usage: usage[0]}
	}
	// a model's whole floats in a call's arguments reach the client as
	// integers (grok_integral.go, #1431, #3152), outside usageEncoder,
	// which reads its encoder's reply id
	enc = &wholeEncoder{streamEncoder: enc, named: r.Namespaced}
	if len(r.Free) > 0 {
		// a Gemini model's objects of any fields, which it was asked for
		// as JSON text, read back (gemini_free_objects.go, #7363); past
		// crEncoder, which drops what would keep the text from parsing
		enc = &freeEncoder{streamEncoder: enc, req: r}
	}
	if r.CR {
		enc = &crEncoder{streamEncoder: enc}
	}
	if r.wantsJSON() {
		// a fenced JSON answer reaches a structured-output client as the
		// JSON it asked for (format_fence.go)
		enc = &fenceEncoder{streamEncoder: enc}
	}
	// a call whose id another has goes out under one of its own
	// (distinct_call_ids.go, #11235)
	enc = &distinctIDEncoder{streamEncoder: enc, msgs: r.Messages}
	// a call naming no function reaches no client, nor any encoder
	// beneath (nameless_calls.go, #7565)
	return &namelessEncoder{streamEncoder: enc}
}

func makeEncoder(proto provider.Protocol, w *sseWriter, r *Request) streamEncoder {
	model := r.Model
	switch proto {
	case provider.Chat:
		return &chatEncoder{w: w, model: model, named: r.Namespaced, marked: r.marked, usageUnasked: r.usageUnasked}
	case provider.Responses:
		return &responsesEncoder{w: w, model: model, named: r.Namespaced, marked: r.marked}
	case provider.Gemini:
		return &geminiEncoder{w: w, model: model, opened: time.Now()}
	}
	return &anthropicEncoder{w: w, model: model, req: r}
}

func render(proto provider.Protocol, res Result, r *Request) []byte {
	model := r.Model
	// a model's whole floats in a call's arguments reach the client as
	// integers (grok_integral.go, #1431, #3152)
	res = wholeResult(res, r.Namespaced)
	// a call naming no function reaches no client (nameless_calls.go, #7565)
	res = namelessResult(res)
	// a call whose id another has goes out under one of its own
	// (distinct_call_ids.go, #11235)
	res = distinctIDResult(res, r.Messages)
	if r.CR {
		res = crResult(res)
	}
	res = freeResult(res, r.Free)
	res = unfencedResult(res, r)
	res.Usage.marked = r.marked
	switch proto {
	case provider.Chat:
		return renderChat(res, model, r.Namespaced)
	case provider.Responses:
		return renderResponses(res, model, r.Namespaced)
	case provider.Gemini:
		if r.hideThoughts {
			res.Parts = slices.DeleteFunc(slices.Clone(res.Parts), func(p Part) bool { return p.Kind == Thinking })
		}
		return renderGemini(res, model)
	}
	return renderAnthropic(res, model)
}

// ---- small helpers ------------------------------------------------------------

// dashScope reports whether p is Alibaba Cloud's Model Studio
// (provider.Provider.DashScope).
func dashScope(p provider.Provider) bool { return p.DashScope() }

func streamOf(body []byte) bool {
	var v struct {
		Stream bool `json:"stream"`
	}
	decodeJSON(body, &v)
	return v.Stream
}

// decodeRequest requires one complete JSON object before fields are rewritten
// or a request is routed. In particular, null is not an empty object.
func decodeRequest(body []byte, dst any) error {
	body = bytes.TrimSpace(body)
	if len(body) == 0 || body[0] != '{' {
		return errors.New("invalid request: expected a JSON object")
	}
	if err := decodeJSON(body, dst); err != nil {
		return fmt.Errorf("invalid request: %w", err)
	}
	return nil
}

// Keep the spelling the client can match in a reply separate from the
// id shared by key limits, routing and usage.
type modelNames struct {
	client, route string
}

func validateModel(model string) (modelNames, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return modelNames{}, errors.New("invalid request: model must be a nonempty string")
	}
	if p, m, ok := strings.Cut(model, "/"); ok && (p == "" || m == "") {
		return modelNames{}, errors.New("invalid request: expected provider/model with both parts nonempty")
	}
	if real, ok := provider.ClaudeUndashed(model); ok {
		// Claude Code is given a dotted Claude id with dashes, which it
		// otherwise reads as Claude Opus 4 (provider.ClaudeSpelled)
		return modelNames{client: model, route: real}, nil
	}
	// a found group's auto/<model> as group/auto-<slug>, the one id its
	// key limits, routing, stats and usage rows know it by
	return modelNames{client: model, route: provider.CanonicalRef(unflat(model))}, nil
}

// unflat is the catalog id a flat one stands for (provider.Unflat): MiniMax
// Code asks for "bb-codex~gpt-6.1-sol", as its SubAgents can't name a model
// with a slash in it (#1387). The request goes on as the catalog id, so its
// key's models, its routing, the middleware and the usage row see that. An
// id that resolves as it is stays as it is.
func unflat(id string) string {
	if !strings.Contains(id, provider.FlatSep) || strings.Contains(id, "/") {
		return id
	}
	if _, _, ok := provider.Resolve(id); ok {
		return id
	}
	if real, ok := provider.Unflat(id); ok {
		return real
	}
	return id
}

// requestModel checks the envelope without restricting vendor-specific fields.
func requestModel(body []byte) ([]byte, modelNames, error) {
	var q struct {
		Model string `json:"model"`
	}
	if err := decodeRequest(body, &q); err != nil {
		return nil, modelNames{}, err
	}
	names, err := validateModel(q.Model)
	if err != nil {
		return nil, modelNames{}, err
	}
	if names.route != q.Model {
		// only the model changes: a map written again sorted the agent's
		// fields, escaped its <, > and &, and copied the body twice over
		body = rewriteModel(body, names.route)
	}
	return body, names, nil
}

func modelOf(body []byte) string {
	var v struct {
		Model string `json:"model"`
	}
	if decodeJSON(body, &v) != nil {
		return ""
	}
	return v.Model
}

// rewriteModel swaps the model field, keeping every other byte as it was:
// the fields in their order, and the text unescaped. A relay that only lets
// Claude Code in takes a body with its fields sorted and its < and >
// escaped, as re-encoding leaves it, for one tampered with (#179).
func rewriteModel(body []byte, model string) []byte {
	body, swap := modelChange(body, model)
	return swap.in(body)
}

func rewriteModelHeld(body []byte, model string) ([]byte, func()) {
	return rewriteModelHeldCut(body, model, modelCuts{})
}

// passthroughCuts is what passthrough cuts with the model of a request
// in proto for model, sent to p as upstream, in the one copy of a long
// body: Claude Code's billing line, cut after (withoutBillingLine), and
// the thinking display forwardOnce takes out for a model that isn't a
// Claude (withoutForeignDisplay), which then find nothing to do.
func passthroughCuts(p provider.Provider, proto provider.Protocol, model, upstream string) modelCuts {
	if proto != provider.Anthropic {
		return modelCuts{}
	}
	return modelCuts{billing: dropsBillingLine(p, proto, model, upstream), display: foreignDisplay(upstream)}
}

// rewriteModelHeldCut is rewriteModelHeld, with what cuts asks of a long
// body cut in the same copy (modelWithCuts).
func rewriteModelHeldCut(body []byte, model string, cuts modelCuts) ([]byte, func()) {
	body, swap := modelChange(body, model)
	if swap.now == "" || len(body) < validMemoMin {
		return swap.in(body), nil
	}
	if cuts != (modelCuts{}) {
		if out, pre, ok := modelWithCuts(body, swap, cuts); ok {
			return out, holdBodyScoped(out, pre)
		}
	}
	out := swap.in(body)
	return out, holdBodyScoped(out, swap.known(body, out))
}

// rewriteModelAndThinkingOffHeld applies rewriteModel and thinkingOffUnlessAsked
// in a single allocation when body is a held long JSON object that needs both.
func rewriteModelAndThinkingOffHeld(body []byte, model string) ([]byte, func()) {
	return rewriteModelAndThinkingOffHeldCut(body, model, modelCuts{})
}

// rewriteModelAndThinkingOffHeldCut is rewriteModelAndThinkingOffHeld;
// cuts, as rewriteModelHeldCut, where the model alone is rewritten.
func rewriteModelAndThinkingOffHeldCut(body []byte, model string, cuts modelCuts) ([]byte, func()) {
	if len(body) < validMemoMin {
		if out, ok := rewriteModelAndThinkingOffShort(body, model); ok {
			return out, nil
		}
	} else {
		valid, members := longBody(body)
		if valid && members != nil {
			lead := skipJSONSpace(body, 0)
			raw := body[lead:]
			modelIdx := -1
			hasThinking := false
			for i, m := range members {
				k := raw[m.k0:m.k1]
				if modelIdx < 0 && keyIs(k, "model") {
					modelIdx = i
				} else if keyIs(k, "thinking") {
					hasThinking = true
				}
			}
			if !hasThinking && modelIdx >= 0 {
				m := members[modelIdx]
				val := raw[m.v0:m.v1]
				if len(val) >= 2 && val[0] == '"' {
					if s, ok := stringBytes(val); ok && string(s) == model {
						return thinkingOffUnlessAskedHeld(body)
					}
					b := bytes.TrimRight(body, " \t\r\n")
					if len(b) >= 2 && b[len(b)-1] == '}' {
						name, _ := json.Marshal(model)
						idx := lead + m.v0
						needComma := len(members) > 0
						extra := len(thinkingOffSuffix)
						if needComma {
							extra++
						}
						out := make([]byte, 0, len(b)-1-len(val)+len(name)+extra)
						out = append(out, b[:idx]...)
						out = append(out, name...)
						out = append(out, b[idx+len(val):len(b)-1]...)
						if needComma {
							out = append(out, ',')
						}
						kStart := len(out)
						out = append(out, thinkingOffSuffix...)
						shifted := shiftMembers(members, m.v0, len(val), len(name))
						ks := kStart - lead
						ke := ks + len(`"thinking"`)
						vs := ke + 1
						ve := len(out) - 1 - lead
						shifted = append(shifted, memberSpan{k0: ks, k1: ke, v0: vs, v1: ve})
						end := len(b) - 1
						return out, holdBodyScoped(out, longAfter(body, out, shifted,
							bodyEdit{at: idx, old: len(val), now: len(name)},
							bodyEdit{at: end, old: len(body) - end, now: len(out) - end - len(name) + len(val)}))
					}
				}
			}
		}
	}
	return rewriteModelHeldCut(body, model, cuts)
}

// rewriteModelAndThinkingOffShort is the same for a body short of
// validMemoMin, most requests: the two rewrites in turn each copied the
// whole body, this copies it once. ok is false when it can't tell the
// result would be byte for byte theirs; the caller then does them in
// turn. Neither holds a short body, so there is nothing to release.
func rewriteModelAndThinkingOffShort(body []byte, model string) ([]byte, bool) {
	// as rewriteModelWithLong reads a short body
	v := topGet(body, "model")
	if v.Type != gjson.String || v.Index <= 0 || v.Str == model || !jsonValid(body) {
		return nil, false
	}
	// as thinkingOffWithLong does
	if _, found, ok := topMember(body, "thinking"); !ok || found {
		return nil, false
	}
	b := bytes.TrimRight(body, " \t\r\n")
	end := v.Index + len(v.Raw)
	if len(b) < 2 || b[len(b)-1] != '}' || end > len(b)-1 {
		return nil, false
	}
	name, _ := json.Marshal(model)
	// the model's member is there, so the object is never empty: a comma
	out := make([]byte, 0, len(b)-len(v.Raw)+len(name)+len(thinkingOffSuffix))
	out = append(out, b[:v.Index]...)
	out = append(out, name...)
	out = append(out, b[end:len(b)-1]...)
	out = append(out, ',')
	return append(out, thinkingOffSuffix...), true
}

// sessionHeaders are where agents already name their conversation: OpenCode
// (to its own gateway, and to everyone else), Pi, Codex, Claude Code,
// WorkBuddy / CodeBuddy (X-Conversation-ID), DSH (#2505), MiniMax Code
// (X-Mavis-Session-Id, the id its history folder is named by) and Grok
// Build (grokSessionHeader). Last, magpie's own claudeSessionHeader: the
// session a Messages body's metadata.user_id names, put there when no
// header names one (claude_user_session.go). Read through sessionIn,
// which knows the one request that carries a session's header and is not
// its turn. Each is kept as http.Header keys it (canonicalKeys): a
// lower-case name is made canonical again on every Get, an allocation per
// header per lookup, and every request looks a session up a dozen times.
var sessionHeaders = canonicalKeys(
	"x-opencode-session", "x-session-affinity", "x-session-id",
	"session_id", "session-id", "x-claude-code-session-id",
	"x-conversation-id", "x-deepseek-harness-session-id", "agent-session-id",
	"x-mavis-session-id", grokSessionHeader, claudeSessionHeader,
)

// canonicalKeys is each header name as http.Header keys it, which a Get
// then finds without making a canonical copy of the name.
func canonicalKeys(names ...string) []string {
	for i, n := range names {
		names[i] = textproto.CanonicalMIMEHeaderKey(n)
	}
	return names
}

// grokSessionHeader is where Grok Build names its session. A turn's
// requests, and the title it asks with the whole conversation, send
// x-grok-conv-id alike. The summary it asks after a turn sends the
// session's id with a conv id of its own ("turn-summary-…") on the turn's
// own model: it is no turn of the conversation, and named for it, its
// short answer would be kept as the conversation's (the account's record
// under stickKey, which every answered call writes over). So it names no
// session, and is told apart by how it opens, as it was before the header
// was read.
const grokSessionHeader = "x-grok-session-id"

// sessionIn is the session header h names in in, "" for none: the
// header's value, and none for Grok's summary after a turn.
func sessionIn(in http.Header, h string) string {
	v := strings.TrimSpace(in.Get(h))
	if v != "" && strings.EqualFold(h, grokSessionHeader) {
		if c := strings.TrimSpace(in.Get("X-Grok-Conv-Id")); c != "" && c != v {
			return ""
		}
	}
	return v
}

// dshCompactHeader is how DSH marks a request that compacts its context
// (#2505). Only the mark says so: a request without it is never taken for
// one by what its prompt says.
const dshCompactHeader = "X-Deepseek-Harness-Compact"

// dshCompacts reports whether h carries DSH's compaction mark, set.
func dshCompacts(h http.Header) bool {
	switch strings.ToLower(strings.TrimSpace(h.Get(dshCompactHeader))) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}

// SessionHeader names the session a call is part of, for the usage log to
// tell several sessions on one model apart; without it, the session an
// agent names itself in sessionHeaders is taken.
const SessionHeader = "X-Magpie-Session"

// AccountHeader pins a request to one of a subscription's accounts or one
// of a provider's keys, by its user (an email, a login), a key's name, its
// id in the routing trace, or its stable id as AccountsPath lists it
// ("<provider>/<id>", pinTargets), percent-encoded
// when it isn't ASCII (pinnedName): only it is tried, and when it can't take the request the caller is told why rather
// than another account answering — a probe of one account needs that one.
// One the user turned off is reached too (pinOff), from this machine or
// by a gateway key held to nothing. It goes no further than magpie.
const AccountHeader = "X-Magpie-Account"

// threadOf is the thread a request names apart from its session, for
// ${threadId} (provider/conversation.go): Codex's thread_id, in its turn
// metadata or its thread-id header. "" when it names none — no other
// agent does — and ${threadId} is then the session's.
func threadOf(h http.Header, body []byte) string {
	for _, t := range []string{requestSessionMetadata(h, body).Thread, h.Get("thread-id")} {
		if t = strings.TrimSpace(t); t != "" && len(t) <= 128 {
			return t
		}
	}
	return ""
}

// sessionOf is the session a request names, "" when it names none.
func sessionOf(in http.Header) string {
	v := sessionIn(in, SessionHeader)
	for i := 0; v == "" && i < len(sessionHeaders); i++ {
		v = sessionIn(in, sessionHeaders[i])
	}
	return v[:min(len(v), 128)]
}

// subagentOf is the subagent a request is of, and the subagent that
// spawned that one, as Claude Code names them to a gateway
// (x-claude-code-agent-id, x-claude-code-parent-agent-id; neither is sent
// for the conversation's own turns). Its session header stays the
// conversation's, so the call is told apart within it, not from it.
func subagentOf(in http.Header) (agent, parent string) {
	agent = strings.TrimSpace(in.Get("X-Claude-Code-Agent-Id"))
	if agent == "" {
		return "", ""
	}
	parent = strings.TrimSpace(in.Get("X-Claude-Code-Parent-Agent-Id"))
	return agent[:min(len(agent), 128)], parent[:min(len(parent), 128)]
}

// subOf is the subagent a request is of, as subagentOf has it.
func subOf(in http.Header) string {
	sub, _ := subagentOf(in)
	return sub
}

// nativeSessionOf keeps the client session even when magpie's header overrides it.
func nativeSessionOf(in http.Header) string {
	for _, h := range sessionHeaders {
		if v := sessionIn(in, h); v != "" {
			return v[:min(len(v), 128)]
		}
	}
	return ""
}

// affinityID is the conversation a turn's account is kept for: an agent's
// own session (conversationID), else the caller's X-Magpie-Session, else
// the conversation's hash. Two callers that send the same opening with
// their own X-Magpie-Session are two conversations (#5242). It is magpie's
// own key and never goes upstream: conversationID, which a vendor or a
// plugin is sent (Kilo, ConversationHeader), doesn't read X-Magpie-Session.
func affinityID(in http.Header, body []byte) string {
	return affinityIDOf(in, func() string { return conversationID(in, body) })
}

// affinityIDOf is affinityID with conv the request's conversationID,
// asked only when no session is named.
func affinityIDOf(in http.Header, conv func() string) string {
	for _, h := range sessionHeaders {
		if v := sessionIn(in, h); v != "" {
			return v
		}
	}
	if v := strings.TrimSpace(in.Get(SessionHeader)); v != "" {
		return v
	}
	return conv()
}

// conversationHashed, when set (tests), is told of each body
// conversationID derives an id from.
var conversationHashed atomic.Pointer[func(body []byte)]

// conversationID is a stable id for the conversation a request belongs to.
// It is the agent's own session id when it sends one; otherwise it is derived
// from how the conversation opens, which every later turn repeats: its first
// user message, or, when the agent wrote that one alone, the user messages
// from it through the first that holds anything of the user's own
// (conversationOpening). One message is hashed as the request has it, as
// it always was; several are hashed as writeOpening reads them, so the
// cache mark an agent moves on from turn to turn doesn't move the id.
func conversationID(in http.Header, body []byte) string {
	for _, h := range sessionHeaders {
		if v := sessionIn(in, h); v != "" {
			return v
		}
	}
	var m struct {
		Messages json.RawMessage `json:"messages"`
		Input    json.RawMessage `json:"input"`
		Contents json.RawMessage `json:"contents"`
	}
	// An undecodable body still gets an id: the hash of the whole body.
	_ = decodeJSONView(body, &m)
	// The turns are the body's own bytes, not a copy of each: this runs on
	// every request, and a 1.5 MB conversation's copy was ~2.8 MB of each
	// request's allocations (yg6888 on X).
	list, geminiContents := json.RawMessage(nil), false
	switch {
	case hasElements(m.Messages):
		list = m.Messages
	case hasElements(m.Contents):
		// Gemini generateContent repeats the first user turn.
		list, geminiContents = m.Contents, true
	case hasElements(m.Input):
		list = m.Input
	}
	if f := conversationHashed.Load(); f != nil {
		(*f)(body)
	}
	opening, first := conversationOpening(list, geminiContents)
	if opening == nil {
		if first == nil {
			first = m.Input
		}
		if len(first) == 0 {
			first = body
		}
		opening = [][]byte{first}
	}
	h := sha256.New()
	if len(opening) == 1 {
		h.Write(opening[0])
	} else {
		w := bufio.NewWriterSize(h, 512)
		for i, msg := range opening {
			if i > 0 {
				w.WriteByte('\n') // two messages never hash as one message's bytes
			}
			writeOpening(w, msg)
		}
		w.Flush()
	}
	return "magpie-" + hex.EncodeToString(h.Sum(nil)[:12])
}

// dshLastConvs are the ids of the user messages a dsh request's turn
// carries, newest first: the run of user messages its newest one ends,
// at most four (sessions' dshTurnKept), each hashed as sessions' TurnConvs
// spell it (dshConvs' first, the message with its text alone). A fork
// copies its source's opening, so the opening names both; the turn's own
// messages, which the branch's file has before the request goes out, are
// what tell a request still answering which one it is of (Route.LastConvs,
// gui's ownerLast). The typed message is not always the newest: dsh sends
// its runtime context after it, the same in every session of a folder. nil
// for another agent, or a newest message that isn't text alone.
func dshLastConvs(agent string, body []byte) []string {
	if !isDshAgent(agent) {
		return nil
	}
	var m struct {
		Messages json.RawMessage `json:"messages"`
	}
	if decodeJSONView(body, &m) != nil {
		return nil
	}
	items := elementsOf(m.Messages)
	var out []string
	for i := len(items) - 1; i >= 0 && len(out) < 4; i-- {
		// read by its members, not decoded: a long run of tool steps is
		// passed over on the way to the turn's messages
		user, content := false, []byte(nil)
		if it := items[i]; len(it) > 0 && it[0] == '{' {
			eachMember(it, func(k, v []byte) bool {
				switch {
				case keyIs(k, "role"):
					user = string(v) == `"user"`
				case keyIs(k, "content"):
					content = v
				}
				return true
			})
		}
		if !user {
			if out != nil {
				break // the run of the turn's user messages ends here
			}
			continue
		}
		t, ok := oneTextPart(content)
		if !ok {
			c := trimJSON(content)
			if out == nil && toolResultsOnly(c) {
				continue // Messages' answer to a tool call, the turn's step
			}
			if len(c) == 0 || c[0] != '"' {
				if out != nil {
					break
				}
				return nil
			}
			t = c
		}
		sum := sha256.Sum256(joinBytes(`{"role":"user","content":`, t, `}`))
		out = append(out, "magpie-"+hex.EncodeToString(sum[:12]))
	}
	return out
}

// toolResultsOnly says content, a user message's, is a list of
// tool_result parts and nothing else: the Messages API's answer to a tool
// call, which a turn's later steps end on.
func toolResultsOnly(content []byte) bool {
	if len(content) == 0 || content[0] != '[' {
		return false
	}
	n, ok := 0, true
	eachElement(content, func(el []byte) bool {
		n++
		typed := false
		if len(el) > 0 && el[0] == '{' {
			eachMember(el, func(k, v []byte) bool {
				if keyIs(k, "type") {
					typed = string(v) == `"tool_result"`
					return false
				}
				return true
			})
		}
		ok = typed
		return ok
	})
	return ok && n > 0
}

// joinBytes is a, b and c in one slice: the spelling above is written as
// it goes, the request's own text bytes between them.
func joinBytes(a string, b []byte, c string) []byte {
	out := make([]byte, 0, len(a)+len(b)+len(c))
	out = append(out, a...)
	out = append(out, b...)
	return append(out, c...)
}

// writeOpening writes msg, one message of an opening of several
// (conversationOpening), the way their hash reads it: every object's
// members in key order with no space between, without a cache mark at any
// depth, and a content of one text part as that part's text. An agent
// marks its newest user message for the cache and moves the mark on to the
// next turn's, some spelling the message as a list of one marked part
// while it is the newest and as a plain string after (dsh does). Strings,
// numbers and the rest go as the request spells them, read in place.
func writeOpening(w *bufio.Writer, msg []byte) {
	msg = trimJSON(msg)
	switch {
	case len(msg) == 0:
	case msg[0] == '{':
		type member struct{ key, val []byte }
		var ms []member
		eachMember(msg, func(k, v []byte) bool {
			if !keyIs(k, "cache_control") {
				ms = append(ms, member{k, v})
			}
			return true
		})
		slices.SortStableFunc(ms, func(a, b member) int { return bytes.Compare(a.key, b.key) })
		w.WriteByte('{')
		for i, m := range ms {
			if i > 0 {
				w.WriteByte(',')
			}
			w.Write(m.key)
			w.WriteByte(':')
			if keyIs(m.key, "content") {
				if text, ok := oneTextPart(m.val); ok {
					m.val = text
				}
			}
			writeOpening(w, m.val)
		}
		w.WriteByte('}')
	case msg[0] == '[':
		w.WriteByte('[')
		n := 0
		eachElement(msg, func(el []byte) bool {
			if n > 0 {
				w.WriteByte(',')
			}
			n++
			writeOpening(w, el)
			return true
		})
		w.WriteByte(']')
	default:
		w.Write(msg)
	}
}

// oneTextPart is the text of content, a message's, when it is a list of
// one text part and nothing else beside a cache mark: the string literal
// as the request has it.
func oneTextPart(content []byte) ([]byte, bool) {
	content = trimJSON(content)
	if len(content) == 0 || content[0] != '[' {
		return nil, false
	}
	var part []byte
	n := 0
	eachElement(content, func(el []byte) bool {
		part, n = el, n+1
		return n < 2
	})
	if n != 1 || part[0] != '{' {
		return nil, false
	}
	var text []byte
	typed, ok := false, true
	eachMember(part, func(k, v []byte) bool {
		switch {
		case keyIs(k, "cache_control"):
		case keyIs(k, "type"):
			typed = string(v) == `"text"` || string(v) == `"input_text"`
			ok = typed
		case keyIs(k, "text") && v[0] == '"':
			text = v
		default:
			ok = false
		}
		return ok
	})
	return text, ok && typed && text != nil
}

// conversationOpening is how a conversation opens, from its first user
// message on (gemini: Gemini's contents, where an omitted role is the
// user's). A first message that holds anything of the user's
// own (userOpens) opens it alone, and the id is what it always was. One the
// agent wrote alone opens it with the user messages after it, through the
// first that holds the user's own: some agents open every conversation on
// such a message, the same in every conversation started in one folder (an
// <environment_context> block, an instruction file), and send what the
// user typed after it. Hashed alone, every such conversation was one, kept
// on the account that answered the first and never moved on by rotate
// (keeyangyy, #3938). A system or developer message between them is the
// agent's instructions, passed over. A reply, a call, its output or a
// tool's result ends the opening; with nothing of the user's before it,
// the first message alone is the opening, as before. A history that starts
// with a tool's result was cut by its client: its opening is gone, and
// what follows the cut moves with it.
//
// list is the conversation's turns, an array with an element or nil, and
// first is its first turn (nil without one). opening is nil when no turn
// is the user's. The turns are walked only as far as the opening goes,
// never listed: a list of every turn was some 10 KB a 300-turn request.
func conversationOpening(list []byte, gemini bool) (opening [][]byte, first []byte) {
	if list == nil {
		return nil, nil
	}
	whole, i := false, 0
	eachElement(list, func(it []byte) bool {
		if i == 0 {
			first = it
		}
		i++
		var r struct {
			Role string `json:"role"`
		}
		if opening == nil {
			// its first user message; Gemini treats an omitted role as
			// user, Chat and Responses do not
			if decodeJSONView(it, &r) == nil && (r.Role == "user" || (gemini && r.Role == "")) {
				opening = [][]byte{it}
			}
			return true
		}
		if decodeJSONView(it, &r) != nil {
			return false
		}
		if r.Role == "system" || r.Role == "developer" {
			return true
		}
		if r.Role != "user" && !(gemini && r.Role == "") {
			return false
		}
		if len(opening) == 1 {
			// read only once another user message follows: most
			// conversations open on one, which goes alone either way
			if theirs, result := userOpens(opening[0]); theirs || result {
				return false
			}
		}
		theirs, result := userOpens(it)
		if result {
			return false
		}
		opening = append(opening, it)
		whole = theirs
		return !theirs
	})
	if !whole && opening != nil {
		opening = opening[:1]
	}
	return opening, first
}

// userMedia are the content types of an image, a file or a recording a
// user sends in a message of theirs: Chat's, Messages' and Responses'.
var userMedia = []string{"image", "image_url", "input_image", "document", "file", "input_file", "input_audio"}

// userOpens is whether a user message, raw as its request has it, holds
// anything of the user's own: their words (userWords, which tells them
// from what the agent put in) or an image, a file or a recording. result
// is whether it holds a tool's result. One that can't be read is taken as
// the user's.
func userOpens(msg []byte) (theirs, result bool) {
	var m struct {
		Content json.RawMessage `json:"content"`
		Parts   json.RawMessage `json:"parts"` // Gemini's
	}
	if decodeJSONView(msg, &m) != nil {
		return true, false
	}
	var s string
	if decodeJSONView(m.Content, &s) == nil {
		return userWords(s) != "", false
	}
	for _, parts := range [][]json.RawMessage{elementsOf(m.Content), elementsOf(m.Parts)} {
		for _, p := range parts {
			var b struct {
				Type             string          `json:"type"`
				Text             string          `json:"text"`
				Thought          bool            `json:"thought"`
				InlineData       json.RawMessage `json:"inlineData"`
				FileData         json.RawMessage `json:"fileData"`
				FunctionResponse json.RawMessage `json:"functionResponse"`
			}
			if decodeJSONView(p, &b) != nil {
				continue
			}
			switch {
			case b.Type == "tool_result" || b.FunctionResponse != nil:
				result = true
			case b.InlineData != nil || b.FileData != nil || slices.Contains(userMedia, b.Type):
				theirs = true
			case b.Type == "text" || b.Type == "input_text" || b.Type == "" && !b.Thought:
				theirs = theirs || userWords(b.Text) != ""
			}
		}
	}
	return theirs, result
}

// offSpelled is a client's effort spelled "off", which no OpenAI API
// takes: a client asking reasoning off by that word (plugins#334, raw
// reasoning_effort "off" to a Command Code DeepSeek fell back to its lowest
// level and still thought).
func offSpelled(e string) bool { return strings.EqualFold(strings.TrimSpace(e), "off") }

// offAsNone is a Chat or Responses body asking reasoning "off"
// (reasoning_effort, or reasoning.effort) asking for magpie's own off
// level, none, instead: what every check and route reads the effort by,
// and what fitEffort fits to the model's own off level, or its least
// where it has none, as "none" asked is. A body with no such field goes
// as it came.
func offAsNone(from provider.Protocol, body []byte) []byte {
	if from != provider.Chat && from != provider.Responses || !saysOff(body) {
		return body
	}
	var v struct {
		ReasoningEffort *string                    `json:"reasoning_effort"`
		Reasoning       map[string]json.RawMessage `json:"reasoning"`
	}
	if decodeJSON(body, &v) != nil {
		return body
	}
	fields := map[string]any{}
	var e string
	if v.ReasoningEffort != nil && offSpelled(*v.ReasoningEffort) {
		fields["reasoning_effort"] = "none"
	}
	if decodeJSON(v.Reasoning["effort"], &e) == nil && offSpelled(e) {
		v.Reasoning["effort"] = json.RawMessage(`"none"`)
		fields["reasoning"] = v.Reasoning
	}
	if len(fields) == 0 {
		return body
	}
	return withFields(body, fields)
}

// saysOff is whether body has an effort field valued "off" anywhere,
// looked for without parsing it: serve looks at every request's body,
// however large, and only one naming off is parsed (offAsNone).
func saysOff(body []byte) bool {
	key := []byte(`effort"`)
	for rest := body; ; {
		i := bodyIndexBytes(rest, key)
		if i < 0 {
			return false
		}
		rest = rest[i+len(key):]
		v := bytes.TrimLeft(rest, " \t\r\n")
		if v, ok := bytes.CutPrefix(v, []byte(":")); ok {
			v = bytes.TrimLeft(v, " \t\r\n")
			if s, ok := bytes.CutPrefix(v, []byte(`"`)); ok {
				if j := bytes.IndexByte(s, '"'); j >= 0 && offSpelled(string(s[:j])) {
					return true
				}
			}
		}
	}
}

// offEffort is an effort turning reasoning off, or as near off as asked.
func offEffort(e string) bool { return e == "none" || e == "minimal" }

// geminiLevels are the thinking levels model is asked at on Gemini's
// OpenAI-compatible API, less those it turned away before (turnedAway):
// its own, or Gemini 3's / Gemini 4's where they aren't known or none of
// its own is left.
func geminiLevels(p provider.Provider, model string) []string {
	if levels := p.Efforts(model); len(levels) > 0 {
		return levels
	}
	if geminiGeneration(strings.ToLower(model)) >= 4 {
		return gemini4Levels
	}
	return gemini3Levels
}

// withFields sets top-level fields, keeping every other field as it was.
func withFields(body []byte, fields map[string]any) []byte {
	out, _ := withFieldsSet(body, fields)
	return out
}

// withFieldsSet is withFields, saying whether it wrote them: body as it was
// and false when it isn't an object or a field can't be encoded.
func withFieldsSet(body []byte, fields map[string]any) ([]byte, bool) {
	top, ok := fieldsSet(fields)
	if !ok {
		return body, false
	}
	out, ok := tidyBody(body, top, false) // <, > and & as the agent wrote them
	if !ok {
		return body, false
	}
	return out, true
}

// asCompletionTokens asks a chat request's reply length as
// max_completion_tokens in place of max_tokens, as Bedrock's OpenAI
// endpoint takes it: its GPT models turn max_tokens away (#176).
func asCompletionTokens(body []byte) []byte {
	if !bodyHas(body, `"max_tokens"`) {
		return body
	}
	n, found, _ := topMember(body, "max_tokens")
	if !found {
		return body
	}
	top := &tidyTop{drop: []string{"max_tokens"}}
	if _, has, _ := topMember(body, "max_completion_tokens"); !has {
		top.put("max_completion_tokens", appendSortedJSON(nil, n))
	}
	out, ok := tidyBody(body, top, true)
	if !ok {
		return body
	}
	return out
}

// withoutFields drops fields the vendor refuses to see: Qoder asks every
// model for Qwen's enable_thinking, which OpenAI turns away as an
// unrecognized argument. A body with none of them is returned as it is: a
// conversation can say "model" in every message (a Gemini reply's role)
// and have no such field.
func withoutFields(body []byte, fields ...string) []byte {
	found := false
	for _, f := range fields {
		if bodyHas(body, `"`+f+`"`) {
			_, has, ok := topMember(body, f)
			found = found || has || !ok
		}
	}
	if !found {
		return body
	}
	out, ok := tidyBody(body, &tidyTop{drop: fields}, true)
	if !ok {
		return body
	}
	return out
}

// keepsLoneNone is whether p is sent the lone tool_choice "none" a
// request that turned tools off with none declared keeps (#3110): only the
// Grok plugin, which reads it and leaves it out before Grok itself.
func keepsLoneNone(p provider.Provider) bool {
	return p.PluginProvider() == "grok" && !refusesLoneToolChoice(p)
}

// refusesLoneToolChoice is whether p's Responses API turns away a
// tool_choice with no tools beside it: xAI's, and Copilot's /responses in
// front of it for Grok (#378).
func refusesLoneToolChoice(p provider.Provider) bool {
	return p.VendorHost() == "api.x.ai" || p.Account != nil && p.Account.Agent == "copilot"
}

// withoutLoneToolChoice leaves out a tool_choice sent with no tools; with
// none to choose from it says nothing.
func withoutLoneToolChoice(body []byte) []byte {
	if !bodyHas(body, `"tool_choice"`) {
		return body
	}
	var q struct {
		Tools []json.RawMessage `json:"tools"`
	}
	if decodeJSON(body, &q) != nil || len(q.Tools) > 0 {
		return body
	}
	return withoutFields(body, "tool_choice")
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false) // a vendor's <, > and & as it wrote them (#260)
	enc.Encode(v)
}

// streamError writes an error as an event of the client's stream, its
// headers already sent. Wherever the protocol says a model with it (Chat's
// first chunk, Anthropic's message_start, Responses' response.created and
// the events after it), it is model, the one the agent asked for (#3728).
func streamError(w http.ResponseWriter, proto provider.Protocol, model string, status int, msg string) {
	sw := newSSEWriter(w)
	sw.begun = true
	ev := Event{Kind: KError, Text: msg, Status: status}
	if tooLong(status, msg) {
		ev.Code = "context_length_exceeded"
	}
	makeEncoder(proto, sw, &Request{Model: model}).event(ev)
}

const failOverloaded = "overloaded"

func (e *errorText) failureLabel(c *candidate, status int, kind string) string {
	switch kind {
	case "insufficient_quota":
		return failCredit
	case "context_length_exceeded":
		return failOverflow
	}
	if status == 529 || e.vendorOverloaded(status) {
		return failOverloaded
	}
	if legalRefused(status, e.words) {
		return failRefused
	}
	if promptRefused(status, e.raw) {
		return failPrompt
	}
	return e.failureOf(c, status)
}

// writeForwardError writes a transport or local host error returned by
// s.forward / s.forwardTranslated. A plugin host out of slots
// (plugin.ErrTooManyCalls, #10946) or without its Bun yet
// (plugin.BunNotReadyError, #11615) returns 503 Service Unavailable saying
// so instead of 502 Bad Gateway blaming the provider.
func writeForwardError(w http.ResponseWriter, proto provider.Protocol, p provider.Provider, err error) (int, string) {
	if pluginHostErr(err) {
		msg := err.Error()
		return writeError(w, proto, http.StatusServiceUnavailable, msg), msg
	}
	msg := err.Error()
	return writeError(w, proto, http.StatusBadGateway, nameOnce(p, msg)), msg
}

// saidOverloaded says a failure is the vendor too busy for the request:
// a 529, or a 5xx whose words say overloaded, but for a CDN's guess at
// the server behind it (originGuess).
func saidOverloaded(status int, msg string) bool {
	return status == 529 || (status >= 500 && strings.Contains(strings.ToLower(originGuess.ReplaceAllString(msg, "")), "overloaded"))
}

// saysSpent says a failure of status told as msg is an allowance or a credit
// used up, which asking again doesn't bring back.
func saysSpent(status int, msg string) bool {
	why := failure(status, []byte(msg))
	return why == failQuota || why == failCredit
}

func writeError(w http.ResponseWriter, proto provider.Protocol, status int, msg string) int {
	return writeErrorSaid(w, proto, status, msg, nil, nil)
}

// writeVendorError answers a vendor's error status in the client's own
// shape, as writeError does, keeping the code and param the vendor named
// (an OpenAI-shaped error's strings) for a client of OpenAI's shape: the
// ChatGPT backend's invalid_access_program on access_programs.cyber
// (magpie-releases#18) reaches the agent as the backend said it.
func writeVendorError(w http.ResponseWriter, proto provider.Protocol, status int, msg string, body []byte) int {
	var code, param any
	if e := topGet(body, "error"); e.IsObject() {
		if c := e.Get("code"); c.Type == gjson.String && c.String() != "" {
			code = c.String()
		}
		if p := e.Get("param"); p.Type == gjson.String && p.String() != "" {
			param = p.String()
		}
	}
	return writeErrorSaid(w, proto, status, msg, code, param)
}

// requestBytesHint is what a 413 is told: a cap on the request's bytes.
const requestBytesHint = "This is a request-body byte limit, not the model's context: compact the conversation (/compact in Codex or Claude Code), or start a new one with a short summary; fewer images or smaller tool results also help."

// writeErrorSaid is writeError with the code and param an OpenAI-shaped
// answer names, nil for none.
func writeErrorSaid(w http.ResponseWriter, proto provider.Protocol, status int, msg string, code, param any) int {
	typ := errorTypeFor(status)
	if tooLong(status, msg) {
		// said the way the client's own API says it, so the agent
		// compacts the conversation and tries again rather than stopping
		status, typ, code = 400, "invalid_request_error", "context_length_exceeded"
		if proto == provider.Anthropic && !strings.Contains(strings.ToLower(msg), "prompt is too long") {
			msg = "prompt is too long: " + msg
		}
	}
	if status == http.StatusRequestEntityTooLarge {
		if !strings.Contains(msg, requestBytesHint) {
			msg += " — " + requestBytesHint
		}
	}
	return writeErrorAs(w, proto, status, typ, msg, code, param)
}

// streamErrorType is the type an Anthropic- or Chat-shaped error event
// magpie writes into a stream names for ev: the one errorTypeFor names
// for the status the upstream's error stood for, as a client answered
// with that status would be told. Every error went as api_error, so an
// upstream's overload or rate limit, translated, was an error of no kind
// to the agent, where the same error relayed said overloaded_error or
// rate_limit_error (#9421). A refusal, its Code its own, stays
// api_error; a 413 that is no context overflow is request_too_large, as
// a 413 JSON body is (writeErrorSaid).
func streamErrorType(ev Event) string {
	if ev.Status == http.StatusRequestEntityTooLarge && ev.Code != "context_length_exceeded" {
		return "request_too_large"
	}
	if ev.Code != "" || ev.Status == 0 {
		return "api_error"
	}
	return errorTypeFor(ev.Status)
}

func responsesCodeFor(status int, msg string) string {
	switch {
	case tooLong(status, msg):
		return "context_length_exceeded"
	case status == http.StatusRequestEntityTooLarge:
		return "request_too_large"
	case saidOverloaded(status, msg):
		return "server_is_overloaded"
	case (status == http.StatusTooManyRequests || status >= 500) && saysSpent(status, msg):
		return "insufficient_quota"
	case status == http.StatusTooManyRequests:
		return "rate_limit_exceeded"
	case status == http.StatusPaymentRequired:
		return "insufficient_quota"
	case status == http.StatusBadRequest:
		return "invalid_prompt"
	}
	return "server_error"
}

// errorTypeFor is the error type an OpenAI- or Anthropic-shaped answer
// names for status.
func errorTypeFor(status int) string {
	typ := "api_error"
	switch {
	case status == 400:
		typ = "invalid_request_error"
	case status == 401:
		typ = "authentication_error"
	case status == 403:
		typ = "permission_error"
	case status == 404:
		typ = "not_found_error"
	case status == 413:
		// Anthropic's own type, in every shape: pi (overflow.ts) compacts
		// and tries once more on it, and an OpenAI-shaped api_error left
		// it stopped (@wilsonxuuuu on X)
		typ = "request_too_large"
	case status == 429:
		typ = "rate_limit_error"
	case status == 529:
		typ = "overloaded_error"
	}
	return typ
}

// writeErrorAs writes an error in proto's shape, as said: nothing in it
// is read again or changed.
func writeErrorAs(w http.ResponseWriter, proto provider.Protocol, status int, typ, msg string, code, param any) int {
	var v any
	switch proto {
	case provider.Anthropic:
		e := map[string]any{"type": typ, "message": msg}
		if code != nil {
			e["code"] = code
		}
		if param != nil {
			e["param"] = param
		}
		v = map[string]any{"type": "error", "error": e}
	case provider.Gemini:
		v = map[string]any{"error": map[string]any{"code": status, "message": msg, "status": geminiStatus(status)}}
	default:
		v = map[string]any{"error": map[string]any{"message": msg, "type": typ, "code": code, "param": param}}
	}
	writeJSON(w, status, v)
	return status
}

// geminiStatus is the google.rpc.Code status a Gemini client is told an
// HTTP code's error with, as Google's HTTP mapping gives it: ABORTED for
// 409, which ALREADY_EXISTS shares, INVALID_ARGUMENT for 422, which no
// status has, and "UNKNOWN" for a code it doesn't map.
func geminiStatus(code int) string {
	return cmp.Or(map[int]string{400: "INVALID_ARGUMENT", 401: "UNAUTHENTICATED", 403: "PERMISSION_DENIED", 404: "NOT_FOUND",
		408: "DEADLINE_EXCEEDED", 409: "ABORTED", 413: "INVALID_ARGUMENT", 422: "INVALID_ARGUMENT", 429: "RESOURCE_EXHAUSTED",
		499: "CANCELLED", 500: "INTERNAL", 501: "UNIMPLEMENTED", 502: "UNAVAILABLE", 503: "UNAVAILABLE", 504: "DEADLINE_EXCEEDED",
		529: "UNAVAILABLE"}[code], "UNKNOWN")
}

// tooLongRe matches how vendors say a request is more than the model's
// context holds: OpenAI's context_length_exceeded, Anthropic's "prompt is
// too long", Volcengine's "Input exceeds the context limit", "maximum
// context length", "context window"… and the second line, as pi
// (packages/ai/src/utils/overflow.ts) collected them: Gemini's
// "input token count … exceeds the maximum",
// xAI's "maximum prompt length is", Groq's "reduce the length of the
// messages", OpenRouter's "maximum allowed input length", Together's
// "longer than the model's context length" or, without the 's, "longer
// than the model context length" (#4040, easyrev), llama.cpp's "available
// context size", LM Studio's "greater than the context length", Copilot's
// "prompt token count of", MiniMax's "context window exceeds limit",
// Kimi's "exceeded model token limit", DS4's "configured context size",
// z.ai's "Prompt too long" / "Prompt exceeds max length" and
// model_context_window_exceeded, Ollama's "exceeded max context length",
// DashScope's "Range of input length should be", "token limit exceeded",
// a relay's own cap on one request's input, "Input token exceed the limit"
// (#2445: B.ai, under the model's window, which another member holds).
// "Context window is full" is how Kiro-backed relays (kiro.rs,
// kiro2claude) say Kiro's CONTENT_LENGTH_EXCEEDS_THRESHOLD, a 400
// (ergou0954_54426 on Discord, through a new-api relay).
// Huawei CodeArts (ModelArts' InferHub, InferHub.ModelArts.81001.400) says
// it two ways: "Prompt length exceeds: the prompt length 1614992 must less
// than the maximum input length 1044480" (鸭神0.0 on Discord, DeepSeek
// Harness) and "input token limit is 1048576 (InferHub.ModelArts.81001.400)"
// (#7495, Codex). The first is matched as a prompt's length against the
// maximum input length, so a field's length or the reply's is not taken;
// the second only with InferHub's code after it, as a day's allowance is
// said "input token limit" too.
// The third line is Chinese that names the input rather than the context
// (#4420, MYCF711): a group member's 400 "内容太长了，请精简输入或开启新对话",
// z.ai's code 1261 "Prompt 超长", iFlytek Spark's 10907 "token数量超过上限。
// 对话历史+问题的字数太多，需要精简输入", and "输入长度超过限制" /
// "输入内容超过模型最大token数". Each names what was sent (内容, 输入,
// 提示词, prompt…) beside its length, so "名称超出最大长度" (a field) or
// "输出过长" (the reply) isn't taken; bare "token数量超过上限" isn't either,
// as a day's allowance is said so too.
var tooLongRe = lazyre.New(`(?i)context_length_exceeded|prompt is too long|input is too long|(exceeds?|exceeded|over|beyond)( the)?( model'?s?)?( maximum)? context|context (length|limit|window) (exceeded|is exceeded)|context (window )?(is )?full\b|maximum context length|too many (input |prompt )?tokens|上下文(长度)?(超|过长)|超(过|出)(了)?(模型)?(的)?(最大)?上下文` +
	`|input token count.*exceeds the maximum|maximum prompt length is \d|reduce the length of the messages|maximum allowed input length|longer than the model'?s? context length|available context size|greater than the context length|prompt token count of [\d,]+ exceeds the limit|context window exceeds limit|exceeded model token limit|configured context size|prompt too long|prompt exceeds max length|context_window_exceeded|exceeded (max |maximum )?context length|range of input length should be|token limit exceeded|input tokens? (count )?(exceeds?|exceeded) (the )?(max(imum)? )?limit|prompt length (of )?\d+ (must (be )?less than|exceeds?|is (greater|more|larger) than) (the )?max(imum)? input length|\binput token limit is \d+ \(InferHub\.` +
	`|(内容|输入|文本|提示词?|prompt|问题|对话|消息)(内容|文本)?(长度)?\s*(太长|过长|超长)|字数(太多|过多)` +
	`|(内容|输入|文本|提示词?|prompt|问题|对话|消息)[^，。,.;；!！]{0,12}超(过|出)[^，。,.;；!！]{0,12}(长度|token|令牌|字数)` +
	`|(输入|提示词?|prompt)\s*的?\s*(长度|token|令牌|字数)[^，。,.;；!！]{0,8}超(过|出)`)

// overflowed says a refused request was too long for the model — a
// request error (400, 413, 422) whose words say so.
func overflowed(status int, words []byte) bool {
	return (status == 400 || status == 413 || status == 422) && tooLong(status, string(words))
}

// tooLong is whether a vendor's error says the conversation no longer
// fits. One about max_tokens is left alone: the reply's allowance, not
// the conversation, is what is too big there, and compacting won't help.
// Nor is a rate limit, however it counts ("Too many tokens, please wait",
// Bedrock's; "tokens per minute"): told the prompt is too long, Claude Code
// compacts, and again after the next one, until it gives up as thrashing.
func tooLong(status int, msg string) bool {
	if status < 400 || status >= 500 || status == http.StatusTooManyRequests {
		return false
	}
	m := strings.ToLower(msg)
	if strings.Contains(m, "max_tokens") || strings.Contains(m, "max_output_tokens") || strings.Contains(m, "max_completion_tokens") {
		return false
	}
	if paceWords.MatchString(msg) {
		return false
	}
	return tooLongRe.MatchString(msg)
}

// paceWords say a limit on how fast or how much, not on one prompt's size,
// in Chinese too (#4420): "内容太长，已达到速率限制" is the momentary cap.
var paceWords = lazyre.New(`(?i)rate.?limit|per (minute|hour|day)|\bTP[MD]\b|please wait|try again later|throttl|速率|频繁|频率|限流|并发|每(秒|分钟|小时|天|日)|稍后(再试|重试)`)
