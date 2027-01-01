package gateway

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/yetone/magpie/internal/provider"
)

// A plugin's provider whose config hook sets passthrough on it
// (plugin.Provider.Passthrough) is sent the agent's request as the agent
// sent it. Jin's plugin forwards to a relay that checks what Claude Code
// sends, and turned magpie's request away: none of the agent's headers
// (x-app, x-stainless-*, the session), no ?beta=true, a body with its
// keys sorted, cache_control added, stream forced on and empty tools
// dropped. Such a plugin is given, on a request relayed in the agent's
// own API:
//   - the body's bytes as they came, the model alone named as the
//     plugin knows it (rewriteModel keeps every other byte);
//   - the path magpie sends the API at, with the agent's query;
//   - the agent's headers but its key, cookies, the connection's and
//     magpie's own (asSentHeader), and magpie's X-Magpie-* for the plugin
//     (who asked, the folder, the session), which its host never sends
//     on.
//
// The reply goes back as it came; only its usage is read. What changes
// the request on the user's say stays: a request that masking, a gateway
// hook, a middleware or magpie's held conversation (previous_response_id)
// changed goes as changed, the usual way. A request magpie itself makes
// (a title, a search) is never one of these.

// agentRequest is the request as the agent sent it, kept for a plugin
// that wants it.
type agentRequest struct {
	proto provider.Protocol
	body  []byte
	// taken: serve took it for the agent's request; a request magpie
	// makes in that request's name finds it taken and goes without
	taken atomic.Bool
}

type agentRequestKey struct{}

// keepAsSent is body, the agent's request in from's API as it came, kept
// when a plugin's provider wants requests so; nil otherwise. The bytes are
// copied, as what reads the body after may change it where it lies.
func keepAsSent(from provider.Protocol, body []byte) *agentRequest {
	if !provider.AnyPluginPassesThrough() {
		return nil
	}
	return &agentRequest{proto: from, body: bytes.Clone(body)}
}

// withAsSent is r carrying a, the agent's request as it came.
func withAsSent(r *http.Request, a *agentRequest) *http.Request {
	if a == nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), agentRequestKey{}, a))
}

// dropAsSent is r without the agent's request: something the user asked
// for changed it, and it goes as changed.
func dropAsSent(r *http.Request) *http.Request {
	if r.Context().Value(agentRequestKey{}) == nil {
		return r
	}
	return r.WithContext(context.WithValue(r.Context(), agentRequestKey{}, (*agentRequest)(nil)))
}

// takeAsSent is serve's r: the agent's request kept for the first serve
// that takes it, and taken off a later one (magpie's own requests in its
// name).
func takeAsSent(r *http.Request) *http.Request {
	a, _ := r.Context().Value(agentRequestKey{}).(*agentRequest)
	if a == nil || a.taken.CompareAndSwap(false, true) {
		return r
	}
	return dropAsSent(r)
}

// asSentFor is the agent's request for p in proto, nil unless p is a
// plugin's that wants it and the request is relayed in the API it came in.
func asSentFor(ctx context.Context, p provider.Provider, proto provider.Protocol) *agentRequest {
	a, _ := ctx.Value(agentRequestKey{}).(*agentRequest)
	if a == nil || a.proto != proto || !p.PluginPassesThrough() {
		return nil
	}
	return a
}

type sendingAsSentKey struct{}

func sendingAsSent(ctx context.Context) bool {
	v, _ := ctx.Value(sendingAsSentKey{}).(bool)
	return v
}

// asSentHeader says whether the agent's header k goes to a plugin that
// wants the request as sent: every header but a key, a cookie, the
// connection's, a proxy's and magpie's own (provider.RequestHeaderPassable),
// with the agent's Accept and Content-Type, and never what says where the
// request came from on the network.
func asSentHeader(k string) bool {
	switch http.CanonicalHeaderKey(k) {
	case "Accept", "Content-Type":
		return true
	case "Forwarded", "Via", "X-Real-Ip", "Content-Length", "Content-Encoding":
		return false
	}
	if strings.HasPrefix(http.CanonicalHeaderKey(k), "X-Forwarded-") {
		return false
	}
	return provider.RequestHeaderPassable(k)
}

// asSentQuery is the agent's query as it came, without a key it named
// (Gemini's ?key=).
func asSentQuery(raw string) string {
	if raw == "" {
		return ""
	}
	q, err := url.ParseQuery(raw)
	if err != nil {
		return ""
	}
	if !q.Has("key") {
		return raw
	}
	q.Del("key")
	return q.Encode()
}

// relayAsSent is passthrough for a plugin's provider that wants the
// agent's request as sent (a): sent so, and its reply written as it came.
func (s *Server) relayAsSent(w http.ResponseWriter, r *http.Request, p provider.Provider, proto provider.Protocol, model string, a *agentRequest, u *Usage) (status int, msg string) {
	r = r.WithContext(provider.WithModel(r.Context(), p.ID, model))
	// as sent, but at a level the calling key may use (key_levels.go)
	asked := s.withinKeyLevels(r.Context(), proto, a.body, p, model)
	upstream := provider.UpstreamNameAsIn(modelIDsOf(r.Context()), p.ID, model, sentIDFor(r.Context(), p, model, sentEffortIf(p, model, proto, asked)))
	body := heldBody(r, p, proto, upstream, asked)
	var advisor advisorNames
	if proto == provider.Anthropic {
		if allowed := keyAllows(r, p); allowed != nil {
			body, advisor = advisorTools(r, body, p, upstream, modelIDsOf(r.Context()), allowed)
		}
	}
	body = rewriteModel(body, upstream)
	r = r.WithContext(withSentModel(r.Context(), p.ID, upstream))
	path := upstreamPath(p, proto, model, upstream)
	if q := asSentQuery(r.URL.RawQuery); q != "" {
		path += "?" + q
	}
	ctx := context.WithValue(r.Context(), sendingAsSentKey{}, true)
	res, err := s.forward(ctx, p, proto, model, path, upstreamBody{data: body}, r.Header)
	if err != nil {
		return writeForwardError(w, proto, p, err)
	}
	defer res.Body.Close()
	u.RequestID = requestID(res.Header)
	if res.StatusCode >= 400 {
		status, msg := passError(w, p, proto, proto, res, u)
		return status, msg
	}
	rd, sse := eventStream(res)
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
	sniff := newSniffer(proto, res.Header.Get("Content-Type"))
	defer func() { u.add(sniff.usage().advisedAs(advisor)) }()
	if !sse {
		b, err := io.ReadAll(rd)
		if err := wholeCut(b, err); err != nil && r.Context().Err() == nil {
			msg := cutMidReply(p.Name, err)
			return writeError(w, proto, 502, msg), msg
		}
		sniff.write(b)
		w.WriteHeader(res.StatusCode)
		w.Write(b)
		return res.StatusCode, ""
	}
	w.WriteHeader(res.StatusCode)
	f, _ := w.(http.Flusher)
	// a message_start that counts no prompt tells the request's estimate
	// to a client that reads the prompt from it alone (start_usage.go)
	fill := startFillFor(r, proto, true, body)
	buf := make([]byte, 32<<10)
	var rerr error
	for {
		n, err := rd.Read(buf)
		if n > 0 {
			sniff.write(buf[:n])
			out := buf[:n]
			if fill != nil {
				out = fill.write(out)
			}
			if _, werr := w.Write(out); werr != nil {
				return res.StatusCode, ""
			}
			if f != nil {
				f.Flush()
			}
		}
		if err != nil {
			rerr = err
			break
		}
	}
	if fill != nil {
		w.Write(fill.flush())
	}
	if rerr != io.EOF && r.Context().Err() == nil {
		// the upstream died mid-reply: said in the stream, after what
		// came, rather than ended as if whole (#370)
		failed := cutMidReply(p.Name, rerr)
		tail := sniff.resp
		tail.model = model
		w.Write(append([]byte("\n\n"), streamFailureAt(proto, failed, tail)...))
		if f != nil {
			f.Flush()
		}
		return res.StatusCode, failed
	}
	return res.StatusCode, sniff.failed
}

// forwardAsSent is forwardOnce for a plugin's provider that wants the
// agent's request as sent: body and the agent's headers (asSentHeader) as
// they came, and magpie's for the plugin.
func (s *Server) forwardAsSent(ctx context.Context, p provider.Provider, to provider.Protocol, path string, body []byte, in http.Header) (*http.Response, error) {
	ctx = s.metered(p.Via(ctx), p, "")
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.Base(to)+path, nil)
	if err != nil {
		return nil, err
	}
	provider.SetBody(req, body)
	defer provider.LetGo(req)
	for k, vs := range in {
		if len(vs) > 0 && asSentHeader(k) {
			req.Header[http.CanonicalHeaderKey(k)] = slices.Clone(vs)
		}
	}
	if req.Header.Get("Content-Type") == "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if ua := agentUA(ctx, in); ua != "" {
		// from another magpie, the agent's that magpie named
		req.Header.Set("User-Agent", ua)
	}
	req.Header.Set(provider.ConversationHeader, conversationID(in, body))
	tellPluginSession(ctx, req.Header, in, body)
	tellWorkPlace(ctx, req.Header, to, body)
	tellCaller(ctx, req.Header)
	req.Header.Del(provider.FallbackHeader)
	if err := p.Sign(ctx, req, to, body); err != nil {
		return nil, err
	}
	if why, ok := provider.RevokedSignIn(p.Account, req); ok {
		return revokedReply(req, why), nil
	}
	return measuredSend(ctx, p.Transport(s.client).Do, saidBody(p, req, body), len(body), len(body))
}

// saidBody is req, to a plugin's provider, saying body is what it was made
// of: the plugin's fetch then takes body as it is once the request's body
// reads the same, rather than reading it into a copy of its own
// (provider/plugin_sent_body.go). Any other request goes as it is.
func saidBody(p provider.Provider, req *http.Request, body []byte) *http.Request {
	if !p.IsPlugin() || req.Body == nil || req.ContentLength != int64(len(body)) {
		return req
	}
	return req.WithContext(provider.WithSentBody(req.Context(), body))
}
