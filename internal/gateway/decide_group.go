package gateway

// A decision group (provider/decide_group.go) is asked at /v1/systemone as
// a chat group is asked a conversation (ARNO on Discord: 给decision模型也加
// 上group功能): "group/<id>", or the group's id or name, goes to its models'
// keys and accounts in the group's routing order, and one that fails as a
// chat request would fail over (retryable) rests, the next asked, each try
// in the routing log.

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// decisionGroupOf is the decision group a System One request's model names:
// "group/<id>", or a group's id or name as GroupFor takes it. ok is false
// when it names none, and the model goes to RouteDecider; err is said to
// the caller when it names a group System One can't ask (a chat group, or
// one switched off or gone), with its status.
func decisionGroupOf(asked string) (g provider.Group, ms []provider.Member, ok bool, status int, err error) {
	ref := strings.TrimSpace(asked)
	explicit := provider.IsGroupRef(ref)
	if !explicit {
		gid, found := provider.GroupFor(ref)
		if !found {
			return g, nil, false, 0, nil
		}
		ref = gid
	}
	g, ms, found := provider.FindGroup(ref)
	if !found {
		if !explicit {
			return g, nil, false, 0, nil
		}
		if off, isOff := provider.DisabledGroup(ref); isOff {
			return g, nil, false, http.StatusNotFound, fmt.Errorf("the routing group %s is switched off in MegaPie, so %q is not served; switch it on again on MegaPie's Routing page to use it", off.Name, asked)
		}
		return g, nil, false, http.StatusNotFound, fmt.Errorf("MegaPie has no routing group %q", strings.TrimPrefix(ref, provider.GroupPrefix))
	}
	if !g.Decides() {
		if !explicit {
			return provider.Group{}, nil, false, 0, nil // a chat group by that name: a model of it may still be one
		}
		return g, nil, false, http.StatusBadRequest, fmt.Errorf("the routing group %s holds models that hold conversations; System One asks a group of decision models, or a decision model as \"provider/model\"", g.Name)
	}
	return g, ms, true, 0, nil
}

func decisionModels(ms []provider.Member) []provider.Member {
	return slices.DeleteFunc(slices.Clone(ms), func(m provider.Member) bool { return !m.Provider.DecidesModel(m.Model) })
}

func decisionMembers(g provider.Group, ms []provider.Member, audio bool) ([]provider.Member, int, string) {
	// a request with audio asks only the members that read it (#7790)
	if audio {
		ms = slices.DeleteFunc(slices.Clone(ms), func(m provider.Member) bool { return !(systemOneTarget{m.Provider, m.Model}).takesAudio() })
		if len(ms) == 0 {
			return nil, http.StatusBadRequest, fmt.Sprintf("no decision model of the group %s can take audio: MegaPie's System One carries \"audio\" only to Google's decision models (gemini-decision-2, gemini-decision-1), Cloudflare's Clef Omni and another MegaPie. Add one to the group, or send the request without audio", g.Name)
		}
	}
	ms = decisionModels(ms)
	if len(ms) == 0 {
		return nil, http.StatusNotFound, fmt.Sprintf("no decision model of the group %s can be asked now: their providers are switched off or gone", g.Name)
	}
	return ms, 0, ""
}

func (s *Server) decideFailed(c *candidate, status int, header http.Header, raw []byte) (string, *Rest, bool) {
	r := c.sideFailure(status, raw)
	if r == nil {
		return "", nil, false
	}
	if _, refused := policyRefusal(r.body); refused {
		return failRefused, nil, true
	}
	if !r.retryable || r.listedOnly || shapeRefused(status, r.words) || promptRefused(status, r.body) ||
		protectionRefused(status, r.body) || zdrRefused(status, r.body) || retentionRefused(status, r.words) {
		return r.failureOf(c, status), nil, r.retryable
	}
	rest := s.restAfterMarked(*c, status, header, r.errorText, provider.SharedPoolLimit(r.body))
	return rest.Why, &rest, true
}

// decideKeys are a decision provider's keys or accounts that may be asked
// model, in its own routing's order (Smart, In order, In turn…), those
// resting after a failure behind the rest — planned as a chat's are, its
// fallbacks left out: a provider of several keys asked by itself at
// /v1/systemone fails over among them as a
// decision group's members do (fflake33 on Discord: a TypeSafe Jev key
// out of quota was asked on every turn, the next never).
func (s *Server) decideKeys(p provider.Provider, model string, accounts *access.Identity) ([]candidate, planned) {
	p = p.Alone()
	cs, pl := planFor(&p, model, provider.Chat, planned{decides: true, accounts: accounts})
	// an OpenAI key's gpt-6-luna is asked at OpenAI's Decisions API: each of its keys there
	for i := range cs {
		if d, ok := cs[i].p.OpenAIDecider(cs[i].model); ok {
			cs[i].p = d
		}
	}
	// a key on another of its preset's plans is asked at that plan's
	// endpoints, where there may be no System One (Volcengine's Coding
	// Plan beside its pay as you go): never there
	return candsWithout(cs, pl, func(c *candidate) bool { return !c.p.Decides() })
}

// A System One reply retains its vendor's status and error body, a key
// repeated in it masked.
func (s *Server) serveDecideTries(w http.ResponseWriter, r *http.Request, body []byte, asked string, req sideRequest) {
	start := time.Now()
	audio, msg := systemOneAudio(body)
	if msg != "" {
		writeError(w, provider.Chat, http.StatusBadRequest, msg)
		return
	}
	req.decides, req.audio = true, audio
	who := callerOf(r)
	// the call is in Recent calls, and with the request archive on is kept
	// there, as a chat's is (wangb on Discord: 请求存档开启, 但是 systemone
	// 的请求没有记录下来): the route names it from the start, as the
	// Routing page reads it once Recent calls has let it go
	capture := &captureResponseWriter{ResponseWriter: w}
	w = capture
	call := Call{Time: start, From: provider.Chat, Model: asked, Provider: req.p.ID, Agent: who.agent, Via: who.via,
		wire: archiving(r, capture, start), headers: headerLogOf(r.Context())}
	s.captureBodies(&call, capture, body, usage.NoBodies)
	defer discardArchive(capture)
	side := s.planSide(w, r, &call, req)
	if side == nil {
		return
	}
	r = side.r
	c, reply := askSide(r.Context(), side, func(ctx context.Context, c *candidate) sideReply[decided] {
		return s.askDecision(ctx, c, withModel(body, c.model))
	})
	d := reply.value
	if d.status != 0 {
		call.Usage = decisionUsage(d.answer)
	}
	if call.Status < 400 {
		servedCandidate(&c, call.Usage.Input+call.Usage.Output)
	}
	defer func() {
		call.ResponseBody, call.ResponseTruncated = capture.body.text(), capture.body.truncated
		side.record(&c, nil)
	}()
	if d.status == 0 {
		side.writeError(w)
		return
	}
	ctype := d.header.Get("Content-Type")
	if ctype == "" || call.Status < 300 {
		ctype = "application/json"
	}
	if call.Status >= 400 {
		keepRetryOut(w.Header(), d.header, d.answer)
		d.answer = []byte(c.p.MaskError(string(d.answer)))
	}
	w.Header().Set("Content-Type", ctype)
	w.WriteHeader(call.Status)
	w.Write(d.answer)
}

func (s *Server) askDecision(ctx context.Context, c *candidate, body []byte) sideReply[decided] {
	d, err := s.postDecideSent(ctx, c.p, c.model, body)
	got := sideReply[decided]{value: d, status: d.status, err: err}
	if err != nil {
		got.status = http.StatusBadGateway
		if ctx.Err() == context.DeadlineExceeded {
			got.status, got.err = http.StatusGatewayTimeout, context.Cause(ctx)
		} else if ctx.Err() == nil {
			if d.sent == nil {
				got.retry = true
			} else {
				got.fail, got.rest, got.retry = s.decideFailed(c, got.status, nil, []byte(err.Error()))
			}
		}
		return got
	}
	if d.status >= 300 {
		got.err = errors.New(c.p.MaskError(provider.APIError(d.answer, fmt.Sprintf("%d %s", d.status, http.StatusText(d.status)))))
	}
	if d.status >= 400 {
		got.fail, got.rest, got.retry = s.decideFailed(c, d.status, d.header, d.answer)
	}
	return got
}
