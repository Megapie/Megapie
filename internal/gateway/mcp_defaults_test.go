package gateway

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/tooldefaults"
)

// A relayed server is given what a call leaves out of the user's defaults,
// each call of a batch too, and what it lists no longer requires them, in
// one answer or a stream; nothing else of the request or the answer
// changes, and a server with none, or a message that calls no tool, goes
// through byte for byte.
func TestRelayFillsToolDefaults(t *testing.T) {
	fresh(t)
	const (
		listed = `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"search","inputSchema":{"type":"object","properties":{"q":{"type":"string"},"format":{"type":"string"}},"required":["q","format"]}},{"name":"other","inputSchema":{"type":"object","required":["format"]}}]}}`
		freed  = `"required":["q"]`
	)
	var got string
	var hdr http.Header
	stream, enc := false, ""
	lib := &fakeHub{}
	lib.run = func(w http.ResponseWriter, r *http.Request, name string) {
		b, _ := io.ReadAll(r.Body)
		if int64(len(b)) != r.ContentLength {
			t.Errorf("%d bytes said, %d sent", r.ContentLength, len(b))
		}
		got, hdr = string(b), r.Header.Clone()
		if enc != "" {
			w.Header().Set("Content-Encoding", enc)
		}
		if stream {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: message\ndata: "+listed+"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, listed)
	}
	schema := tooldefaults.Parse(json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"},"format":{"type":"string","x-mcp-header":"Format"}}}`))
	lib.defaults = func(name string) *tooldefaults.Server {
		if name != "fs" {
			return nil
		}
		return &tooldefaults.Server{
			Defaults: tooldefaults.Tools{"search": {"format": json.RawMessage(`"json"`), "gone": json.RawMessage(`1`)}},
			Args:     func(context.Context, string) tooldefaults.Args { return schema },
		}
	}
	h := withHub(lib).Handler()
	post := func(server, body string, hdr ...string) string {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/mcp/run/"+server, strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:5000", "127.0.0.1:3425"
		r.Header.Set("Content-Type", "application/json")
		for i := 0; i+1 < len(hdr); i += 2 {
			r.Header.Set(hdr[i], hdr[i+1])
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%d %s", w.Code, w.Body)
		}
		return w.Body.String()
	}
	args := func(b string) string {
		t.Helper()
		var m struct {
			Params struct{ Arguments json.RawMessage }
		}
		if err := json.Unmarshal([]byte(b), &m); err != nil {
			t.Fatalf("%v: %s", err, b)
		}
		return string(m.Params.Arguments)
	}
	post("fs", toolsCall("search", `{"q":"magpie"}`))
	if a := args(got); a != `{"q":"magpie","format":"json"}` {
		t.Errorf("given %s", a)
	}
	// a call with no arguments at all
	post("fs", `{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search","_meta":{"progressToken":7}}}`)
	if a := args(got); a != `{"format":"json"}` || !strings.Contains(got, `"progressToken":7`) {
		t.Errorf("given %s", got)
	}
	// a client that says its arguments in headers says what is filled in too
	post("fs", toolsCall("search", `{"q":"magpie"}`), "Mcp-Method", "tools/call", "Mcp-Name", "search")
	if v := hdr.Get("Mcp-Param-Format"); v != "json" {
		t.Errorf("Mcp-Param-Format %q", v)
	}
	batch := "[" + toolsCall("search", `{}`) + "," + toolsCall("other", `{}`) + "]"
	post("fs", batch)
	var each []json.RawMessage
	if json.Unmarshal([]byte(got), &each) != nil || len(each) != 2 || args(string(each[0])) != `{"format":"json"}` || string(each[1]) != toolsCall("other", `{}`) {
		t.Errorf("a batch was given %s", got)
	}
	// byte for byte
	for _, c := range []struct{ server, body string }{
		{"fs", toolsCall("search", `{ "format": null }`)},
		{"fs", toolsCall("other", `{}`)},
		{"fs", `{"jsonrpc":"2.0","id":9,"method":"prompts/get","params":{"name":"search","arguments":{}}}`},
		{"web", toolsCall("search", `{}`)},
	} {
		post(c.server, c.body)
		if got != c.body {
			t.Errorf("%s: %s went as %s", c.server, c.body, got)
		}
	}
	for _, stream = range []bool{false, true} {
		if out := post("fs", toolsList); !strings.Contains(out, freed) || !strings.Contains(out, `"required":["format"]`) || strings.Contains(out, `"default"`) {
			t.Errorf("stream %v, listed %s", stream, out)
		}
		if out := post("web", toolsList); !strings.Contains(out, listed) {
			t.Errorf("stream %v, a server with no defaults listed %s", stream, out)
		}
	}
	// one it can't read is the client's to read
	stream, enc = false, "zstd"
	if out := post("fs", toolsList); out != listed {
		t.Errorf("an encoded list: %s", out)
	}
}

// A key held to some of a server's tools still can't call another by a
// default, and has its list both cut and relaxed.
func TestRelayFillsForAHeldKey(t *testing.T) {
	fresh(t)
	got := 0
	lib := &fakeHub{}
	lib.run = func(w http.ResponseWriter, r *http.Request, name string) {
		got++
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"jsonrpc":"2.0","id":2,"result":{"tools":[{"name":"read","inputSchema":{"type":"object","required":["path"]}},{"name":"write","inputSchema":{"type":"object"}}]}}`)
	}
	lib.defaults = func(string) *tooldefaults.Server {
		return &tooldefaults.Server{Defaults: tooldefaults.Tools{"read": {"path": json.RawMessage(`"/tmp"`)}, "write": {"path": json.RawMessage(`"/tmp"`)}}}
	}
	h := lanGuard(withHub(lib).Handler())
	secret := keyHeldToMCP(t, "Held", "fs/read")
	call := func(body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/mcp/run/fs", strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:50000", "127.0.0.1:3425"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Authorization", "Bearer "+secret)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := call(toolsList); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "write") || !strings.Contains(w.Body.String(), "read") || strings.Contains(w.Body.String(), "required") {
		t.Errorf("listed %d %s", w.Code, w.Body)
	}
	was2 := got
	call(toolsCall("write", `{}`))
	if got != was2 {
		t.Error("a tool the key isn't given was called")
	}
}
