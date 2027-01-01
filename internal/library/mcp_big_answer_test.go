package library

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// bigServer answers what a client says to a server whose tool "big" gives
// size bytes once a call of "wait" is there too, and whose "wait" is answered
// once that was given.
func bigServer(size int) func(said []byte, put func([]byte)) {
	var waits, gives sync.Once
	waiting, given := make(chan struct{}), make(chan struct{})
	return func(said []byte, put func([]byte)) {
		var m struct {
			ID     json.RawMessage
			Method string
			Params struct{ Name string }
		}
		json.Unmarshal(said, &m)
		// a reply's id may come last, after an answer that names others
		reply := func(result string) {
			put([]byte(`{"result":` + result + `,"jsonrpc":"2.0","id":` + string(m.ID) + `}`))
		}
		switch m.Method + " " + m.Params.Name {
		case "initialize ":
			reply(`{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"big","version":"1"}}`)
		case "tools/list ":
			reply(`{"tools":[{"name":"big"},{"name":"wait"}]}`)
		case "tools/call big":
			<-waiting
			line := `{\"id\":1,\"method\":\"}],[{\"}\\ `
			reply(`{"structuredContent":{"id":1,"method":"x"},"content":[{"type":"text","text":"` + strings.Repeat(line, size/len(line)+1) + `"}]}`)
			gives.Do(func() { close(given) })
		case "tools/call wait":
			waits.Do(func() { close(waiting) })
			<-given
			reply(`{"content":[{"type":"text","text":"waited"}]}`)
		}
	}
}

// TestFakeBigServer is a bigServer as a command.
func TestFakeBigServer(t *testing.T) {
	size, err := strconv.Atoi(os.Getenv("MAGPIE_FAKE_BIG"))
	if err != nil {
		t.Skip("run by the big answers' test")
	}
	var mu sync.Mutex
	hear := bigServer(size)
	for sc := bufio.NewScanner(os.Stdin); sc.Scan(); {
		go hear([]byte(sc.Text()), func(b []byte) {
			mu.Lock()
			defer mu.Unlock()
			os.Stdout.Write(append(b, '\n'))
		})
	}
	os.Exit(0)
}

// bigURL serves a bigServer at a URL: each answer is its request's, in JSON
// or as an event, or, on the older SSE transport, an event of the one stream.
func bigURL(t *testing.T, how string, size int) *httptest.Server {
	hear, stream := bigServer(size), make(chan []byte)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if how == "sse" && r.Method == http.MethodGet {
			w.Header().Set("Content-Type", "text/event-stream")
			for b := []byte("event: endpoint\ndata: /say\n\n"); ; {
				w.Write(b)
				w.(http.Flusher).Flush()
				select {
				case b = <-stream:
				case <-r.Context().Done():
					return
				}
			}
		}
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		said, _ := io.ReadAll(r.Body)
		event := func(b []byte) []byte { return fmt.Appendf(nil, "event: message\ndata: %s\n\n", b) }
		switch {
		case how == "sse":
			gone := t.Context()
			go hear(said, func(b []byte) {
				select {
				case stream <- event(b):
				case <-gone.Done():
				}
			})
			w.WriteHeader(http.StatusAccepted)
		case strings.Contains(string(said), `"notifications/`):
			w.WriteHeader(http.StatusAccepted)
		case how == "events":
			w.Header().Set("Content-Type", "text/event-stream")
			hear(said, func(b []byte) { w.Write(event(b)) })
		default:
			w.Header().Set("Content-Type", "application/json")
			hear(said, func(b []byte) { w.Write(b) })
		}
	}))
	// the one stream is the client's to end, which it does after this
	t.Cleanup(func() { srv.CloseClientConnections(); srv.Close() })
	return srv
}

// An answer longer than MegaPie takes fails the call it answers, which says
// so. The server is still there, and the calls others have at it are answered.
func TestAnswerTooBigFailsItsOwnCall(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const mb = 1 << 20
	command := func(size int) Server {
		return Server{Transport: "stdio", Command: self, Args: []string{"-test.run=^TestFakeBigServer$"}, Env: map[string]string{"MAGPIE_FAKE_BIG": strconv.Itoa(size)}}
	}
	// router is s behind the MCP router, and Codex's address runs s for it
	router := func(t *testing.T, s Server) (string, string) {
		s.Name, s.Agents = "fake", []string{"codex"}
		ok(t)(SetMCPHub(true))
		ok(t)(SaveServer("", s))
		gw := httptest.NewServer(newTestGateway().Handler())
		t.Cleanup(gw.Close)
		return gw.URL + "/mcp/magpie/hub/codex", "fake__"
	}
	for _, c := range []struct {
		name string
		most string
		open func(t *testing.T) (addr, prefix string)
	}{
		{"a command", "16 MB", func(t *testing.T) (string, string) { return router(t, command(17*mb)) }},
		{"a URL that answers in JSON", "16 MB", func(t *testing.T) (string, string) {
			return router(t, Server{Transport: "http", URL: bigURL(t, "json", 17*mb).URL})
		}},
		{"a URL that answers in events", "16 MB", func(t *testing.T) (string, string) {
			return router(t, Server{Transport: "http", URL: bigURL(t, "events", 17*mb).URL})
		}},
		{"one event stream", "16 MB", func(t *testing.T) (string, string) {
			return router(t, Server{Transport: "sse", URL: bigURL(t, "sse", 17*mb).URL})
		}},
		{"a command at Codex's address", "64 MB", func(t *testing.T) (string, string) {
			resetRuns(t)
			s := command(65 * mb)
			runGiven(map[string]runSpec{"fake": {Command: s.Command, Args: s.Args, Env: s.Env}})
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				(Hub{}).ServeRun(w, r, "fake")
			}))
			t.Cleanup(srv.Close)
			return srv.URL, ""
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			hubSandbox(t)
			addr, prefix := c.open(t)
			ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
			defer cancel()
			call := func(id int, tool string) string {
				req, _ := http.NewRequestWithContext(ctx, http.MethodPost, addr, strings.NewReader(
					fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":%q,"arguments":{}}}`, id, prefix+tool)))
				req.Header.Set("Mcp-Session-Id", "one")
				resp, err := http.DefaultClient.Do(req)
				if err != nil {
					return err.Error()
				}
				defer resp.Body.Close()
				b, _ := io.ReadAll(resp.Body)
				return string(b[:min(len(b), 300)])
			}
			waited := make(chan string, 1)
			go func() { waited <- call(1, "wait") }()
			if got := call(2, "big"); !strings.Contains(got, "its answer is over "+c.most) {
				t.Errorf("the big answer: %s", got)
			}
			if got := <-waited; !strings.Contains(got, `"waited"`) {
				t.Errorf("another's call at the same time: %s", got)
			}
			if got := call(3, "wait"); !strings.Contains(got, `"waited"`) {
				t.Errorf("a call after it: %s", got)
			}
		})
	}
}
