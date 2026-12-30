package cli

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/gateway"
)

// toolSandbox is a HOME of the test's own and a real gateway in front of
// it, which magpie tool asks. It is what the gateway sent back, every
// answer and event stream, for a test to read.
func toolSandbox(t *testing.T) *sentBack {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	sent := &sentBack{}
	h := gateway.New().Handler()
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(&teeWriter{w, sent}, r)
	}))
	t.Cleanup(gw.Close)
	t.Setenv("MAGPIE_GATEWAY", gw.URL)
	return sent
}

// sentBack is every byte the gateway wrote back, from all its handlers.
type sentBack struct {
	mu sync.Mutex
	b  []byte
}

func (s *sentBack) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return string(s.b)
}

// teeWriter copies what a handler writes into sent, and flushes as the
// writer it wraps does, so an event stream still goes out event by event.
type teeWriter struct {
	http.ResponseWriter
	sent *sentBack
}

func (w *teeWriter) Write(b []byte) (int, error) {
	w.sent.mu.Lock()
	w.sent.b = append(w.sent.b, b...)
	w.sent.mu.Unlock()
	return w.ResponseWriter.Write(b)
}

func (w *teeWriter) Flush() { http.NewResponseController(w.ResponseWriter).Flush() }

func (w *teeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestToolMemoryRemoved(t *testing.T) {
	sent := toolSandbox(t)
	for _, name := range []string{"memory_save", "memory_search", "memory_forget", "memory_context"} {
		if _, err := runOut(t, "tool", name); err == nil || !strings.Contains(err.Error(), "no tool called") {
			t.Errorf("%s: %v", name, err)
		}
		if strings.Contains(sent.String(), name) {
			t.Errorf("gateway still advertised %s", name)
		}
	}
}

// A server that asks the CLI something on the call's event stream gets an
// answer, and the call's own result, sent after on that stream, is read:
// roots/list is the folder the CLI runs in, anything else is refused.
func TestToolReadsAnEventStreamAndAnswersTheServer(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	answers := make(chan map[string]any, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == gateway.OwnMCPPath {
			json.NewEncoder(w).Encode(map[string]any{"servers": []gateway.OwnMCP{{Name: "magpie-settings", Title: "MegaPie Settings", Path: gateway.SettingsMCPPath}}})
			return
		}
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		if r.Header.Get("X-Magpie-Cwd") != "" {
			t.Error("tool call disclosed the local working directory")
		}
		if _, ok := m["method"]; !ok {
			answers <- m
			w.WriteHeader(http.StatusAccepted)
			return
		}
		if m["method"] != "tools/call" {
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": map[string]any{"tools": []any{
				map[string]any{"name": "demo_lookup", "inputSchema": map[string]any{"type": "object", "properties": map[string]any{"query": map[string]any{"type": "string"}}}},
			}}})
			return
		}
		if !strings.Contains(r.Header.Get("Accept"), "text/event-stream") {
			t.Errorf("Accept %q", r.Header.Get("Accept"))
		}
		w.Header().Set("Content-Type", "text/event-stream")
		send := func(v any) {
			b, _ := json.Marshal(v)
			io.WriteString(w, "event: message\ndata: "+string(b)+"\n\n")
			w.(http.Flusher).Flush()
		}
		send(map[string]any{"jsonrpc": "2.0", "method": "notifications/progress", "params": map[string]any{"progress": 1}})
		var got []map[string]any
		for _, ask := range []string{"roots/list", "sampling/createMessage"} {
			send(map[string]any{"jsonrpc": "2.0", "id": "magpie-" + ask, "method": ask})
			select {
			case a := <-answers:
				got = append(got, a)
			case <-time.After(5 * time.Second):
				t.Errorf("%s wasn't answered", ask)
				return
			}
		}
		send(map[string]any{"jsonrpc": "2.0", "id": m["id"], "result": map[string]any{"content": []any{map[string]any{"type": "text", "text": "found it"}}, "isError": false}})
		roots, _ := json.Marshal(got[0]["result"])
		if got[0]["id"] != "magpie-roots/list" || !strings.Contains(string(roots), `"uri":"file://`) || !strings.Contains(string(roots), filepath.ToSlash(filepath.Base(dir))) {
			t.Errorf("roots/list answered %v", got[0])
		}
		if got[1]["id"] != "magpie-sampling/createMessage" || got[1]["error"] == nil {
			t.Errorf("sampling answered %v", got[1])
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv("MAGPIE_GATEWAY", srv.URL)
	out, err := runOut(t, "tool", "demo_lookup", "--query", "anything")
	if err != nil || strings.TrimSpace(out) != "found it" {
		t.Fatalf("%v\n%s", err, out)
	}
}
