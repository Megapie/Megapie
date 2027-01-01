package gateway

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"

	"github.com/yetone/magpie/internal/provider"
	"time"
)

// AlphaSearchPath is where Codex's own web search, its web.run tool, goes:
// "alpha/search" under the model provider's base URL, so /v1/alpha/search
// on magpie's provider and CodexPath+"/alpha/search" when Codex is signed in
// to ChatGPT. Codex offers web.run since 0.143 for a provider that sends
// x-openai-actor-authorization, as magpie's does, on a model whose catalog
// entry says use_responses_lite, as a ChatGPT account's do in magpie
// (codexcat copies Codex's own entry). Unanswered, the 404 ended the turn:
// Codex takes any failure of web.run as fatal (anton on Discord).
const AlphaSearchPath = "/alpha/search"

func (s *Server) alphaSearch(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readRequestBody(w, r, provider.Responses, 0)
	if !ok {
		return
	}
	s.alphaSearchBody(w, r, body)
}

func (s *Server) alphaSearchBody(w http.ResponseWriter, r *http.Request, body []byte) {
	body, names, err := requestModel(body)
	if err != nil {
		writeError(w, provider.Responses, http.StatusBadRequest, err.Error())
		return
	}
	caller := callerOf(r)
	call := &Call{Time: time.Now(), From: provider.Responses, To: provider.Responses, Model: names.client, Agent: caller.agent, Via: caller.via, Kind: "web_search"}
	side, denied := s.searchRoute(w, r, call, names.route, body)
	if denied != nil {
		writeError(w, provider.Responses, denied.status, denied.message)
		return
	}
	if side == nil {
		writeError(w, provider.Responses, http.StatusBadGateway, "no connected provider supports native web search for this model")
		return
	}
	last, reply := askSide(r.Context(), side, func(ctx context.Context, c *candidate) sideReply[bool] {
		return s.alphaSearchOn(ctx, w, r, body, c)
	})
	if reply.err != nil && !reply.value && r.Context().Err() == nil {
		side.writeError(w)
	}
	side.record(&last, nil)
}

func upstreamSearches(p provider.Provider) bool {
	return p.Account == nil && !p.IsPlugin() && p.Searches && p.Base(provider.Responses) != ""
}

// A Codex search follows the same group permissions and account restrictions
// as a turn. Only providers with native search can serve it.
func (s *Server) searchRoute(w http.ResponseWriter, r *http.Request, call *Call, model string, body []byte) (*sideRoute, *modelRefusal) {
	route := requestedModel(agentOf(r), model)
	route.id = s.Agents.modelOrGroup(r, route.agent, route.id)
	var p provider.Provider
	var bare string
	g, ms, group := provider.FindGroup(route.id)
	if group {
		r = heldByGroup(r, g)
	} else {
		var ok bool
		var denied *modelRefusal
		bare, ok, denied = route.resolve(r, &p, false)
		if !ok || denied != nil {
			return nil, denied
		}
	}
	who, held, denied := route.checkKey(w, r, &p, bare, g, ms)
	if denied != nil {
		return nil, denied
	}
	var ref *GroupRef
	var cs []candidate
	var pl planned
	if group {
		ref = groupRef(g, ms)
		if held {
			allowed := who.AllowedMembers(&g, ms)
			if len(allowed) == 0 {
				status, msg := keyGroupRefusal(w, who, model, ms)
				return nil, &modelRefusal{status, "no allowed search model", msg}
			}
			ms = allowed
		}
		cs, pl = s.planGroup(g, ms, provider.Responses)
	} else {
		if p.Account != nil && p.Account.Agent == "codex" {
			p = p.Alone()
		}
		cs, pl = s.plan(p, bare, provider.Responses)
	}
	if held || len(who.Accounts) > 0 {
		var blocked bool
		cs, pl, blocked = allowedCandidates(who, cs, pl, ms)
		if blocked {
			return nil, &modelRefusal{http.StatusForbidden, "no allowed search account", keyAccountsError(who, model)}
		}
	}
	cs, pl, local, denied := route.allowedHere(r, cs, pl)
	if denied != nil || len(cs) == 0 {
		return nil, denied
	}
	sr := &sideRoute{s: s, r: r, call: call, members: ms, skipped: passedOver(local), maySwitch: ref != nil}
	if denied := sr.begin(w, cs, pl, ref, body); denied != nil {
		return nil, denied
	}
	return sr, nil
}

func (s *Server) alphaSearchOn(ctx context.Context, w http.ResponseWriter, r *http.Request, body []byte, c *candidate) sideReply[bool] {
	on, model := &c.p, c.model
	failed := func(err error) sideReply[bool] {
		return sideReply[bool]{status: http.StatusBadGateway, err: mediaError(on, err)}
	}
	base := provider.CodexBase
	if on.Account == nil {
		base = on.Base(provider.Responses)
	}
	ctx = on.Via(ctx)
	// the level Codex may name beside the search, within the calling
	// key's (key_levels.go)
	asked := s.namedWithinKeyLevels(r.Context(), body, *on, model)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+AlphaSearchPath, bytes.NewReader(withModel(asked, model)))
	if err != nil {
		return failed(err)
	}
	for k, vs := range r.Header {
		if codexHeader(k) {
			req.Header[k] = vs
		}
	}
	if on.Account != nil {
		// the model searched on, as the body names it
		provider.CodexTurnModelHeader(req.Header, req.URL.Path, model)
	} else {
		// a relay is asked as Codex asks it: its originator, and its
		// User-Agent where the provider passes it on
		if o := r.Header.Get("originator"); o != "" {
			req.Header.Set("originator", o)
		}
		req.Header.Set("User-Agent", userAgentFor(*on, r.Header.Get("User-Agent")))
		orcaAsTUI(req.Header)
	}
	req.Header.Set("Content-Type", "application/json")
	// a nil body: the search is answered in JSON, not streamed
	if err := on.Sign(ctx, req, provider.Responses, nil); err != nil {
		return failed(err)
	}
	// a sign-in its vendor revoked isn't sent again (#1793)
	if why, revoked := provider.RevokedSignIn(on.Account, req); revoked {
		return failed(errors.New(why))
	}
	res, err := s.sendSide(on, req)
	if err != nil {
		return failed(err)
	}
	defer res.Body.Close()
	noteSignIn(ctx, on.Account, req, res)
	if res.StatusCode < 200 || res.StatusCode > 299 {
		return sideReply[bool]{status: res.StatusCode, err: errors.New(res.Status)}
	}
	relayHeaders(w.Header(), res, hopHeader)
	w.WriteHeader(res.StatusCode)
	_, err = io.Copy(w, res.Body)
	return sideReply[bool]{status: res.StatusCode, value: true, err: mediaError(on, err)}
}
