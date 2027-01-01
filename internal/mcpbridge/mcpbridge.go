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
	"github.com/yetone/magpie/internal/jsonread"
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
	lines := bufio.NewReaderSize(in, 64<<10)
	var wg sync.WaitGroup
	var end error
	for end == nil {
		var body []byte
		body, end = lines.ReadBytes('\n')
		if body = bytes.TrimSpace(body); len(body) == 0 {
			continue
		}
		var m message
		if json.Unmarshal(body, &m) != nil {
			continue
		}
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
	if end == io.EOF {
		return nil
	}
	return end
}

// bridge passes one stdio session's messages to the gateway's server at
// path, title naming it when the gateway can't be reached, however long
// they are: the gateway says which it doesn't take.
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

// cutOff answers a call whose answer the gateway didn't get to the end of,
// unless the agent ended the call itself.
func (s *bridge) cutOff(ctx context.Context, id json.RawMessage) {
	if ctx.Err() == nil {
		s.fail(id, "MegaPie stopped before it finished answering; the call may have run")
	}
}

// readSSE passes on each event the stream says to its end, and is whether a
// reply was one of them, as the stream of a request's answer has.
func (s *bridge) readSSE(body io.Reader) (replied bool) {
	lines := bufio.NewReaderSize(body, 64<<10)
	var data bytes.Buffer
	for {
		line, err := lines.ReadString('\n')
		if err != nil {
			return replied
		}
		line = strings.TrimRight(line, "\r\n")
		if v, ok := strings.CutPrefix(line, "data:"); ok {
			v = strings.TrimPrefix(v, " ")
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(v)
		}
		if line != "" {
			continue
		}
		if b := bytes.TrimSpace(data.Bytes()); len(b) > 0 {
			s.write(b)
			replied = replied || isReply(b)
		}
		data.Reset()
	}
}

// isReply is whether b is a message that names no method, as a request and a
// notification do.
func isReply(b []byte) bool {
	r := jsonread.Reader{B: b}
	return r.Object(func(name []byte) bool { return string(name) != "method" && r.Skip() })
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
		if !s.readSSE(resp.Body) {
			s.cutOff(ctx, m.ID)
		}
		return
	}
	b, err := readReply(resp)
	if len(m.ID) == 0 || resp.StatusCode == http.StatusAccepted {
		return
	}
	if resp.StatusCode != http.StatusOK {
		s.fail(m.ID, fmt.Sprintf("MegaPie answered %d: %s", resp.StatusCode, strings.TrimSpace(string(b))))
		return
	}
	if err != nil {
		s.cutOff(ctx, m.ID)
		return
	}
	s.write(b)
}

// replyMost is the longest answer a buffer is set aside for by what the
// gateway says of its length.
const replyMost = 128 << 20

// readReply is resp's body as far as it came, with an error when that isn't
// all of it, read into a buffer of its length when the gateway says it: an
// answer with a picture in it is megabytes, and a buffer grown to that is
// written over several times.
func readReply(resp *http.Response) ([]byte, error) {
	if resp.ContentLength <= 0 || resp.ContentLength > replyMost {
		return io.ReadAll(resp.Body)
	}
	b := make([]byte, resp.ContentLength)
	n, err := io.ReadFull(resp.Body, b)
	return b[:n], err
}
