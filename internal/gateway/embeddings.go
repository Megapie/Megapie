package gateway

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// retrieveTimeout bounds an embeddings or rerank call: a vendor answers
// one in seconds, a long batch in a minute or two.
const retrieveTimeout = 3 * time.Minute

// retrieve serves the retrieval APIs (#765): POST /v1/embeddings in
// OpenAI's shape and POST /v1/rerank in the shape Cohere, Jina and Voyage
// share. Neither is a chat, so neither is translated: the body goes to the
// model's provider at its OpenAI-style base + path as the agent sent it,
// the model id the provider's own, and the vendor's answer comes back as
// it said it. The call is recorded and its tokens counted like a turn's.
func (s *Server) retrieve(path, operation string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, admitted := s.requestBody(w, r, provider.Chat)
		if !admitted {
			return
		}
		start := time.Now()
		var req map[string]json.RawMessage
		if json.Unmarshal(body, &req) != nil || req == nil {
			writeError(w, provider.Chat, 400, "the body isn't a JSON object")
			return
		}
		var asked string
		json.Unmarshal(req["model"], &asked)
		if asked == "" {
			writeError(w, provider.Chat, 400, "name the model: \"model\" is a MegaPie model id, as /v1/models lists them")
			return
		}
		s.serveRetrieval(w, r, path, operation, start, asked, &jsonRetrieval{req: req, embeds: path == "/embeddings"})
	}
}

// retrieval is a retrieval request as read: what goes to a vendor for each
// model it may be asked of.
type retrieval interface {
	// forModel is the body and its Content-Type for the provider's own id
	// of the model
	forModel(model string) ([]byte, string, error)
	// answerType is the Content-Type the vendor's answer goes back with,
	// given the one it came with
	answerType(got string) string
}

// refusingRetrieval is a retrieval request only some providers can be
// sent: refuses is why p can't, "" when it can (decisionRequest).
type refusingRetrieval interface {
	refuses(p provider.Provider) string
}

// countedRetrieval is a retrieval request whose answer's usage is read
// its own way, cached tokens apart (decisionRequest).
type countedRetrieval interface {
	counted(b []byte) Usage
}

// jsonRetrieval is an embeddings or rerank body: a JSON object. embeds
// is an embeddings one, which Vertex AI's Gemini embedding models are
// asked in their own shape (vertex_embeddings.go).
type jsonRetrieval struct {
	req    map[string]json.RawMessage
	embeds bool
}

// answerType is JSON, whatever a vendor labels it.
func (j *jsonRetrieval) answerType(string) string { return "application/json" }

func (j *jsonRetrieval) forModel(model string) ([]byte, string, error) {
	j.req["model"], _ = json.Marshal(model)
	out, err := json.Marshal(j.req)
	return out, "application/json", err
}

// serveRetrieval routes a retrieval request for the model asked to its
// provider, or over a group's members, and passes the answer back.
func (s *Server) serveRetrieval(w http.ResponseWriter, r *http.Request, path, operation string, start time.Time, asked string, req retrieval) {
	who := callerOf(r)
	call := Call{Time: start, From: provider.Chat, Agent: who.agent, Via: who.via, Model: asked, headers: headerLogOf(r.Context())}
	usage.Saw(agentOf(r))
	kind := retrievalKind(operation)
	route, ok := retrievalRoute(asked, kind)
	if !ok {
		msg := unknownRetrieval(r, asked, kind)
		if off, isOff := provider.SwitchedOff(asked); isOff && nameTold(r, asked) {
			msg = switchedOff(off, asked)
		}
		call.Status, call.Error = 404, msg
		writeError(w, provider.Chat, 404, msg)
		call.refused = true
		s.record(call)
		return
	}
	route.operation = operation
	side := s.planSide(w, r, &call, route)
	if side == nil {
		return
	}
	r = side.r
	_, audio := audioWords[kind]
	retired := false
	type answer struct {
		body     []byte
		ctype    string
		usage    Usage
		streamed bool
	}
	c, reply := askSide(r.Context(), side, func(ctx context.Context, c *candidate) sideReply[answer] {
		// what the vendor is asked for, and its shape is told by: its own
		// id of a model the user lists by another (cheez_ai on X)
		own := c.p.OwnModelID(c.model)
		base := strings.TrimRight(c.p.OpenAIBase(), "/")
		if _, ok := req.(*decisionRequest); ok {
			// the Decisions URL the user gave the key, else the same base (#5749)
			base = strings.TrimRight(c.p.DecisionsBase(), "/")
		}
		msg := ""
		// asked in the vendor's own shape where it has no OpenAI-style one
		// (Gemini's speech, speech_gemini.go)
		var nat *vendorAsk
		if nr, ok := req.(nativeRetrieval); ok {
			nat, msg = nr.nativeAt(c.p, own)
		}
		if msg == "" && nat == nil {
			if base == "" {
				if kind == catalog.ServesEmbedding && embeddingProtocolRestricted(c.p.KeyProtocol) {
					msg = fmt.Sprintf("%s's key is restricted to the %s protocol and cannot serve OpenAI-style embeddings", c.p.Name, c.p.KeyProtocol)
				} else {
					msg = fmt.Sprintf("%s has no OpenAI-style API for %s", c.p.Name, path)
				}
			} else if rr, ok := req.(refusingRetrieval); ok {
				msg = rr.refuses(c.p) // never sent, so never a 404 of the vendor's
			}
		}
		if msg != "" {
			return sideReply[answer]{status: http.StatusBadRequest, err: errors.New(msg), retry: true}
		}
		var (
			out   []byte
			ctype string
			err   error
		)
		if nat != nil {
			out, ctype = nat.body, cmp.Or(nat.ctype, "application/json")
		} else {
			if a, ok := req.(*audioForm); ok {
				a.held = judgedNames(r, c.p)
			}
			if out, ctype, err = req.forModel(own); err == nil && ctype == "application/json" {
				out = heldBody(r, c.p, provider.Chat, own, out)
			}
		}
		if err != nil {
			return sideReply[answer]{status: http.StatusBadRequest, err: err}
		}
		ctx, cancel := context.WithTimeout(ctx, retrieveTimeout)
		defer cancel()
		// the headers the user gave the model
		ctx = provider.WithModel(ctx, c.p.ID, c.model)
		// asked by its own id: a retrieval body never carries an upstream name
		ctx = provider.WithSentName(ctx, c.p.ID, own)
		var b []byte
		var got string
		var code int
		var res *http.Response // a streamed answer, not read yet
		var natIn, natOut int
		if st, ok := req.(streamedRetrieval); ok && st.streams() && nat == nil {
			res, b, got, code, err = s.retrieveOpen(ctx, c.p, provider.Chat, base+path, ctype, "", out)
		} else if nat != nil {
			// whole, then put in the client's shape
			if nat.exchange != nil {
				b, code, err = nat.exchange(s.dispatchSide(c.p.Via(ctx), &c.p), &http.Client{Transport: s.client.Transport, CheckRedirect: provider.KeepsCredentials})
			} else {
				b, got, code, err = s.retrieveSigned(ctx, c.p, nat.proto, nat.url, ctype, "application/json", out, nat.sign)
			}
			if err == nil {
				if b, got, natIn, natOut, err = nat.answer(ctx, b); err != nil {
					code, err = 502, fmt.Errorf("%s: %v", provider.HostOf(nat.url), err)
				}
			}
		} else {
			b, got, code, err = s.retrieveAs(ctx, c.p, provider.Chat, base+path, ctype, out)
		}
		err = mediaError(&c.p, err)
		retry := false
		if err == nil {
			servedSideKey(c)

			if audio {
				provider.Unretire(c.p.ID, c.model)
			}
		} else if r.Context().Err() == nil {
			if failure := c.sideFailure(code, b); failure != nil {
				retry = failure.retryable
				s.restSuspendedSide(c, code, err.Error())
				if audio && retiredItself(code, b, own) {
					retired = true
					provider.Retire(c.p.ID, c.model)
				}
			}
		}
		var counted Usage
		switch cr, custom := req.(countedRetrieval); {
		case res != nil:
			// passed on as it comes: audio, or SSE, is never held whole
			side.heard.into(w.Header())
			w.Header().Set("Content-Type", req.answerType(got))
			w.WriteHeader(code)
			var cut error
			counted.Input, counted.Output, cut = copyAnswer(w, res.Body)
			res.Body.Close()
			if cut != nil {
				err = fmt.Errorf("the answer was cut off: %w", cut)
			}
		case nat != nil:
			counted.Input, counted.Output = natIn, natOut
		case custom && err == nil:
			counted = cr.counted(b)
		default:
			counted = retrievedUsage(b)
		}
		return sideReply[answer]{
			value:     answer{body: b, ctype: got, usage: counted, streamed: res != nil},
			sentModel: own, status: code, err: err, retry: retry,
		}
	})
	a := reply.value
	call.Usage = a.usage
	if reply.err != nil && audio && route.group.ID == "" && !a.streamed && call.Status != usage.StatusCanceled && side.after == "" {
		call.Error = endedSaid(c.p, c.model, kind, retired, call.Status, call.Error)
	}
	// Speech costs by its characters, a transcription by its length.
	// A streamed answer is made even when its agent has left.
	var cost *float64
	if mr, ok := req.(mediaRetrieval); ok && (reply.err == nil && call.Status < 400 || a.streamed) {
		cost = mediaCost(c.p, c.model, start, mr.mediaUse(a.body, a.usage.Input, a.usage.Output))
	}
	side.record(&c, cost)
	if a.streamed {
		return
	}
	side.heard.into(w.Header())
	if reply.err != nil {
		side.writeError(w)
		return
	}
	w.Header().Set("Content-Type", req.answerType(a.ctype))
	w.WriteHeader(call.Status)
	w.Write(a.body)
}

func resolveRetrievalModel(id, kind string) (provider.Provider, string, bool) {
	route, ok := retrievalRoute(id, kind)
	return route.p, route.model, ok
}

func retrievalRoute(id, kind string) (sideRequest, bool) {
	route := sideRequest{kind: kind}
	if route.resolveMediaGroup(id) {
		return route, true
	}
	var ok bool
	route.p, route.model, ok = directRetrieval(id, kind)
	return route, ok
}

// directRetrieval also finds a model of kind's that a list of
// kind's models shows (servedModels: /v1/models?kind=, an agent's
// embedding picker, EmbeddingModelsFor) and a preset plan's, by
// provider/model or by its bare id. Such models stay out of agents'
// chat-model lists, so the general resolver does not otherwise see them
// there. That includes a provider set to Select none, which serves no
// chat model while its embedding and rerank models are listed and handed
// to agents: Alma's Memory asked for Qwen (China)'s by the id magpie gave
// it and was told magpie knew no such model (南京最清纯 on Discord). An
// image model of such a key is served the same way (resolveDrawing).
func directRetrieval(id, kind string) (provider.Provider, string, bool) {
	if p, model, ok := provider.Resolve(id); ok {
		return p, model, true
	}
	if pid, model, ok := strings.Cut(id, "/"); ok && !bareRef(id) {
		if p, err := provider.Find(pid); err == nil && p.On() && !p.DecideOnly() && listsRetrieval(*p, kind, model) {
			return *p, model, true
		}
		return provider.Provider{}, "", false
	}
	for _, p := range provider.All() {
		if !p.On() || p.DecideOnly() {
			continue
		}
		if listsRetrieval(p, kind, id) || slices.ContainsFunc(p.PlanRetrieval(kind), func(m catalog.Model) bool { return m.ID == id }) {
			return p, id, true
		}
	}
	return provider.Provider{}, "", false
}

// EmbeddingListed is whether /v1/models?kind=embedding lists p's
// embedding model to a caller held to nothing: false where every key that
// could serve it is held to an API with no OpenAI-style endpoint (#9957).
// The Gateway page lists p's embedding models by it, as the gateway does.
func EmbeddingListed(p provider.Provider) func(string) bool {
	if can := embeddingKeyAllows(p, access.Identity{}); can != nil {
		return can
	}
	return func(string) bool { return true }
}

// embeddingKeyAllows filters discovery when a key's protocol can remove
// the endpoint serveRetrieval needs (#9957). Use the per-model keys the
// request can try, as onKeys does.
func embeddingKeyAllows(p provider.Provider, who access.Identity) func(string) bool {
	if p.Key == "" || p.Account != nil || p.IsVertex() {
		return nil // Vertex embeddings can use their own API
	}
	if !embeddingProtocolRestricted(p.KeyProtocol) && !slices.ContainsFunc(p.Keys, func(k provider.KeyAccount) bool {
		return k.Key != "" && !k.Off && embeddingProtocolRestricted(k.Protocol)
	}) {
		return nil
	}
	return func(model string) bool {
		keys, _, _, _ := p.KeysFor(model, nil)
		return slices.ContainsFunc(keys, func(k provider.KeyOn) bool {
			if !who.AllowsAccount(p.ID, provider.KeyID(k.Key)) {
				return false
			}
			on := p.WithKey(k.KeyAccount)
			return strings.TrimRight(on.OpenAIBase(), "/") != ""
		})
	}
}

func embeddingProtocolRestricted(proto provider.Protocol) bool {
	return proto != "" && proto != provider.Chat
}

// listsRetrieval is whether a list of kind's models shows p's model
// (servedModels), unticked or not: one unticked is still served when
// named.
func listsRetrieval(p provider.Provider, kind, model string) bool {
	return slices.ContainsFunc(servedModels(p, kind), func(m catalog.Model) bool { return m.ID == model })
}

// retrieveFrom posts body to url as the provider signs its requests, and
// reads the answer; a failure's code is the vendor's, with its message.
func (s *Server) retrieveFrom(ctx context.Context, p provider.Provider, url string, body []byte) ([]byte, int, error) {
	b, _, code, err := s.retrieveAs(ctx, p, provider.Chat, url, "application/json", body)
	return b, code, err
}

// retrieveAs is retrieveFrom with a body of its own Content-Type, a
// multipart form's with its boundary, signed as a request of proto's; it
// also gives the answer's.
func (s *Server) retrieveAs(ctx context.Context, p provider.Provider, proto provider.Protocol, url, ctype string, body []byte) ([]byte, string, int, error) {
	accept := ""
	if ctype == "application/json" {
		accept = "application/json"
	}
	return s.retrieveSigned(ctx, p, proto, url, ctype, accept, body, nil)
}

// retrieveSigned is retrieveAs with sign, when set, signing the request
// in place of p.Sign (a vendorAsk's).
func (s *Server) retrieveSigned(ctx context.Context, p provider.Provider, proto provider.Protocol, url, ctype, accept string, body []byte, sign func(http.Header)) ([]byte, string, int, error) {
	res, b, got, code, err := s.retrieveOpenSigned(ctx, p, proto, url, ctype, accept, body, sign)
	if res == nil {
		return b, got, code, err
	}
	defer res.Body.Close()
	b, err = io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return nil, "", 502, err
	}
	return b, got, code, nil
}

// retrieveOpen posts body as retrieveAs does, with an Accept of its own
// (none when empty). A success's answer is left unread in res, for the
// caller to read and close; a failure's is read into b, res nil.
func (s *Server) retrieveOpen(ctx context.Context, p provider.Provider, proto provider.Protocol, url, ctype, accept string, body []byte) (*http.Response, []byte, string, int, error) {
	return s.retrieveOpenSigned(ctx, p, proto, url, ctype, accept, body, nil)
}

func (s *Server) retrieveOpenSigned(ctx context.Context, p provider.Provider, proto provider.Protocol, url, ctype, accept string, body []byte, sign func(http.Header)) (*http.Response, []byte, string, int, error) {
	ctx = p.Via(ctx)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, nil, "", 500, err
	}
	req.Header.Set("Content-Type", ctype)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	// magpie's, or the agent's own where the provider passes it on (#1851)
	stampUA(ctx, p, req.Header)
	if p.IsRemoteMagpie() {
		req.Header.Set("User-Agent", "magpie/"+Version)
		passOnCaller(ctx, req)
		passOnUA(req, callerUA(ctx))
		if err := passOnHold(ctx, req, p); err != nil {
			return nil, nil, "", http.StatusForbidden, err
		}
	}
	if sign != nil {
		sign(req.Header)
	} else {
		signBody := body
		if !strings.HasPrefix(ctype, "application/json") {
			signBody = nil
		}
		if err := p.Sign(ctx, req, proto, signBody); err != nil {
			return nil, nil, "", 502, err
		}
	}
	send := func(r *http.Request) (*http.Response, error) { return s.sendSide(&p, r) }
	res, err := send(req)
	if err == nil && sign == nil && proto == provider.Gemini {
		res, err = p.RetryProtocol(proto, req, res, send)
	}
	heardReply(ctx, p, res)
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, "", 504, fmt.Errorf("%s didn't answer in %s", p.Name, retrieveTimeout)
		}
		return nil, nil, "", 502, err
	}
	got := res.Header.Get("Content-Type")
	if res.StatusCode < 300 {
		return res, nil, got, res.StatusCode, nil
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, 256<<20))
	if err != nil {
		return nil, nil, "", 502, err
	}
	hint := ""
	if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed {
		hint = " — " + p.Name + " may not serve this API"
	}
	return nil, b, got, res.StatusCode, fmt.Errorf("%s: %d %s%s%s", provider.HostOf(url), res.StatusCode, http.StatusText(res.StatusCode), errorSaid(b), hint)
}

// OpenAI reports prompt_tokens, Jina and Voyage total_tokens, and Cohere
// billed input tokens. A transcription can also report output_tokens.
func retrievedUsage(b []byte) Usage {
	var a struct {
		Model string `json:"model"`
		Usage struct {
			Output int `json:"output_tokens"`
			Prompt int `json:"prompt_tokens"`
			Input  int `json:"input_tokens"`
			Total  int `json:"total_tokens"`
		} `json:"usage"`
		Meta struct {
			Billed struct {
				Input int `json:"input_tokens"`
			} `json:"billed_units"`
		} `json:"meta"`
	}
	if json.Unmarshal(b, &a) != nil {
		return Usage{}
	}
	u := Usage{Served: a.Model, Output: a.Usage.Output}
	for _, n := range []int{a.Usage.Prompt, a.Usage.Input, a.Usage.Total, a.Meta.Billed.Input} {
		if n > 0 {
			u.Input = n
			break
		}
	}
	return u
}

var audioWords = map[string]string{
	catalog.ServesSpeech:        "text-to-speech",
	catalog.ServesTranscription: "speech-to-text",
}

func endedSaid(p provider.Provider, model, kind string, retired bool, code int, said string) string {
	word, ok := audioWords[kind]
	day := p.ModelEnds(model)
	past := day != "" && day <= provider.EndToday()
	if !ok || !retired && !(past && (code == http.StatusNotFound || code == http.StatusGone)) {
		return said
	}
	why := fmt.Sprintf("%s no longer serves %s.", p.Name, model)
	if past {
		why = fmt.Sprintf("OpenAI ended %s on %s.", model, day)
	}
	todo := "Ask for another " + word + " model."
	return why + " " + todo + " (" + said + ")"
}
