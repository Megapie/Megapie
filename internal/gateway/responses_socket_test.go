package gateway

import (
	"net/http"
	"net/http/httptest"

	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// faithleysath (#5781, from matrix0487 on Discord): a Responses API
// provider, a relay that speaks the Responses WebSocket as chatgpt.com
// does, can have its turns go over that socket with `magpie provider set
// <id> socket=auto|on`. These tests are those turns against a fake
// upstream on this computer.

// relaySocket adds a Responses provider "relay" at the fake upstream f
// answers (counting every handshake asked for, a refused one's too) with
// Socket sock, and returns the upstream.
func relaySocket(t *testing.T, f *fakeSocketBackend, sock string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	noRests()
	t.Cleanup(noRests)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	f.path = "/v1/responses"
	var asked atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			asked.Add(1)
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(up.Close)
	addRelay(t, "relay", up.URL, sock)
	return up, &asked
}

func addRelay(t *testing.T, id, base, sock string) {
	t.Helper()
	p := provider.Provider{ID: id, Name: id, Key: "sk-" + id, Models: []string{"m1"}, Responses: base + "/v1", Socket: sock}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

func relayPost(t *testing.T, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "pong") ||
		!strings.Contains(rec.Body.String(), "event: response.completed\n") {
		t.Fatalf("%d, a reply without its end: %s", rec.Code, rec.Body.String())
	}
	return rec
}

const relayPing = `{"model":"relay/m1","stream":true,"input":"ping"}`

func TestResponsesProviderTurnGoesOverWebSocket(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{whole: true}
	f.frames = keptReply(f)
	relaySocket(t, f, provider.SocketAuto)

	rec := relayPost(t, relayPing)
	if posts, sockets := f.counts(); posts != 0 || sockets != 1 {
		t.Fatalf("%d HTTP posts, %d socket turns; want the turn on the socket", posts, sockets)
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		t.Errorf("Content-Type %q, want the stream's", ct)
	}
	turn := f.turn(0)
	if got := turn.header.Get("Authorization"); got != "Bearer sk-relay" {
		t.Errorf("handshake Authorization %q, want the provider's key", got)
	}
	if got := turn.header.Get("OpenAI-Beta"); got != codexSocketBeta {
		t.Errorf("OpenAI-Beta %q", got)
	}
	m := gjson.ParseBytes(turn.msg)
	if m.Get("type").String() != "response.create" || m.Get("model").String() != "m1" || m.Get("input").String() != "ping" {
		t.Errorf("message %s", turn.msg)
	}
}

// A provider at a plain http address without Socket never dials one;
// not even when another provider on the same host has it set.
func TestResponsesProviderWithoutSocketNeverDials(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{whole: true}
	f.frames = keptReply(f)
	up, asked := relaySocket(t, f, "")
	addRelay(t, "near", up.URL, provider.SocketOn)

	relayPost(t, relayPing)
	if posts, _ := f.counts(); posts != 1 || asked.Load() != 0 {
		t.Fatalf("%d posts, %d handshakes; want HTTP alone", posts, asked.Load())
	}
	relayPost(t, strings.Replace(relayPing, "relay/m1", "near/m1", 1))
	if posts, sockets := f.counts(); posts != 1 || sockets != 1 {
		t.Fatalf("the provider with Socket: %d posts, %d socket turns", posts, sockets)
	}
	relayPost(t, relayPing)
	if posts, _ := f.counts(); posts != 2 || asked.Load() != 1 {
		t.Fatalf("after the other's socket: %d posts, %d handshakes; want HTTP alone", posts, asked.Load())
	}
}

// A conversation's next turn goes on its kept socket as a delta after
// previous_response_id, as chatgpt.com's does.
func TestResponsesProviderKeptSocketSendsTheDelta(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	f.frames = keptReply(f)
	relaySocket(t, f, provider.SocketAuto)

	relayPost(t, keptTurn("conv-1", "relay/m1", userPing))
	relayPost(t, keptTurn("conv-1", "relay/m1", userPing, asstPong, userAgain))
	if posts, sockets := f.counts(); posts != 0 || sockets != 2 || f.opened() != 1 {
		t.Fatalf("%d posts, %d turns on %d sockets; want both turns on one socket", posts, sockets, f.opened())
	}
	second := gjson.ParseBytes(f.turn(1).msg)
	if got := second.Get("previous_response_id").String(); got != "resp-1" {
		t.Errorf("previous_response_id %q, want resp-1: %s", got, f.turn(1).msg)
	}
	if in := second.Get("input").Array(); len(in) != 1 || in[0].Get("content.0.text").String() != "again" {
		t.Errorf("delta input %s, want only the new user message", second.Get("input").Raw)
	}
}

// A thread/sample prediction names the same thread as the user's turns,
// but its reply must not replace the one the user continues (#10357).
func TestResponsesThreadSampleKeepsItsOwnSocket(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	f.frames = keptReply(f)
	relaySocket(t, f, provider.SocketOn)

	post := func(items ...string) {
		relayPost(t, keptTurn("conv-1", "relay/m1", items...))
	}
	sample := func(items ...string) {
		body := keptTurn("conv-1", "relay/m1", items...)
		relayPost(t, body[:len(body)-1]+`,"client_metadata":{"thread_source":"thread_sample"}}`)
	}
	predict := strings.Replace(userPing, "ping", "Predict the next message", 1)
	post(userPing)
	sample(predict)
	post(userPing, asstPong, userAgain)
	sample(predict, asstPong, userAgain)

	if posts, turns := f.counts(); posts != 0 || turns != 4 || f.opened() != 2 {
		t.Fatalf("%d posts, %d turns on %d sockets; want four turns on two sockets", posts, turns, f.opened())
	}
	for i, want := range []string{"resp-1", "resp-2"} {
		turn := gjson.ParseBytes(f.turn(i + 2).msg)
		if turn.Get("previous_response_id").String() != want || len(turn.Get("input").Array()) != 1 {
			t.Errorf("turn %d: want only the new input after %s, got %s", i+3, want, turn.Raw)
		}
	}
}

// The socket's reply is said to be the event stream it is, as the
// provider's HTTP reply is, for whatever reads its headers.
func TestResponsesProviderSocketReplyIsAStream(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{whole: true, path: "/v1/responses"}
	f.frames = keptReply(f)
	up := httptest.NewServer(f)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "relay", Key: "k", Responses: up.URL + "/v1", Socket: provider.SocketAuto}
	body := relayPing
	req, err := http.NewRequestWithContext(p.Via(t.Context()), "POST", up.URL+"/v1/responses", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	res, err := codexSocket{next: http.DefaultTransport}.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if _, sockets := f.counts(); sockets != 1 {
		t.Fatalf("%d socket turns", sockets)
	}
	if ct := res.Header.Get("Content-Type"); ct != "text/event-stream" {
		t.Errorf("Content-Type %q", ct)
	}
}

// openAIAt adds "oai", a key's provider at OpenAI's own Responses URL
// with Socket sock, whose api.openai.com is connected to the fake f on
// this computer (Resolve, its test certificate let through), so nothing
// reaches the network. It returns the handshakes the fake was asked for.
func openAIAt(t *testing.T, f *fakeSocketBackend, sock string) *atomic.Int32 {
	t.Helper()
	return httpsAt(t, f, "oai", "api.openai.com", sock)
}

// httpsAt adds provider id at https://host/v1 with Socket sock, host
// connected to the fake f as openAIAt's is.
func httpsAt(t *testing.T, f *fakeSocketBackend, id, host, sock string) *atomic.Int32 {
	t.Helper()
	noRests()
	t.Cleanup(noRests)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	f.path = "/v1/responses"
	var asked atomic.Int32
	up := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != host {
			http.Error(w, "host "+r.Host, http.StatusMisdirectedRequest)
			return
		}
		if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			asked.Add(1)
		}
		f.ServeHTTP(w, r)
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: id, Name: id, Key: "sk-" + id, Models: []string{"m1"}, Responses: "https://" + host + "/v1", Socket: sock,
		InsecureTLS: true, Resolve: map[string][]string{host: {up.Listener.Addr().String()}}}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return &asked
}

// KawaiiZapic on X: Codex on an OpenAI API key sent the whole
// conversation up every turn, since Codex says store false and only the
// Responses WebSocket keeps a turn for the next one then. Codex's own
// OpenAI provider speaks that socket to api.openai.com, and so does magpie
// now with Socket unset: the second turn is the new input alone after
// previous_response_id, on the first turn's socket.
func TestOpenAIProviderTurnsGoOverWebSocketByDefault(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	f.frames = keptReply(f)
	asked := openAIAt(t, f, "")

	relayPost(t, keptTurn("conv-1", "oai/m1", userPing))
	relayPost(t, keptTurn("conv-1", "oai/m1", userPing, asstPong, userAgain))
	if posts, sockets := f.counts(); posts != 0 || sockets != 2 || asked.Load() != 1 {
		t.Fatalf("%d HTTP posts, %d socket turns on %d handshakes; want both turns on one socket", posts, sockets, asked.Load())
	}
	second := gjson.ParseBytes(f.turn(1).msg)
	if got := second.Get("previous_response_id").String(); got != "resp-1" {
		t.Errorf("previous_response_id %q, want resp-1: %s", got, f.turn(1).msg)
	}
	if in := second.Get("input").Array(); len(in) != 1 || in[0].Get("content.0.text").String() != "again" {
		t.Errorf("delta input %s, want only the new user message", second.Get("input").Raw)
	}
}

// Set off, OpenAI's API is spoken HTTP alone, as before.
func TestOpenAIProviderSocketOffNeverDials(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	f.frames = keptReply(f)
	asked := openAIAt(t, f, provider.SocketOff)

	relayPost(t, keptTurn("conv-1", "oai/m1", userPing))
	relayPost(t, keptTurn("conv-1", "oai/m1", userPing, asstPong, userAgain))
	if posts, _ := f.counts(); posts != 2 || asked.Load() != 0 {
		t.Fatalf("%d posts, %d handshakes; want HTTP alone", posts, asked.Load())
	}
}

// #10309 (pdzebkbd0701 on Discord): a New API relay counted no cached
// tokens over the socket and did over HTTP. A relay at an https
// Responses address with Socket unset is never asked for the socket;
// both turns go over HTTP.
func TestRelayUnsetGoesOverHTTP(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	f.frames = keptReply(f)
	asked := httpsAt(t, f, "relay", "relay.example", "")

	relayPost(t, keptTurn("conv-1", "relay/m1", userPing))
	relayPost(t, keptTurn("conv-1", "relay/m1", userPing, asstPong, userAgain))
	if posts, sockets := f.counts(); posts != 2 || sockets != 0 || asked.Load() != 0 {
		t.Fatalf("%d HTTP posts, %d socket turns on %d handshakes; want HTTP alone", posts, sockets, asked.Load())
	}
}

// KawaiiZapic on X, then the owner: relays too. A relay at an https
// Responses address whose WebSocket the user ticked (auto) has its turns
// go over the socket, the next one as the new input after
// previous_response_id, while the relay says it answered after that
// response.
func TestRelayTurnsGoOverWebSocketWhenTicked(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	f.frames = keptReply(f)
	asked := httpsAt(t, f, "relay", "relay.example", provider.SocketAuto)

	relayPost(t, keptTurn("conv-1", "relay/m1", userPing))
	rec := relayPost(t, keptTurn("conv-1", "relay/m1", userPing, asstPong, userAgain))
	if posts, sockets := f.counts(); posts != 0 || sockets != 2 || asked.Load() != 1 {
		t.Fatalf("%d HTTP posts, %d socket turns on %d handshakes; want both turns on one socket", posts, sockets, asked.Load())
	}
	second := gjson.ParseBytes(f.turn(1).msg)
	if got := second.Get("previous_response_id").String(); got != "resp-1" {
		t.Errorf("previous_response_id %q, want resp-1: %s", got, f.turn(1).msg)
	}
	if in := second.Get("input").Array(); len(in) != 1 {
		t.Errorf("delta input %s, want only the new user message", second.Get("input").Raw)
	}
	if n := strings.Count(rec.Body.String(), "event: response.created\n"); n != 1 {
		t.Errorf("%d response.created: %s", n, rec.Body.String())
	}
}

func ignoredDelta(t *testing.T, conversation string) {
	t.Helper()
	r := keysCall(New().Handler(), "POST", "/v1/responses", fromHere, "", keptTurn(conversation, "relay/m1", userPing, asstPong, userAgain))
	if r.Code != 502 || !strings.Contains(r.Body.String(), "did not resume the previous response") || strings.Contains(r.Body.String(), "response.created") {
		t.Fatalf("%d %s", r.Code, r.Body)
	}
}

func TestRelayDeltaMissingEchoFailsWithoutResubmission(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	reply := keptReply(f)
	f.frames = func(turn socketTurn) []string {
		turn.msg = []byte(`{}`) // as though it never read previous_response_id
		return reply(turn)
	}
	httpsAt(t, f, "relay", "relay.example", provider.SocketAuto)

	relayPost(t, keptTurn("conv-1", "relay/m1", userPing))
	ignoredDelta(t, "conv-1")
	if posts, sockets := f.counts(); posts != 0 || sockets != 2 || f.opened() != 1 {
		t.Fatalf("%d posts, %d turns on %d sockets", posts, sockets, f.opened())
	}
	if !gjson.GetBytes(f.turn(1).msg, "previous_response_id").Exists() {
		t.Fatalf("the second turn wasn't tried as a delta: %s", f.turn(1).msg)
	}
	relayPost(t, keptTurn("conv-1", "relay/m1", userPing, asstPong, userAgain, asstPong, userPing))
	third := f.turn(2)
	if third.socket != 2 || gjson.GetBytes(third.msg, "previous_response_id").Exists() ||
		len(gjson.GetBytes(third.msg, "input").Array()) != 5 {
		t.Errorf("the next turn on socket %d: %s; want it whole on a new socket", third.socket, third.msg)
	}
}

func TestRelayDeltaFailureDoesNotAffectOtherConversations(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	reply := keptReply(f)
	f.frames = func(turn socketTurn) []string {
		if gjson.GetBytes(turn.msg, "prompt_cache_key").String() == "conv-a" {
			turn.msg = []byte(`{}`) // conv-a's delta is answered without its echo
		}
		return reply(turn)
	}
	httpsAt(t, f, "relay", "relay.example", provider.SocketAuto)

	relayPost(t, keptTurn("conv-a", "relay/m1", userPing))
	ignoredDelta(t, "conv-a")
	if posts, sockets := f.counts(); posts != 0 || sockets != 2 {
		t.Fatalf("%d posts, %d socket turns", posts, sockets)
	}
	relayPost(t, keptTurn("conv-b", "relay/m1", userPing))
	rec := relayPost(t, keptTurn("conv-b", "relay/m1", userPing, asstPong, userAgain))
	b := f.turn(3)
	if got := gjson.GetBytes(b.msg, "previous_response_id").String(); got != "resp-3" || len(gjson.GetBytes(b.msg, "input").Array()) != 1 {
		t.Fatalf("conv-b's second turn: %s; want a delta after resp-3, as conv-a's missing echo is conv-a's", b.msg)
	}
	if n := strings.Count(rec.Body.String(), "event: response.created\n"); n != 1 {
		t.Errorf("%d response.created: %s", n, rec.Body.String())
	}
}

func TestRelayDeltaFailureDoesNotDisableSubsequentDeltas(t *testing.T) {
	socketOn(t)
	f := &fakeSocketBackend{keep: true, whole: true}
	reply := keptReply(f)
	var dropped atomic.Bool
	f.frames = func(turn socketTurn) []string {
		if gjson.GetBytes(turn.msg, "previous_response_id").Exists() && !dropped.Swap(true) {
			turn.msg = []byte(`{}`) // the first delta alone loses its echo
		}
		return reply(turn)
	}
	httpsAt(t, f, "relay", "relay.example", provider.SocketAuto)

	relayPost(t, keptTurn("conv-a", "relay/m1", userPing))
	ignoredDelta(t, "conv-a")
	turn3 := keptTurn("conv-a", "relay/m1", userPing, asstPong, userAgain, asstPong, userPing)
	relayPost(t, turn3)
	if m := f.turn(2).msg; gjson.GetBytes(m, "previous_response_id").Exists() {
		t.Fatalf("new socket must carry the next client's full input: %s", m)
	}
	rec := relayPost(t, keptTurn("conv-a", "relay/m1", userPing, asstPong, userAgain, asstPong, userPing, asstPong, userAgain))
	if posts, sockets := f.counts(); posts != 0 || sockets != 4 {
		t.Fatalf("%d posts, %d socket turns; want each turn once after the dropped delta", posts, sockets)
	}
	probe := f.turn(3)
	if got := gjson.GetBytes(probe.msg, "previous_response_id").String(); got != "resp-3" || len(gjson.GetBytes(probe.msg, "input").Array()) != 1 {
		t.Fatalf("the next delta: %s; want a delta after resp-3", probe.msg)
	}
	if n := strings.Count(rec.Body.String(), "event: response.created\n"); n != 1 || !strings.Contains(rec.Body.String(), `"id":"resp-4"`) {
		t.Errorf("%d response.created; want the delta's reply: %s", n, rec.Body.String())
	}
}

func TestSocketHandshakeReturnsItsOwnError(t *testing.T) {
	raw := `{"error":{"code":"spend_limit_reached","type":"rate_limit_error","message":"budget spent ` + strings.Repeat("x", 2048) + `"}}`
	for _, mode := range []string{provider.SocketAuto, provider.SocketOn} {
		t.Run(mode, func(t *testing.T) {
			fresh(t)
			socketOn(t)
			var gets, posts atomic.Int32
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					gets.Add(1)
				} else {
					posts.Add(1)
				}
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Retry-After", "91")
				w.Header().Set("X-Request-Id", "handshake")
				w.WriteHeader(429)
				w.Write([]byte(raw))
			}))
			t.Cleanup(up.Close)
			addRelay(t, "relay", up.URL, mode)
			h := New().Handler()
			for i := int32(1); i <= 2; i++ {
				r := keysCall(h, "POST", "/v1/responses", fromHere, "", relayPing)
				if r.Code != 429 || r.Body.String() != raw || r.Header().Get("Retry-After") != "91" || r.Header().Get("X-Request-Id") != "handshake" || gets.Load() != i || posts.Load() != 0 {
					t.Fatalf("GET/POST %d/%d, got %d %.300s", gets.Load(), posts.Load(), r.Code, r.Body)
				}
			}
		})
	}
}

func TestSocketTurnNeverChangesTransport(t *testing.T) {
	for name, frame := range map[string]string{
		"error":  `{"type":"error","status":503,"error":{"code":"server_is_overloaded","message":"try later","headers":{"set-cookie":"private-data","x-should-retry":"true"}},"headers":{"retry-after":"3","authorization":"private-data","x-request-id":"req-socket"},"meta":"other"}`,
		"closed": "",
		"limit":  `{"type":"error","status":429,"error":{"code":"websocket_connection_limit_reached","message":"too many turns"}}`,
	} {
		t.Run(name, func(t *testing.T) {
			socketOn(t)
			f := &fakeSocketBackend{whole: true, frames: func(socketTurn) []string {
				if frame == "" {
					return nil
				}
				return []string{frame}
			}}
			_, asked := relaySocket(t, f, provider.SocketAuto)
			r := keysCall(New().Handler(), "POST", "/v1/responses", fromHere, "", relayPing)
			if posts, sockets := f.counts(); posts != 0 || sockets != 1 || asked.Load() != 1 || r.Code < 400 || strings.Contains(r.Body.String(), "pong") {
				t.Fatalf("POST/turns/upgrades %d/%d/%d, got %d %.240s", posts, sockets, asked.Load(), r.Code, r.Body)
			}
			if name == "error" && (strings.Contains(r.Body.String(), "private-data") || r.Header().Get("Set-Cookie") != "" || r.Header().Get("X-Should-Retry") != "true" || r.Header().Get("X-Request-ID") != "req-socket" || r.Code != 503 || r.Header().Get("Retry-After") != "3" || !strings.Contains(r.Body.String(), "server_is_overloaded")) {
				t.Errorf("error: %d %v %s", r.Code, r.Header(), r.Body)
			}
			if name == "limit" && (r.Code != 429 || !strings.Contains(r.Body.String(), "websocket_connection_limit_reached")) {
				t.Errorf("error: %d %s", r.Code, r.Body)
			}
		})
	}
}
