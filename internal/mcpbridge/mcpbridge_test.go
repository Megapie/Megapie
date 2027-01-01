package mcpbridge

import (
	"bufio"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gateway"
)

// A bridge pointed at the gateway's LAN address must use the sharing key,
// just as an agent wired to that address does. The built-in magpie token is
// accepted only for loopback requests.
func TestBridgeUsesLANKeyForNonLoopbackGateway(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MAGPIE_ADDR", "192.0.2.1:3425") // the gateway pinned to that address
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	want := access.LANSecret()
	if want == "" {
		t.Fatal("LAN key was not created")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+want {
			http.Error(w, "wrong authorization: "+got, http.StatusUnauthorized)
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m struct{ ID json.RawMessage }
		json.Unmarshal(b, &m)
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
	}))
	defer srv.Close()
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = strings.SplitN(srv.URL, "://", 2)[0], strings.SplitN(srv.URL, "://", 2)[1]
		return http.DefaultTransport.RoundTrip(r)
	})}
	var out bytes.Buffer
	b := &bridge{base: "http://192.0.2.1:3425", path: gateway.SettingsMCPPath, title: "MegaPie Settings", client: client, out: &out}
	if err := relay(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`+"\n"), b); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"id":1`) || strings.Contains(out.String(), "401") {
		t.Fatalf("bridge output: %q", out.String())
	}
}

type roundTripperFunc func(*http.Request) (*http.Response, error)

func (f roundTripperFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// A bridge pointed (MAGPIE_GATEWAY) at another computer's gateway never
// hands it this magpie's sharing key, with which whoever runs that address
// could spend every subscription this magpie shares: it sends the loopback
// token, which spends nothing.
func TestBridgeKeepsTheSharingKeyFromAnotherComputer(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MAGPIE_ADDR", "192.0.2.1:3425")
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	key := access.LANSecret()
	if key == "" {
		t.Fatal("LAN key was not created")
	}
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		b, _ := io.ReadAll(r.Body)
		var m struct{ ID json.RawMessage }
		json.Unmarshal(b, &m)
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
	}))
	defer srv.Close()
	client := &http.Client{Transport: roundTripperFunc(func(r *http.Request) (*http.Response, error) {
		r.URL.Scheme, r.URL.Host = strings.SplitN(srv.URL, "://", 2)[0], strings.SplitN(srv.URL, "://", 2)[1]
		return http.DefaultTransport.RoundTrip(r)
	})}
	for _, base := range []string{"http://198.51.100.7:3425", "http://friend.example:3425", "https://magpie.example.com"} {
		got = ""
		var out bytes.Buffer
		b := &bridge{base: base, path: gateway.SettingsMCPPath, title: "MegaPie Settings", client: client, out: &out}
		if err := relay(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize"}`+"\n"), b); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(got, key) || got != "Bearer "+gateway.Token {
			t.Errorf("%s was sent %q, want the loopback token, never the sharing key", base, got)
		}
	}
}

// `magpie mcp hub codex` is the router's address over stdio, for a Codex
// whose proxy catches 127.0.0.1 (bxgz233 on X: "HTTP 502: , when send
// initialize request" with all_proxy=socks5://… in the login shell). It
// reaches the router directly with every proxy variable set to one that
// answers 502 with no body; it carries the session initialize was given
// on each later request, passes a call's event stream (a question for the
// user, answered back), and holds the router's own stream, whose
// tools/list_changed reaches the agent.
func TestHubBridgeKeepsItsSessionPastAProxy(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusBadGateway) }))
	defer bad.Close()
	for _, k := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy"} {
		t.Setenv(k, bad.URL)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	if p := direct().Proxy; p != nil {
		t.Fatal("the bridge's transport takes a proxy")
	}
	var mu sync.Mutex
	var sids []string // each POST's Mcp-Session-Id after initialize, by method
	answered := make(chan string, 1)
	listening := make(chan struct{})
	var once sync.Once
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != gateway.HubMCPPath+"codex" || r.Header.Get("Authorization") != "Bearer "+gateway.Token {
			http.Error(w, "wrong", 400)
			return
		}
		fl, _ := w.(http.Flusher)
		if r.Method == http.MethodGet {
			if r.Header.Get("Mcp-Session-Id") != "s1" || !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
				http.Error(w, "no session", 400)
				return
			}
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, ": MegaPie\n\n")
			fl.Flush()
			once.Do(func() { close(listening) })
			<-r.Context().Done()
			return
		}
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		if m.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "s1")
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"protocolVersion": "2025-06-18"}})
			return
		}
		mu.Lock()
		sids = append(sids, cmpOr(m.Method, "answer")+"="+r.Header.Get("Mcp-Session-Id"))
		mu.Unlock()
		switch {
		case m.Method == "":
			answered <- string(m.Result)
			w.WriteHeader(http.StatusAccepted)
		case m.Method == "tools/call":
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":\"ask-1\",\"method\":\"elicitation/create\",\"params\":{\"message\":\"Go on?\"}}\n\n")
			fl.Flush()
			select {
			case a := <-answered:
				io.WriteString(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":3,\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"told "+strings.ReplaceAll(a, `"`, `\"`)+"\"}]}}\n\n")
			case <-r.Context().Done():
			}
		case len(m.ID) == 0:
			w.WriteHeader(http.StatusAccepted)
		default:
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{"tools": []any{}}})
		}
	}))
	defer srv.Close()

	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	// a failed check ends the bridge and its requests, or srv.Close
	// waits on the router's stream for ever
	defer srv.CloseClientConnections()
	defer inW.Close()
	go func() {
		done <- serveHub(inR, outW, srv.URL, "codex")
		outW.Close()
	}()
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	next := func(want string) string {
		t.Helper()
		select {
		case l := <-lines:
			if !strings.Contains(l, want) {
				t.Fatalf("stdout %s, want %s", l, want)
			}
			return l
		case <-time.After(5 * time.Second):
			t.Fatalf("no line with %s", want)
		}
		return ""
	}
	io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"elicitation":{}}}}`+"\n")
	next(`"protocolVersion"`)
	io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/initialized"}`+"\n")
	io.WriteString(inW, `{"jsonrpc":"2.0","id":2,"method":"tools/list"}`+"\n")
	next(`"tools"`)
	select {
	case <-listening:
	case <-time.After(5 * time.Second):
		t.Fatal("the router's own event stream wasn't held")
	}
	io.WriteString(inW, `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"x"}}`+"\n")
	next(`"elicitation/create"`)
	io.WriteString(inW, `{"jsonrpc":"2.0","id":"ask-1","result":{"action":"accept"}}`+"\n")
	next(`told {\"action\":\"accept\"}`)
	inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	// the bridge passes messages side by side, so in any order
	want := []string{"answer=s1", "notifications/initialized=s1", "tools/call=s1", "tools/list=s1"}
	slices.Sort(sids)
	if !slices.Equal(sids, want) {
		t.Fatalf("sessions %q, want %q", sids, want)
	}
}

// The router's tools/list_changed, said on its own event stream, reaches
// the agent; the stream is asked again when it ends.
func TestHubBridgePassesListChanged(t *testing.T) {
	was := hubRetry
	hubRetry = [2]time.Duration{10 * time.Millisecond, 20 * time.Millisecond}
	defer func() { hubRetry = was }()
	var mu sync.Mutex
	gets := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			mu.Lock()
			gets++
			n := gets
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			if n == 1 {
				return // ended at once: asked again
			}
			io.WriteString(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\n")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
			return
		}
		var m struct {
			ID json.RawMessage `json:"id"`
		}
		json.NewDecoder(r.Body).Decode(&m)
		w.Header().Set("Mcp-Session-Id", "s2")
		json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": map[string]any{}})
	}))
	defer srv.Close()
	inR, inW := io.Pipe()
	outR, outW := io.Pipe()
	done := make(chan error, 1)
	// a failed check ends the bridge and its requests, or srv.Close
	// waits on the router's stream for ever
	defer srv.CloseClientConnections()
	defer inW.Close()
	go func() {
		done <- serveHub(inR, outW, srv.URL, "codex")
		outW.Close()
	}()
	lines := make(chan string, 8)
	go func() {
		sc := bufio.NewScanner(outR)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	io.WriteString(inW, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`+"\n")
	for _, want := range []string{`"id":1`, `"notifications/tools/list_changed"`} {
		select {
		case l := <-lines:
			if !strings.Contains(l, want) {
				t.Fatalf("stdout %q, want %s", l, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no line with %s", want)
		}
	}
	inW.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

// A message longer than the gateway takes is refused by the gateway, as one
// an agent POSTs to it is, and the bridge goes on to the next.
func TestBridgeOutlastsAMessageTooLong(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > 1<<20 {
			w.Header().Set("Connection", "close")
			http.Error(w, "the request body is longer than this server takes", http.StatusRequestEntityTooLarge)
			return
		}
		io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{}}`)
	}))
	defer srv.Close()
	var out bytes.Buffer
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"` + strings.Repeat("x", 17<<20) + `"}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`
	if err := serveSettings(strings.NewReader(in), &out, srv.URL); err != nil {
		t.Errorf("the bridge ended: %v", err)
	}
	got := strings.Split(strings.TrimSpace(out.String()), "\n")
	slices.Sort(got)
	if len(got) != 2 || !strings.Contains(got[0], "longer than this server takes") || !strings.Contains(got[0], `"id":1`) || got[1] != `{"jsonrpc":"2.0","id":2,"result":{}}` {
		t.Errorf("the agent is told %q, want the long call refused and the next answered", got)
	}
}

// `magpie mcp hub` takes one agent, and says how it is run otherwise.
func TestRunHubArgs(t *testing.T) {
	for _, args := range [][]string{nil, {""}, {"--x"}, {"codex", "claude"}} {
		if err := RunHub(args); err == nil || !strings.Contains(err.Error(), "usage: megapie mcp hub") {
			t.Errorf("RunHub(%q) = %v", args, err)
		}
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
