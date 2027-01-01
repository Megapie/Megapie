package gateway

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gwbudget"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// The Realtime API over a WebSocket: GET /v1/realtime?model=… with
// Upgrade: websocket, as OpenAI's Realtime API and DashScope's (Qwen's)
// realtime models take it (gaubeebangeel on X: a Qwen Token Plan's
// realtime voice through magpie). Alibaba sells the Token Plan's
// realtime voice model, qwen-audio-3.0-realtime-plus, on the plan's own
// host at /api-ws/v1/realtime with the plan's sk-sp- key
// (platform.qianwenai.com/docs/token-plan/best-practices/realtime-voice).
//
// The session goes to one model's provider, over its keys or accounts as
// a chat would, and is passed on frame by frame both ways; magpie reads
// the frames only to mask what goes out (as the settings say), put the
// masked values back in what comes in, and count each response.done's
// usage. The upgrade comes through the whole handler, so the allow list,
// the gateway key and its models and accounts, the Origin and Host
// checks judge it as they judge any request; a page from another origin
// can't open one at all (a browser's WebSocket isn't held by CORS), and a
// session opened with a key ends when the key is no longer on.
//
// A provider's realtime address is its OpenAI-style base's: DashScope's
// (…/compatible-mode/v1) at /api-ws/v1/realtime on the same host,
// OpenRouter's at /api/alpha/realtime, any other at base + /realtime
// (OpenAI's /v1/realtime).

var (
	// realtimeDial bounds the upstream handshake
	realtimeDial = 30 * time.Second
	// realtimeKeyCheck is how often a session opened with a gateway key
	// looks whether the key is still on
	realtimeKeyCheck = 5 * time.Second
)

// realtimeReadLimit is the largest frame read either way: a few seconds
// of base64 audio is well under it.
const realtimeReadLimit = 32 << 20

// realtimeSessions are the sessions being served; their connections were
// taken from the server (hijacked), so they are closed when it ends.
type realtimeSessions struct {
	mu      sync.Mutex
	m       map[*websocket.Conn]bool
	closing bool
	// running counts the handlers serving a session, for end's caller to
	// wait for (wait); idle is closed when it is back at none
	running int
	idle    chan struct{}
}

func (rs *realtimeSessions) enter() {
	rs.mu.Lock()
	rs.running++
	rs.mu.Unlock()
}

func (rs *realtimeSessions) leave() {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.running--; rs.running == 0 && rs.idle != nil {
		close(rs.idle)
		rs.idle = nil
	}
}

func (rs *realtimeSessions) add(c *websocket.Conn) bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	if rs.closing {
		return false
	}
	if rs.m == nil {
		rs.m = map[*websocket.Conn]bool{}
	}
	rs.m[c] = true
	return true
}

func (rs *realtimeSessions) remove(c *websocket.Conn) {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	delete(rs.m, c)
}

func (rs *realtimeSessions) ending() bool {
	rs.mu.Lock()
	defer rs.mu.Unlock()
	return rs.closing
}

// end closes every session going away; a client opens a new one to the
// gateway serving the port then.
func (rs *realtimeSessions) end() {
	rs.mu.Lock()
	rs.closing = true
	all := make([]*websocket.Conn, 0, len(rs.m))
	for c := range rs.m {
		all = append(all, c)
	}
	rs.mu.Unlock()
	for _, c := range all {
		go c.Close(websocket.StatusGoingAway, "MegaPie is restarting")
	}
}

// wait waits for every session's handler to have returned, or ctx.
func (rs *realtimeSessions) wait(ctx context.Context) {
	rs.mu.Lock()
	if rs.running == 0 {
		rs.mu.Unlock()
		return
	}
	if rs.idle == nil {
		rs.idle = make(chan struct{})
	}
	idle := rs.idle
	rs.mu.Unlock()
	select {
	case <-idle:
	case <-ctx.Done():
	}
}

// realtime serves GET /v1/realtime.
func (s *Server) realtime(w http.ResponseWriter, r *http.Request) {
	if !wantsSocket(r) {
		w.Header().Set("Upgrade", "websocket")
		writeError(w, provider.Chat, http.StatusUpgradeRequired, "the Realtime API is a WebSocket: open GET /v1/realtime?model=<provider>/<model> with Upgrade: websocket")
		return
	}
	if _, call := r.Context().Value(voiceCallCtx{}).(string); call {
		s.codexVoice(w, r) // Codex joining a voice call it is having
		return
	}
	s.realtimes.enter()
	defer s.realtimes.leave()
	start := time.Now()
	asked := strings.TrimSpace(r.URL.Query().Get("model"))
	who := callerOf(r)
	call := Call{Time: start, From: provider.Chat, To: provider.Chat, Agent: who.agent, Via: who.via, Model: asked, headers: headerLogOf(r.Context())}
	usage.Saw(agentOf(r))
	refuse := func(code int, msg string) {
		call.Status, call.Error, call.Millis = code, msg, time.Since(start).Milliseconds()
		writeError(w, provider.Chat, code, msg)
		s.record(call)
	}
	// turnAway is refuse before any provider is dialled: magpie's own
	turnAway := func(code int, msg string) {
		call.refused = true
		refuse(code, msg)
	}
	// a page of another origin (the library's check, made before anything
	// is dialled): corsGuard let a page on this computer by, which a
	// browser's WebSocket isn't held from by CORS
	if !sameOriginSocket(r) {
		turnAway(http.StatusForbidden, "MegaPie opens a realtime session only for a client that isn't a web page, or a page at MegaPie's own address")
		return
	}
	if s.realtimes.ending() {
		turnAway(http.StatusServiceUnavailable, "MegaPie is restarting")
		return
	}
	if asked == "" {
		turnAway(http.StatusBadRequest, "name the model: /v1/realtime?model=<provider>/<model> (qwen-token-plan/qwen-audio-3.0-realtime-plus, openai/gpt-realtime-2.1)")
		return
	}
	if _, _, isGroup := provider.FindGroup(asked); isGroup {
		turnAway(http.StatusBadRequest, "a realtime session goes to one model: name a model, not the routing group "+asked)
		return
	}
	p, model, code, msg := resolveRealtimeModel(r, asked)
	if code != 0 {
		turnAway(code, msg)
		return
	}
	if keyWho, held := keyHolds(r); held && !keyWho.AllowsModel(&p, model) {
		st, msg := keyModelRefusal(w, keyWho, &p, model, asked)
		turnAway(st, msg)
		return
	}
	tries, _, code, msg := s.onKeys(w, r, p, model, asked, planned{media: true})
	if code != 0 {
		turnAway(code, msg)
		return
	}

	// the session lives past the handshake: its context ends when the
	// handler returns
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	offered := realtimeSubprotocols(r.Header)
	var up *websocket.Conn
	c := tries[0]
	call.Provider, call.Model = c.p.ID, asked
	sent := c.p.OwnModelID(c.model)
	u, why := realtimeURL(c.p, sent)
	if geminiLive(r.Context()) {
		u, why = geminiLiveURL(c.p)
	}
	var err error
	code = http.StatusBadRequest
	if why == "" && isOpenRouter(c.p) {
		if u, err = openRouterOptions(u, r); err != nil {
			why, code = err.Error(), http.StatusForbidden
		}
	}
	if why != "" {
		err = errors.New(why)
	} else {
		up, code, err = s.dialRealtime(provider.WithModel(ctx, c.p.ID, c.model), r, c.p, u, offered)
	}
	if err != nil {
		code, err = agentLeft(r, code, err)
		refuse(code, err.Error())
		return
	}
	servedSideKey(&c)
	defer up.CloseNow()
	up.SetReadLimit(realtimeReadLimit)

	sess := &realtimeSession{to: c.p.ID, host: provider.HostOf(c.p.OpenAIBase()), asked: asked}
	if geminiLive(r.Context()) {
		sess.live, sess.host = true, provider.HostOf(c.p.Gemini)
	}
	sess.heldBack, _ = r.Context().Value(realtimeHeldBack{}).(*atomic.Bool)
	sess.done = func(status int, u Usage) { recordRealtime(r, &c, asked, sent, status, u) }
	if !keyLevels(r.Context()).Open() {
		sess.levels = func(b []byte) []byte { return s.realtimeWithinKeyLevels(r.Context(), b, c.p, c.model) }
	}
	if names := judgedNames(r, c.p); names != nil {
		sess.hold = &realtimeHold{key: access.Caller(r.Context()).KeyName, to: c.p.ID, upstream: c.p.OwnModelID(c.model), names: names}
	}
	status, why := s.relayRealtime(ctx, w, r, up, sess)
	sess.liveCounted()
	if status == 0 {
		return
	}
	call.Status, call.Millis, call.Usage = status, time.Since(start).Milliseconds(), sess.total
	call.Error = cmpOr(why, sess.lastErr)
	s.record(call)
}

// relayRealtime answers the client's upgrade and passes frames between it
// and up, the session opened upstream, until one side ends, magpie does,
// or the key it was opened with may no longer be used. It gives the
// session's status and, for one that broke, why; 0 for one magpie ended
// before it began, as it was ending itself. The client has been answered
// in every case.
func (s *Server) relayRealtime(ctx context.Context, w http.ResponseWriter, r *http.Request, up *websocket.Conn, sess *realtimeSession) (status int, why string) {
	var accept []string
	if sp := up.Subprotocol(); sp != "" {
		accept = []string{sp}
	}
	// Capture the interval before the upgrade lets the client proceed
	keyCheck := realtimeKeyCheck
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: accept})
	if err != nil {
		up.Close(websocket.StatusGoingAway, "")
		return http.StatusBadRequest, "the client's WebSocket handshake failed: " + err.Error()
	}
	defer client.CloseNow()
	client.SetReadLimit(realtimeReadLimit)
	if !s.realtimes.add(client) {
		client.Close(websocket.StatusGoingAway, "MegaPie is restarting")
		up.Close(websocket.StatusGoingAway, "")
		return 0, ""
	}
	defer s.realtimes.remove(client)

	check := newStreamCheck(r)
	if check.who.KeyID != "" {
		checking, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		defer func() { cancel(); <-done }()
		go func() {
			defer close(done)
			t := time.NewTicker(keyCheck)
			defer t.Stop()
			for {
				select {
				case <-checking.Done():
					return
				case <-t.C:
					if why := sess.refused(check); why != "" {
						log.Printf("realtime: closing %s's session to %s: %s", check.who.KeyName, sess.to, why)
						sess.stop(client, up, trimReason(why))
						return
					}
				}
			}
		}()
	}
	return sess.pipe(ctx, client, up)
}

func (rs *realtimeSession) refused(check *streamCheck) string {
	if !check.reachable() {
		return "MegaPie no longer accepts requests from this address"
	}
	now, on := access.Lately(check.who)
	if !on {
		return "the gateway key this session was opened with is no longer on"
	}
	// A session.update can already have selected a second model, such as
	// a transcription model. Reopen with the new filters (heldFrame).
	old := check.who.BeforeAgent()
	if now.ReadOnly || now.ModelsOff() || rs.asked == "" && heldKey(now) ||
		!slices.Equal(old.Models, now.Models) && !now.AllowsAllModelsOf(rs.to) ||
		!slices.Equal(old.Accounts, now.Accounts) && len(now.Accounts) > 0 ||
		old.Efforts != now.Efforts && !now.Efforts.Open() {
		return "the gateway key's permissions changed; reopen the session"
	}
	if now.Limited() {
		release, _, err := reserveFor(now, 0, 0, rs.asked, limitClock())
		var refused gwbudget.Refusal
		if errors.As(err, &refused) && refused.Held() {
			return "" // the session's own hold isn't spend
		}
		if err != nil {
			return err.Error()
		}
		release()
	}
	return ""
}

// realtimeUpgrade: r opens a realtime session, or joins Codex's voice call
// (codexVoice), a GET that spends as a chat does, so a key's limits and
// slots hold it (keyLimited, keySlots).
func realtimeUpgrade(r *http.Request) bool {
	return r.Method == http.MethodGet && (r.URL.Path == "/v1/realtime" || r.URL.Path == "/realtime" || r.URL.Path == voiceLivePath) && wantsSocket(r)
}

// sameOriginSocket: the upgrade has no Origin (a program's client), or
// one at the address it was sent to, as coder/websocket's own check
// takes it.
func sameOriginSocket(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && u.Host != "" && strings.EqualFold(u.Host, r.Host)
}

// realtimeSubprotocols are the subprotocols the client offered, less
// the ones a browser carries an OpenAI key or organization in, which are
// never passed on.
func realtimeSubprotocols(h http.Header) []string {
	var out []string
	for _, v := range h.Values("Sec-WebSocket-Protocol") {
		for _, p := range strings.Split(v, ",") {
			p = strings.TrimSpace(p)
			if p == "" || strings.HasPrefix(p, "openai-insecure-api-key.") || strings.HasPrefix(p, "openai-organization.") || strings.HasPrefix(p, "openai-project.") {
				continue
			}
			out = append(out, p)
		}
	}
	return out
}

// resolveRealtimeModel finds the model's provider as a chat's is found;
// a bare id no provider lists (the Token Plan's hosts list nothing) goes
// to the one DashScope provider turned on, when there is one.
func resolveRealtimeModel(r *http.Request, asked string) (provider.Provider, string, int, string) {
	if p, model, ok := provider.Resolve(asked); ok {
		return p, model, 0, ""
	}
	if off, isOff := provider.SwitchedOff(asked); isOff && nameTold(r, asked) {
		return provider.Provider{}, "", http.StatusNotFound, switchedOff(off, asked)
	}
	if strings.Contains(asked, "/") {
		return provider.Provider{}, "", http.StatusNotFound, unknownModel(r, asked, "")
	}
	var found []provider.Provider
	for _, p := range provider.All() {
		if p.On() && !p.DecideOnly() && dashScopeBase(p.OpenAIBase()) {
			found = append(found, p)
		}
	}
	switch len(found) {
	case 1:
		return found[0], asked, 0, ""
	case 0:
		return provider.Provider{}, "", http.StatusNotFound, unknownModel(r, asked, "")
	}
	// the ones a gateway key held to some models may use alone are named
	ids := make([]string, 0, len(found))
	who, held := keyListHolds(r)
	for _, p := range found {
		if !held || who.ListsModel(&p, asked) {
			ids = append(ids, p.ID+"/"+asked)
		}
	}
	if len(ids) == 0 {
		return provider.Provider{}, "", http.StatusNotFound, unknownModel(r, asked, "")
	}
	return provider.Provider{}, "", http.StatusNotFound, fmt.Sprintf("more than one provider may serve %s: name one, as %s", asked, strings.Join(ids, " or "))
}

func dashScopeBase(base string) bool {
	return strings.HasSuffix(strings.TrimRight(base, "/"), "/compatible-mode/v1")
}

// realtimeURL is where the provider takes a realtime session for model,
// by the provider's own id of it, or why it takes none.
func realtimeURL(p provider.Provider, model string) (string, string) {
	base := strings.TrimRight(p.OpenAIBase(), "/")
	if base == "" {
		return "", p.Name + " has no OpenAI-style API, so no Realtime API"
	}
	u, err := url.Parse(base)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", p.Name + "'s address isn't one a WebSocket is opened at"
	}
	switch {
	case dashScopeBase(base):
		u.Path = strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/compatible-mode/v1") + "/api-ws/v1/realtime"
	case isOpenRouter(p):
		// not beside its /api/v1, where /realtime is a 404
		// (openrouter.ai/docs/guides/overview/multimodal/realtime)
		u.Path = "/api/alpha/realtime"
	default:
		u.Path = strings.TrimRight(u.Path, "/") + "/realtime"
	}
	q := u.Query()
	q.Set("model", model)
	u.RawQuery = q.Encode()
	return u.String(), ""
}

// openRouterOptions is u with the client's own query parameters:
// OpenRouter serves some realtime models in their vendor's protocol, and
// ElevenLabs' and AssemblyAI's take the language and the sample rate
// there. They are masked as a frame is. One that names a model stays
// out, since the key was checked for the session's model alone, and so
// does what was meant for magpie.
func openRouterOptions(u string, r *http.Request) (string, error) {
	asked := r.URL.Query()
	for k := range asked {
		if name := strings.ToLower(k); strings.Contains(name, "model") || slices.Contains([]string{"key", "api_key", "token", SelfParam}, name) {
			delete(asked, k)
		}
	}
	if len(asked) == 0 {
		return u, nil
	}
	return u + "&" + asked.Encode(), nil
}

// dialRealtime opens the session at the provider's realtime address,
// signed as its requests are. Its connection lives as long as ctx; the
// handshake has realtimeDial. A refusal's code is the vendor's.
func (s *Server) dialRealtime(ctx context.Context, r *http.Request, p provider.Provider, u string, subprotocols []string) (*websocket.Conn, int, error) {
	ctx = s.metered(p.Via(ctx), p, "") // counted against its MaxRPM (rpm.go)
	dctx, cancel := context.WithCancel(ctx)
	timer := time.AfterFunc(realtimeDial, cancel)
	defer timer.Stop()
	req, err := http.NewRequestWithContext(dctx, http.MethodGet, u, nil)
	if err != nil {
		cancel()
		return nil, http.StatusBadRequest, err
	}
	stampUA(dctx, p, req.Header)
	if p.IsRemoteMagpie() {
		req.Header.Set("User-Agent", "magpie/"+Version)
		passOnCaller(dctx, req)
		if err := passOnHold(dctx, req, p); err != nil {
			cancel()
			return nil, http.StatusForbidden, err
		}
	}
	// OpenAI's beta Realtime API asks for its header
	if v := r.Header.Get("OpenAI-Beta"); v != "" {
		req.Header.Set("OpenAI-Beta", v)
	}
	proto := provider.Chat
	if geminiLive(ctx) {
		proto = provider.Gemini
	}
	if err := p.Sign(dctx, req, proto, nil); err != nil {
		cancel()
		return nil, http.StatusBadGateway, err
	}
	conn, res, err := websocket.Dial(dctx, u, &websocket.DialOptions{
		HTTPClient:   &http.Client{Transport: s.client.Transport, CheckRedirect: provider.KeepsCredentials},
		HTTPHeader:   req.Header,
		Subprotocols: subprotocols,
	})
	if err != nil {
		timedOut := !timer.Stop() && ctx.Err() == nil
		cancel()
		host := provider.HostOf(u)
		if res != nil && res.StatusCode >= 300 {
			var b []byte
			if res.Body != nil {
				b, _ = io.ReadAll(io.LimitReader(res.Body, 64<<10))
				res.Body.Close()
			}
			hint := ""
			if res.StatusCode == http.StatusNotFound || res.StatusCode == http.StatusMethodNotAllowed {
				hint = " — " + p.Name + " may not serve the Realtime API"
			}
			return nil, res.StatusCode, fmt.Errorf("%s: %d %s%s%s", host, res.StatusCode, http.StatusText(res.StatusCode), vendorSaid(provider.VendorMessage(bytes.TrimSpace(b))), hint)
		}
		if timedOut {
			return nil, http.StatusGatewayTimeout, fmt.Errorf("%s didn't open the session in %s", host, realtimeDial)
		}
		return nil, http.StatusBadGateway, fmt.Errorf("%s: %v", host, err)
	}
	// the connection is the session's: cancel ends it with ctx
	context.AfterFunc(ctx, cancel)
	return conn, http.StatusSwitchingProtocols, nil
}

// realtimeMask masks the client's frames and puts the values back in the
// vendor's.

// audioFrame: a frame that carries base64 audio and nothing else, which
// isn't masked (a run of base64 can look like a key) or read for values.
func audioFrame(typ string) bool {
	return typ == "input_audio_buffer.append" || strings.HasSuffix(typ, "input_audio.append") || strings.HasSuffix(typ, "audio.delta")
}

type realtimeSession struct {
	to    string        // who serves it, for the log
	host  string        // and where, for what the client is told
	asked string        // the model the client named
	hold  *realtimeHold // for a gateway key held to some models
	// levels is a client's frame within the thinking levels of its key; nil
	// for one held to none
	levels func([]byte) []byte
	// done takes a response's usage as it ends; nil for a session whose
	// usage isn't counted
	done func(status int, u Usage)
	// live: the session speaks Gemini Live's protocol (geminiLive)
	live bool

	// stopped is why magpie ended the session itself (stop); nil while it
	// hasn't
	stopped atomic.Pointer[string]
	// heldBack, if whoever opened the session wants to know, is set before
	// it ends for a frame held back: a vendor closes with the same code
	heldBack *atomic.Bool

	mu      sync.Mutex
	total   Usage
	lastErr string
	turn    *Usage // a Gemini Live turn's usage as last said, not counted yet
}

// stop ends the session for a reason of magpie's own, which only the
// client is told.
func (rs *realtimeSession) stop(client, up *websocket.Conn, reason string) {
	rs.stopped.Store(&reason)
	go up.Close(websocket.StatusPolicyViolation, "")
	client.Close(websocket.StatusPolicyViolation, reason)
}

// realtimeHeldBack is the context's key for a session's heldBack.
type realtimeHeldBack struct{}

// realtimeEndWait is how long a side that couldn't be written to has to
// say how it ended: what it sent before it went is read first.
var realtimeEndWait = 5 * time.Second

// pipe passes frames both ways until one side ends, then closes the
// other with the same code; it gives the session's status and, for one
// that broke, why.
//
// Which side ended is told by whose connection the error is from, not by
// which copy met it. A side that closes stops taking frames a moment
// before its own reader says so, so the copy writing to it can end first:
// a client that hung up as the vendor spoke was recorded as the vendor's
// 502, and the vendor told 1011 (#11238).
func (rs *realtimeSession) pipe(ctx context.Context, client, up *websocket.Conn) (int, string) {
	type end struct {
		fromClient bool // the client ended it, else the vendor
		unsent     bool // known by a frame it didn't take, which never says why
		err        error
	}
	ends := make(chan end, 2)
	run := func(from, to *websocket.Conn, fromClient bool) {
		err := rs.copy(ctx, from, to, fromClient)
		var un realtimeUnsent
		if errors.As(err, &un) {
			ends <- end{!fromClient, true, un.err}
			return
		}
		ends <- end{fromClient, false, err}
	}
	go run(client, up, true)
	go run(up, client, false)
	e, left := <-ends, 1
	if e.unsent {
		wait := time.NewTimer(realtimeEndWait)
		defer wait.Stop()
		select {
		case other := <-ends:
			left = 0
			if !other.unsent { // that side's own close, with its code
				e = other
			}
		case <-wait.C:
		}
	}
	code, reason := websocket.CloseStatus(e.err), ""
	var ce websocket.CloseError
	if errors.As(e.err, &ce) {
		reason = ce.Reason
	}
	status, why := http.StatusOK, ""
	host := rs.host
	var held realtimeHeld
	stopped := rs.stopped.Load()
	switch {
	case stopped != nil:
		// magpie's own end, which each side only answers
		code, reason = websocket.StatusPolicyViolation, *stopped
	case errors.As(e.err, &held):
		// a frame held back: the session ends, nothing of it sent
		status, why = http.StatusForbidden, held.err.Error()
		if errors.Is(held.err, errRealtimeNotJSON) {
			status = http.StatusBadRequest
		}
		code, reason = websocket.StatusPolicyViolation, trimReason(why)
		if rs.heldBack != nil {
			rs.heldBack.Store(true)
		}
	case code == -1 || code == websocket.StatusNoStatusRcvd || code == websocket.StatusAbnormalClosure || code == websocket.StatusTLSHandshake:
		if e.fromClient {
			code, reason = websocket.StatusGoingAway, ""
		} else {
			status, why = http.StatusBadGateway, host+" ended the session: "+e.err.Error()
			code, reason = websocket.StatusInternalError, trimReason(why)
		}
	case !e.fromClient && code != websocket.StatusNormalClosure && code != websocket.StatusGoingAway:
		status, why = http.StatusBadGateway, fmt.Sprintf("%s closed the session %d %s", host, code, reason)
	}
	forVendor := reason
	if stopped != nil {
		forVendor = ""
	}
	// both closed at once: each waits for its peer's close frame
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); client.Close(code, reason) }()
	go func() { defer wg.Done(); up.Close(code, forVendor) }()
	wg.Wait()
	for ; left > 0; left-- {
		<-ends
	}
	return status, why
}

// trimReason fits a close frame's reason, 123 bytes at most.
func trimReason(s string) string {
	if len(s) <= 123 {
		return s
	}
	s = s[:120]
	for len(s) > 0 && !utf8Start(s[len(s)-1]) {
		s = s[:len(s)-1]
	}
	if len(s) > 0 {
		s = s[:len(s)-1]
	}
	return s + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// Realtime events can name additional models after the session opens.
type realtimeHold struct {
	key, to  string // for the log
	upstream string // the session's model, as the vendor knows it
	names    *heldNames
	told     bool
}

// errRealtimeNotJSON ends a held key's session: what can't be read can't
// be held.
var errRealtimeNotJSON = errors.New("a gateway key held to some models sends JSON events only in a realtime session")

// out is a client's frame without the models its key may not use
// (heldFrame), or the error to hold it back for. An event in a binary
// frame is read as one in a text frame; any other is audio.
func (rh *realtimeHold) out(typ websocket.MessageType, b []byte) ([]byte, error) {
	h := &heldNames{upstream: rh.upstream, allowed: func(model string) bool {
		if rh.names.allowed(model) {
			return true
		}
		if !rh.told {
			rh.told = true
			log.Printf("realtime: the gateway key %s may not use %.200q, so it is left out of its session to %s", rh.key, model, rh.to)
		}
		return false
	}}
	kept, ok := heldFrame(h, b)
	switch {
	case ok:
		return kept, nil
	case typ == websocket.MessageBinary:
		return b, nil
	}
	return nil, errRealtimeNotJSON
}

// realtimeHeld is a client frame refused by the key's model restrictions.
type realtimeHeld struct{ err error }

func (h realtimeHeld) Error() string { return h.err.Error() }

// realtimeUnsent is a frame that couldn't be passed on: the side it was
// for is gone, whichever side sent it.
type realtimeUnsent struct{ err error }

func (u realtimeUnsent) Error() string { return u.err.Error() }

// copy passes from's frames to to, holding a client's to its key's models
// and thinking levels and counting the vendor's usage, until from ends or to takes
// no more (realtimeUnsent).
func (rs *realtimeSession) copy(ctx context.Context, from, to *websocket.Conn, fromClient bool) error {
	for {
		typ, b, err := from.Read(ctx)
		if err != nil {
			return err
		}
		if fromClient && rs.hold != nil {
			if b, err = rs.hold.out(typ, b); err != nil {
				return realtimeHeld{err}
			}
		}
		if fromClient && rs.levels != nil {
			b = rs.levels(b)
		}
		if typ == websocket.MessageText {
			kind := topGet(b, "type").String()
			switch {
			case audioFrame(kind):
			case fromClient && rs.live && liveAudio(b):
			case !fromClient:
				rs.heard(kind, b)
			}
		}
		if err := to.Write(ctx, typ, b); err != nil {
			return realtimeUnsent{err}
		}
	}
}

// heard reads a vendor event: a response.done's usage is counted (done),
// an error kept for the record.
func (rs *realtimeSession) heard(kind string, b []byte) {
	if rs.live {
		rs.heardLive(b)
		return
	}
	switch kind {
	case "error":
		rs.mu.Lock()
		rs.lastErr = topGet(b, "error").Get("message").String()
		rs.mu.Unlock()
	case "response.done":
		u := topGet(b, "response").Get("usage")
		if rs.done == nil || !u.Exists() {
			return
		}
		in, out := int(u.Get("input_tokens").Int()), int(u.Get("output_tokens").Int())
		cached := int(u.Get("input_token_details.cached_tokens").Int())
		if cached == 0 {
			cached = int(u.Get("input_tokens_details.cached_tokens").Int())
		}
		cached = min(cached, in)
		in -= cached // the ledger's input leaves out what was read from the cache
		rs.mu.Lock()
		rs.total.Input += in
		rs.total.Output += out
		rs.total.CacheRead += cached
		rs.mu.Unlock()
		status := http.StatusOK
		if st := topGet(b, "response").Get("status").String(); st == "failed" {
			status = http.StatusBadGateway
		}
		rs.done(status, Usage{Input: in, Output: out, CacheRead: cached})
	}
}

// recordRealtime counts one response of r's session on c, its model asked for
// as sent, as a call of its own in the usage ledger.
func recordRealtime(r *http.Request, c *candidate, asked, sent string, status int, u Usage) {
	who := callerOf(r)
	call := Call{Time: time.Now(), Agent: who.agent, Via: who.via, Model: asked, Status: status, Usage: u}
	rec := call.usageRecord(billedOn(&c.p, c.model), 1)
	rec.Operation = "realtime"
	if sent != c.model {
		rec.Wire = sent
	}
	appendUsage(r, rec)
}
