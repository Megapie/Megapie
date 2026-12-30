// Package mcpbridge relays stdio MCP messages to the gateway.
package mcpbridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/agent"
	"github.com/yetone/magpie/internal/gateway"
)

// RunSettings serves the settings MCP server on stdin and stdout until
// stdin ends.
func RunSettings(args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("megapie mcp settings takes no arguments")
	}
	return serveSettings(os.Stdin, os.Stdout, gatewayBase())
}

// serveSettings passes each line to the gateway's settings server.
func serveSettings(in io.Reader, out io.Writer, base string) error {
	return relay(in, &bridge{base: base, path: gateway.SettingsMCPPath, title: "MegaPie Settings", client: &http.Client{Timeout: time.Minute}, out: out})
}

func gatewayBase() string {
	base := strings.TrimRight(os.Getenv("MAGPIE_GATEWAY"), "/")
	if base == "" {
		base = gateway.URL()
	}
	return base
}

type message struct {
	ID     json.RawMessage `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
}

func relay(in io.Reader, s *bridge) error {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), max(s.most, 16<<20))
	var wg sync.WaitGroup
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var m message
		if json.Unmarshal(line, &m) != nil {
			continue
		}
		body := append([]byte(nil), line...)
		if (s.stream || s.cancel) && m.Method == "notifications/cancelled" {
			s.cancelNotification(m.Params)
			continue
		}
		ctx, cancel := context.WithCancel(context.Background())
		untrack := func() {}
		if (s.stream || s.cancel) && len(m.ID) > 0 {
			untrack = s.track(m.ID, cancel)
		}
		wg.Add(1)
		// calls run side by side, as an agent may send the next before the
		// last is answered (a ping during a long wait)
		go func() {
			defer wg.Done()
			defer untrack()
			defer cancel()
			// a fault in one call answers that call, and ends neither the
			// relay nor the app it may run in (Serve)
			defer func() {
				if p := recover(); p != nil && len(m.ID) > 0 {
					s.fail(m.ID, fmt.Sprintf("MegaPie: %v", p))
				}
			}()
			s.pass(ctx, m, body)
		}()
	}
	wg.Wait()
	return sc.Err()
}

// bridge passes one stdio session's messages to the gateway's server at
// path, title naming it when the gateway can't be reached. most is the longest line it reads (16 MiB when
// 0), and fix, when set, makes each message what the gateway is sent;
// header, when set, adds to each request's headers. stream, when set, asks
// for Streamable HTTP SSE responses and writes each event (such as
// notifications/progress) to out as it arrives, cancelling in-flight HTTP
// calls on notifications/cancelled; cancel does only the cancelling.
// keepSession, when set, sends on every
// request the Mcp-Session-Id the server answered initialize with, and
// initialized, when set, is told it once initialize is answered.
type bridge struct {
	base, path, title string
	stream, cancel    bool
	keepSession       bool
	initialized       func(sid string)
	sidMu             sync.Mutex
	sid               string
	client            *http.Client
	mu                sync.Mutex
	out               io.Writer
	most              int
	header            func(http.Header)
	cancelMu          sync.Mutex
	cancels           map[string]context.CancelFunc
}

func (s *bridge) track(id json.RawMessage, cancel context.CancelFunc) func() {
	key := string(bytes.TrimSpace(id))
	if key == "" || key == "null" {
		return func() {}
	}
	s.cancelMu.Lock()
	if s.cancels == nil {
		s.cancels = map[string]context.CancelFunc{}
	}
	s.cancels[key] = cancel
	s.cancelMu.Unlock()
	return func() {
		s.cancelMu.Lock()
		delete(s.cancels, key)
		s.cancelMu.Unlock()
	}
}

func (s *bridge) cancelNotification(params json.RawMessage) {
	var p struct {
		RequestID json.RawMessage `json:"requestId"`
	}
	if json.Unmarshal(params, &p) != nil {
		return
	}
	key := string(bytes.TrimSpace(p.RequestID))
	if key == "" {
		return
	}
	s.cancelMu.Lock()
	cancel := s.cancels[key]
	s.cancelMu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// mcpSession is the session the server gave, given is set when it is
// the first one.
func (s *bridge) mcpSession(given string) string {
	s.sidMu.Lock()
	defer s.sidMu.Unlock()
	if s.sid == "" {
		s.sid = strings.TrimSpace(given)
	}
	return s.sid
}

func (s *bridge) write(b []byte) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.out.Write(append(bytes.TrimSpace(b), '\n'))
}

func (s *bridge) fail(id json.RawMessage, msg string) {
	if len(id) == 0 {
		return
	}
	b, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -32603, "message": msg}})
	s.write(b)
}

func (s *bridge) readSSE(body io.Reader) {
	sc := bufio.NewScanner(body)
	sc.Buffer(make([]byte, 64<<10), max(s.most, 16<<20))
	var data bytes.Buffer
	flush := func() {
		if data.Len() == 0 {
			return
		}
		if b := bytes.TrimSpace(data.Bytes()); len(b) > 0 {
			s.write(b)
		}
		data.Reset()
	}
	for sc.Scan() {
		line := strings.TrimSuffix(sc.Text(), "\r")
		if line == "" {
			flush()
			continue
		}
		if v, ok := strings.CutPrefix(line, "data:"); ok {
			v = strings.TrimPrefix(v, " ")
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(v)
		}
	}
	flush()
}

func (s *bridge) pass(ctx context.Context, m message, body []byte) {
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, s.base+s.path, bytes.NewReader(body))
	if err != nil {
		s.fail(m.ID, err.Error())
		return
	}
	r.Header.Set("Content-Type", "application/json")
	if s.stream {
		r.Header.Set("Accept", "application/json, text/event-stream")
	} else {
		r.Header.Set("Accept", "application/json")
	}
	// A non-loopback MAGPIE_ADDR requires the LAN sharing key, just like an
	// agent wired to that address. The built-in token is accepted only on
	// loopback and made every stdio MCP call fail with 401 otherwise. Only
	// this computer's own gateway gets the key: MAGPIE_GATEWAY naming
	// another computer is never handed it (agent.ClientKeyAt)
	r.Header.Set("Authorization", "Bearer "+agent.ClientKeyAt(s.base))
	if s.header != nil {
		s.header(r.Header)
	}
	if s.keepSession {
		if sid := s.mcpSession(""); sid != "" {
			r.Header.Set("Mcp-Session-Id", sid)
		}
	}
	resp, err := s.client.Do(r)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		s.fail(m.ID, "MegaPie isn't running, so "+s.title+" can't be reached: start MegaPie ("+err.Error()+")")
		return
	}
	defer resp.Body.Close()
	if s.keepSession && m.Method == "initialize" && resp.StatusCode == http.StatusOK {
		if sid := s.mcpSession(resp.Header.Get("Mcp-Session-Id")); sid != "" && s.initialized != nil {
			s.initialized(sid)
		}
	}
	if resp.StatusCode == http.StatusOK && s.stream && strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "text/event-stream") {
		s.readSSE(resp.Body)
		return
	}
	b := readReply(resp)
	if len(m.ID) == 0 || resp.StatusCode == http.StatusAccepted {
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.fail(m.ID, fmt.Sprintf("MegaPie answered %d: %s", resp.StatusCode, strings.TrimSpace(string(b))))
		return
	}
	s.write(b)
}

// replyMost is the most of an answer that is passed on.
const replyMost = 128 << 20

// readReply is resp's body as far as it came, read into a buffer of its
// length when the gateway says it: an answer with a picture in it is
// megabytes, and a buffer grown to that is written over several times.
func readReply(resp *http.Response) []byte {
	in := io.LimitReader(resp.Body, replyMost)
	if resp.ContentLength <= 0 || resp.ContentLength > replyMost {
		b, _ := io.ReadAll(in)
		return b
	}
	b := make([]byte, resp.ContentLength)
	n, _ := io.ReadFull(in, b)
	return b[:n]
}
