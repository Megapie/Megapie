package gateway

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/yetone/magpie/internal/provider"
)

// RouterAgent is the User-Agent of magpie's calls to a decision model, and
// of the classifier calls another computer's older magpie passes on.
const RouterAgent = "magpie-router/1"

func decisionUsage(b []byte) Usage {
	var use struct {
		Model string `json:"model"`
		Usage struct {
			Input  int `json:"input_tokens"`
			Output int `json:"output_tokens"`
		} `json:"usage"`
	}
	_ = decodeJSON(b, &use)
	return Usage{Served: use.Model, Input: use.Usage.Input, Output: use.Usage.Output}
}

// decided is a decision call as it went and came back: the request magpie
// sent and its body (in the provider's own shape), for the request archive,
// and the answer's status, body and headers.
type decided struct {
	sent   *http.Request
	body   []byte
	status int
	answer []byte
	header http.Header
}

// postDecideSent posts body to p's System One API as model (DecideAsk),
// and turns its answer back into Jev's shape when the provider answers in
// another one. DecideURL and Sign errors are as they are; a transport
// error is named with p. The request it sent is there once one was.
func (s *Server) postDecideSent(ctx context.Context, p provider.Provider, model string, body []byte) (decided, error) {
	// the headers the user gave the decision model
	ctx = provider.WithModel(ctx, p.ID, model)
	// Bailian's decision model named by its preview id, as an account or
	// a routing group saved before 12-15 names it, is asked as the id
	// Bailian's doc gives (hoky on X: decision-model-preview had 404)
	if sent := p.DecideModelSent(model); sent != model {
		model, body = sent, withModel(body, sent)
	}
	ctx = p.Via(ctx)
	u, err := p.DecideModelURL(ctx, model)
	if err != nil {
		return decided{}, err
	}
	via := p.DecideVia()
	// a key the vendor turns away (Google's option ids of at most 128
	// characters) goes renamed, and its answer comes back under it
	body, names := provider.DecideAskNamed(via, model, body)
	// a Mistral Vibe key's ask billed to its Vibe month (mistral_vibe.go)
	body = p.VibeAttributed(ctx, u, body)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u, bytes.NewReader(body))
	if err != nil {
		return decided{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", RouterAgent)
	if p.IsRemoteMagpie() {
		req.Header.Set("User-Agent", "magpie/"+Version)
		passOnCaller(ctx, req)
		if err := passOnHold(ctx, req, p); err != nil {
			return decided{}, err
		}
	}
	p.DecideHeaders(req.Header)
	if via == provider.ViaVercelEval {
		// what the AI SDK's gateway provider sends with an evaluation
		req.Header.Set("ai-gateway-protocol-version", "0.0.1")
		req.Header.Set("ai-gateway-auth-method", "api-key")
		req.Header.Set("ai-model-id", model)
		req.Header.Set("ai-evaluation-model-specification-version", "4")
	}
	if err := p.Sign(ctx, req, p.DecideProtocol(), body); err != nil {
		return decided{}, err
	}
	res, err := s.sendSide(&p, req)
	if err != nil {
		return decided{sent: req, body: body}, fmt.Errorf("%s: %v", p.Name, err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return decided{sent: req, body: body, header: res.Header}, fmt.Errorf("%s: %w", p.Name, err)
	}
	status, b := provider.DecideResult(via, model, res.StatusCode, b)
	if status < 300 {
		b = names.Answer(b)
	}
	return decided{sent: req, body: body, status: status, answer: b, header: res.Header}, nil
}

// maxSystemOneBody is the most a System One request may be; larger is 413
// rather than a truncated body parsed as not a System One request. A
// Clef's request may carry up to four embedded images, 13 MiB in all
// (ARNO on Discord: clef模型是支持图像输入的).
const maxSystemOneBody = 16 << 20

// serveSystemOne is magpie's own System One API. The model's prefix names
// the Jev provider (gptload-jev/jev-latest); the rest is what that provider
// is asked, at its /v1/systemone. The call is a route of its own, as a
// conversation is: the Routing view and the day's jsonl would otherwise
// never see Jev, which answers no /v1/chat/completions.
func (s *Server) serveSystemOne(w http.ResponseWriter, r *http.Request) {
	body, ok := s.readRequestBody(w, r, provider.Chat, maxSystemOneBody)
	if !ok {
		return
	}
	s.serveSystemOneBody(w, r, body)
}

// serveSystemOneBody answers a System One request read: from
// /v1/systemone, or one /v1/decisions was translated to
// (decisions_systemone.go).
func (s *Server) serveSystemOneBody(w http.ResponseWriter, r *http.Request, body []byte) {
	var q struct {
		Model string `json:"model"`
	}
	if decodeJSON(body, &q) != nil {
		writeError(w, provider.Chat, http.StatusBadRequest, "not a System One request")
		return
	}
	if msg, off := untickedRefusal(r, q.Model); off {
		writeError(w, provider.Chat, http.StatusForbidden, msg)
		return
	}
	// a routing group of decision models: each of them in turn
	// (decide_group.go)
	if g, ms, ok, status, err := decisionGroupOf(q.Model); err != nil {
		if !decideTold(r, q.Model) {
			writeError(w, provider.Chat, http.StatusNotFound, unknownModel(r, q.Model, ""))
			return
		}
		writeError(w, provider.Chat, status, err.Error())
		return
	} else if ok {
		s.serveDecideTries(w, r, body, q.Model, sideRequest{group: g, members: ms})
		return
	}
	p, model, err := provider.RouteDecider(q.Model)
	if err != nil {
		// no decision model by that name, but one OpenAI's Decisions
		// API serves: asked there, the request and its answer
		// translated (decisions_systemone.go)
		// a model its plugin marks without saying decide on its
		// provider (#10344): told so, not sent to the Decisions API
		if msg := pluginDecideUnsaid(q.Model); msg != "" && decideTold(r, q.Model) {
			writeError(w, provider.Chat, http.StatusBadRequest, msg)
			return
		}
		if st := provider.DecideRouteStatus(err); st == http.StatusNotFound && s.systemOneByDecisions(w, r, body, q.Model) {
			return
		}
		if !decideTold(r, q.Model) {
			writeError(w, provider.Chat, http.StatusNotFound, unknownModel(r, q.Model, ""))
			return
		}
		writeError(w, provider.Chat, provider.DecideRouteStatus(err), err.Error())
		return
	}
	asked := q.Model
	if asked == "" {
		asked = p.ID + "/" + model
	}
	body = heldBody(r, p, provider.Chat, model, withModel(body, model))
	s.serveDecideTries(w, r, body, asked, sideRequest{p: p, model: model})
}

// outputConfigEffort is the effort an Anthropic request's output_config
// names, whatever it asks of thinking; "" when it names none. A request
// whose own output_config names none but carries the level of its turns
// (Claude Code's {role: "system"} message with an output_config, which a
// relay may keep when it drops the request's own) is asked at the last
// of them.
func outputConfigEffort(body []byte) string {
	// a body with no member of that name, in any case, names none: an
	// agent that asks no thinking and no effort (most of those on
	// Anthropic's protocol but Claude Code) had its whole conversation
	// decoded for it, for each of the two or three readers of the effort
	if !hasNameFold(body, "output_config") {
		return ""
	}
	var v struct {
		OutputConfig struct {
			Effort string `json:"effort"`
		} `json:"output_config"`
		Messages []struct {
			OutputConfig *struct {
				Effort string `json:"effort"`
			} `json:"output_config"`
		} `json:"messages"`
	}
	if decodeJSON(body, &v) != nil {
		return ""
	}
	if e := effortOf(v.OutputConfig.Effort); e != "" {
		return e
	}
	for i := len(v.Messages) - 1; i >= 0; i-- {
		if oc := v.Messages[i].OutputConfig; oc != nil {
			if e := effortOf(oc.Effort); e != "" {
				return e
			}
		}
	}
	return ""
}

// hasNameFold is whether body holds name, ASCII letters matched without
// case, as the decoder matches a member's name to a field. For a name
// with no k or s, whose Unicode folds (K, ſ) are other letters, that is
// every spelling the decoder takes but one escaped (\u0075 for u), which
// no client writes.
func hasNameFold(body []byte, name string) bool {
	// name's first byte that isn't a letter (output_config's _), found
	// fast, and the bytes around it compared: bytes.Contains of the name
	// alone took longer, stopping at each o of the conversation
	at := strings.IndexFunc(name, func(r rune) bool { return r|0x20 < 'a' || r|0x20 > 'z' })
	if at < 0 {
		for i := 0; i+len(name) <= len(body); i++ {
			if asciiFold(body[i:i+len(name)], name) {
				return true
			}
		}
		return false
	}
	c := name[at]
	for i := at; i < len(body); {
		j := bytes.IndexByte(body[i:], c)
		if j < 0 {
			return false
		}
		i += j
		if s := i - at; s >= 0 && s+len(name) <= len(body) && asciiFold(body[s:s+len(name)], name) {
			return true
		}
		i++
	}
	return false
}

// asciiFold is whether b is s with ASCII letters matched without case.
func asciiFold(b []byte, s string) bool {
	for i := range len(s) {
		x, y := b[i], s[i]
		if x == y {
			continue
		}
		if x|0x20 != y|0x20 || x|0x20 < 'a' || x|0x20 > 'z' {
			return false
		}
	}
	return true
}

// sentEffort is the reasoning a request goes to model at: what it asks
// for, fitted to the model's levels as it is fitted on the way out.
func sentEffort(proto provider.Protocol, body []byte, p provider.Provider, model string) string {
	e := requestEffort(proto, body)
	if e == "" {
		return ""
	}
	if proto == provider.Responses && responsesEffort(e) == "persistent" {
		// Codex's persistent by the API's word for it, as the account's
		// list names it (takesEffort) and the log shows it
		e = "persistent"
	}
	return fitFor(p, model, e)
}

// sentEffortIf is sentEffort for a model that goes out by the effort it
// is asked at, a relay's effort family (provider.SentIDAt): for any other
// the body is not read for it.
func sentEffortIf(p provider.Provider, model string, proto provider.Protocol, body []byte) string {
	if p.SentIDAt(model, "") == model {
		return ""
	}
	return sentEffort(proto, body, p, model)
}

// fitFor is the effort a request asking for want goes to model at, at p:
// the level of its own nearest (fitEffort), and for a model known to have
// none to pick from — a thinking switch alone, as Xiaomi's mimo-v2.6-flash
// has — no more than high, which it takes where it turns max away (#214).
// A model whose levels just aren't known is asked as the agent asked.
func fitFor(p provider.Provider, model, want string) string {
	levels := p.Efforts(model)
	if want == "persistent" && p.HasPersistent(model) {
		// GPT-6.3 Astra where it has it, or at a vendor whose levels
		// aren't known, asked as the agent asked, as any level is there
		// (persistentOn)
		return want
	}
	e := fitEffort(want, levels)
	if len(levels) == 0 && slices.Index(effortRank, e) > slices.Index(effortRank, "high") && p.Levelless(model) {
		return "high"
	}
	return e
}

// persistentOn is the effort a request fitted to persistent goes to model
// at, at p, on proto: the Responses API's "disabled", and on an API that
// has no way to say it (Chat Completions, Anthropic's Messages, Gemini's),
// the model's strongest level, max or the nearest below (fitFor).
func persistentOn(p provider.Provider, model string, proto provider.Protocol) string {
	if proto == provider.Responses {
		return "disabled"
	}
	return fitFor(p, model, "max")
}

// fitLevel is the level of the model's own nearest the one picked for it
// (fitEffort); one whose levels aren't known isn't asked for more than
// high, which every vendor with levels takes.
func fitLevel(want string, levels []string) string {
	level := fitEffort(want, levels)
	if len(levels) == 0 && level == "xhigh" {
		level = "high"
	}
	return level
}
