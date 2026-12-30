package gateway

import (
	"bytes"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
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
	ts, denied := s.searchTargets(w, r, names.route)
	if denied != nil {
		writeError(w, provider.Responses, denied.status, denied.message)
		return
	}
	if len(ts) == 0 {
		writeError(w, provider.Responses, http.StatusBadGateway, "no connected provider supports native web search for this model")
		return
	}
	if answered, why := s.alphaSearchOn(w, r, body, ts); !answered {
		log.Printf("web search on %s for %s: %s", ts[0].p.Name, names.client, why)
		writeError(w, provider.Responses, http.StatusBadGateway, why)
	}
}

func upstreamSearches(p provider.Provider) bool {
	return p.Account == nil && !p.IsPlugin() && p.Searches && p.Base(provider.Responses) != ""
}

// A Codex search follows the same group permissions and account restrictions
// as a turn. Only providers with native search can serve it.
func (s *Server) searchTargets(w http.ResponseWriter, r *http.Request, model string) ([]candidate, *modelRefusal) {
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
	chatGPT := p.Account != nil && p.Account.Agent == "codex"
	var cs []candidate
	var pl planned
	if group {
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
		if chatGPT {
			p = p.Alone()
		}
		cs, pl = s.plan(p, bare, provider.Responses)
	}
	if held || len(who.Accounts) > 0 {
		var blocked bool
		cs, _, blocked = allowedCandidates(who, cs, pl, ms)
		if blocked {
			return nil, &modelRefusal{http.StatusForbidden, "no allowed search account", keyAccountsError(who, model)}
		}
	}
	if chatGPT || len(cs) == 0 {
		return cs, nil
	}
	// A relay without native search cannot delegate the query to a different provider.
	if !upstreamSearches(cs[0].p) {
		return nil, nil
	}
	return lessThose(cs, func(c *candidate) bool { return !upstreamSearches(c.p) }), nil
}

func (s *Server) alphaSearchOn(w http.ResponseWriter, r *http.Request, body []byte, ts []candidate) (bool, string) {
	start := time.Now()
	var errs []string
	for i := range ts {
		on, model := &ts[i].p, ts[i].model
		base := provider.CodexBase
		if on.Account == nil {
			base = on.Base(provider.Responses)
		}
		failed := func(reason string) {
			name := on.Name
			if on.Account != nil {
				name = codexWho(refusalNames(access.Caller(r.Context())), "", on)
			}
			errs = append(errs, name+": "+reason)
		}
		ctx := on.Via(r.Context())
		// the level Codex may name beside the search, within the calling
		// key's (key_levels.go)
		asked := s.namedWithinKeyLevels(r.Context(), body, *on, model)
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+AlphaSearchPath, bytes.NewReader(withModel(asked, model)))
		if err != nil {
			failed(err.Error())
			continue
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
			failed(err.Error())
			continue
		}
		// a sign-in its vendor revoked isn't sent again (#1793)
		if why, revoked := provider.RevokedSignIn(on.Account, req); revoked {
			failed(why)
			continue
		}
		res, err := on.Transport(s.client).Do(req)
		if err != nil {
			if r.Context().Err() != nil {
				return true, ""
			}
			failed(err.Error())
			continue
		}
		noteSignIn(ctx, on.Account, req, res)
		c := Call{Time: start, From: provider.Responses, To: provider.Responses, Model: model, Provider: on.ID,
			Agent: callerOf(r).agent, Via: callerOf(r).via, Kind: "web_search", Status: res.StatusCode}
		if res.StatusCode < 200 || res.StatusCode > 299 {
			msg, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
			res.Body.Close()
			failed(res.Status + ": " + strings.TrimSpace(string(msg)))
			c.Millis, c.Error = time.Since(start).Milliseconds(), res.Status
			s.record(c)
			continue
		}
		relayHeaders(w.Header(), res, hopHeader)
		w.WriteHeader(res.StatusCode)
		io.Copy(w, res.Body)
		res.Body.Close()
		c.Millis = time.Since(start).Milliseconds()
		s.record(c)
		return true, ""
	}
	return false, strings.Join(errs, "; ")
}
