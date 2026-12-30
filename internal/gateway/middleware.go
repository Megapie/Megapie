package gateway

import (
	"bytes"
	"context"
	"net/http"
	"slices"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

func (s *Server) serveAgent(w http.ResponseWriter, r *http.Request, from provider.Protocol, body []byte, clientModel string) {
	withGatewaySession(w, r)
	// what came in, for the agent's request kept as it came: changed
	// below (a hook, a middleware, a held conversation), it goes as
	// changed (plugin_as_sent.go)
	entering := body
	r = agentTurn(r)
	// a Responses request naming the response it follows is given the
	// conversation whole before anything reads it (prev_response.go)
	w, r, body, kept := previousResponse(w, r, from, body)
	defer kept()
	if id := keptTurnLost(r); id != "" {
		// another magpie's delta after a turn this one doesn't hold:
		// it sends the conversation whole (remote_delta.go)
		writePrevNotFound(w, id)
		return
	}
	// a conversation going round one tool call has the model told so, and
	// is answered here when it goes on after that, before anything of it
	// is asked of a hook, a middleware or a provider
	body, stopped := s.toolLoopGuard(w, r, from, body)
	if stopped {
		return
	}
	w, body, hooked := gatewayHooks(w, r, from, body)
	defer hooked()
	if !bytes.Equal(body, entering) {
		r = dropAsSent(r)
	}
	// A hook can change the route. The client still knows its own name.
	s.serveModel(w, r, from, body, modelNames{client: clientModel, route: modelOf(body)})
}

func ownAsk(ctx context.Context) context.Context {
	return context.WithValue(ctx, agentTurnKey{}, false)
}

// gatewayHooks runs the asynchronous request hooks (OpenCode plugins'
// gateway entries, in the plugin host) on an agent's request: the body they
// leave is the one served, and they see the reply the agent got once it is
// whole. With no hook it is the request as it came.
func gatewayHooks(w http.ResponseWriter, r *http.Request, from provider.Protocol, body []byte) (http.ResponseWriter, []byte, func()) {
	if !plugin.HasGateway() {
		return w, body, func() {}
	}
	info := plugin.GatewayContext{Valid: jsonValid(body), Origin: gatewayOrigin(r), Protocol: string(from), Model: modelOf(body), Stream: streamOf(body), Path: r.URL.Path, Agent: agentOf(r), Session: sessionOf(r.Header), Kind: hookKind(r, agentOf(r)), Caller: pluginCaller(r.Context()), Key: hookKey(r)}
	info.Cwd, info.Query = hookSaid(from, body)
	// the plugin host, started for it if need be: a wait magpie knows of
	// before a route is begun (unrouted.go)
	waited := noteWait(r.Context(), "plugin hooks")
	run := plugin.GatewayBegin(r.Context(), body, info)
	waited()
	if run == nil {
		return w, body, func() {}
	}
	if run.Quiet {
		// no hook reads the reply: it is neither kept nor decoded, and the
		// run is closed when the request ends
		return w, run.Body, func() { run.Finish(r.Context(), nil, false) }
	}
	w, done := gatewayResponse(w, r, from, run.Body, run)
	return w, run.Body, func() { done(); run.Close() }
}

// hookSaid is the folder a request's agent works in and what the user said
// last, as the hooks are told them. They were read from a parse of the
// whole conversation, made for these two on every request while a plugin
// had a hook; the facts, which the gateway asks for as well, have both
// from the messages since the last request's. Words too long to keep with
// them are still read so.
func hookSaid(from provider.Protocol, body []byte) (cwd, query string) {
	f := factsOf(from, body)
	if !f.wordy {
		return f.dir, f.asked
	}
	p := parsedOf(from, body, true, false)
	return p.cwd, p.query
}

// gatewayQuery uses the same user-authored words as routing, excluding
// agent context, tool results and images. Tool-only increments have none.
func gatewayQuery(req *Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role != "user" {
			continue
		}
		if query := userSaid(m); query != "" {
			return query
		}
	}
	return ""
}

// hookKey names the gateway key r authenticated with to the hooks: id and
// name only, never the secret; nil when no key did.
func hookKey(r *http.Request) *plugin.GatewayKey {
	who := access.Caller(r.Context())
	if who.KeyID == "" {
		return nil
	}
	return &plugin.GatewayKey{ID: who.KeyID, Name: who.KeyName}
}

// gatewayOrigin exposes provenance, never credentials or peer addresses.
// Forwarded traffic remains remote even when the administrator trusts its
// proxy for authentication: that trust does not establish conversation ownership.
//
// The sharing key magpie made itself is "magpie-key" only when it comes
// from this computer (ownComputer): that is where magpie writes it into
// the owner's own agents. The same key is listed under Gateway keys with
// a Copy button and offered to connect other computers, so it can be in a
// friend's hands too, and from anywhere else it stays "gateway-key", as
// every other gateway key does — one the owner made for someone else, a
// value a user brought, or one that didn't authenticate. A plugin can then
// serve the owner's own agents without serving a friend's key
// (plugins#526). Plugins that trust only "local" see both as not local.
func gatewayOrigin(r *http.Request) string {
	if who := access.Caller(r.Context()); who.KeyID != "" && who.Default && ownComputer(r) {
		return "magpie-key"
	} else if who.KeyID != "" || managedKey(r) {
		return "gateway-key"
	}
	if local(r) && !forwarded(r) {
		return "local"
	}
	return "remote"
}

func forwarded(r *http.Request) bool {
	return slices.ContainsFunc(forwardHeaders, func(h string) bool { return r.Header.Get(h) != "" })
}

// ownComputer: r's connection was made on this computer, where magpie
// writes the sharing key into agents (agent.keyAt): loopback
// or one of this computer's own addresses (an agent calling MAGPIE_ADDR
// beyond loopback). Never a request with forwarding headers, a trusted proxy's
// included, nor one through magpie web's page port.
func ownComputer(r *http.Request) bool {
	if forwarded(r) || viaPagePort(r) {
		return false
	}
	if local(r) {
		return true
	}
	a, ok := peerAddr(r)
	if !ok {
		return false
	}
	return ownAddr(a)
}

// hookKind is the kind a request tells an async hook: "subagent" when the
// client names one (Claude Code's x-claude-code-agent-id; Codex's
// collab_spawn in x-openai-subagent), else "". Only what the client sends
// counts, never the prompt or a tool call in the history, so the main
// conversation after a subagent is not marked.
func hookKind(r *http.Request, agent string) string {
	if subOf(r.Header) != "" {
		return "subagent"
	}
	if (agent == "codex" || fromCodex(r.Header)) && usage.PurposeOf(callKind(r.Header)) == "kind:collab_spawn" {
		return "subagent"
	}
	return ""
}

// agentTurnKey marks a request an agent sent (serveAgent, count_tokens,
// a Codex turn on its own sign-in), the ones the user's route for masked
// requests is for (maskRouteFor); magpie's own asks made on an agent's
// context take it off (ownAsk).
type agentTurnKey struct{}

func agentTurn(r *http.Request) *http.Request {
	return r.WithContext(context.WithValue(r.Context(), agentTurnKey{}, true))
}
