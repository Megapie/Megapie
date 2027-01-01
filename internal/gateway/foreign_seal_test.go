package gateway

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// xaiUndecryptable is what xAI answers — a Grok API key or a SuperGrok
// account alike — for reasoning another account or vendor sealed.
const xaiUndecryptable = "Could not decrypt the provided encrypted_content. Ensure the value is the unmodified encrypted_content from a previous response."

// sealer is a Grok-like Responses upstream: it seals its reasoning as
// "sealed-by-<name>" and can read only its own.
type sealer struct {
	name      string
	down      bool   // answering 429, for the conversation to move on
	stream    bool   // refusing in the stream (response.failed), not as a 400
	errJSON   string // refusing as a 400 with this body, not xAI's words
	errStream string // refusing in a 200 response.failed event as api_error
	mu        sync.Mutex
	got       [][]string // the sealed reasoning each request carried
}

func (s *sealer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var q struct {
		Input []sealedItem `json:"input"`
	}
	json.Unmarshal(b, &q)
	var got []string
	foreign := false
	for _, it := range q.Input {
		if it.Type == "reasoning" {
			got = append(got, it.Enc)
			foreign = foreign || it.Enc != "sealed-by-"+s.name
		}
	}
	s.mu.Lock()
	s.got = append(s.got, got)
	s.mu.Unlock()
	switch {
	case s.down:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"slow down"}}`)
		return
	case foreign && s.errStream != "":
		w.Header().Set("Content-Type", "text/event-stream")
		msg, _ := json.Marshal(s.errStream)
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r-refused","model":"m"}}`,
			`data: {"type":"response.failed","response":{"id":"r-refused","status":"failed","error":{"type":"api_error","message":`+string(msg)+`}}}`))
		return
	case foreign && !s.stream:
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		if s.errJSON != "" {
			io.WriteString(w, s.errJSON)
			return
		}
		io.WriteString(w, `{"code":"Client specified an invalid argument","error":"`+xaiUndecryptable+`"}`)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if foreign {
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r0","model":"grok-4"}}`,
			`data: {"type":"response.failed","response":{"id":"r0","error":{"code":"invalid_request_error","message":"`+xaiUndecryptable+`"}}}`))
		return
	}
	io.WriteString(w, sse(
		`data: {"type":"response.created","response":{"id":"r1","model":"grok-4"}}`,
		`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"sealed-by-`+s.name+`"}}`,
		`data: {"type":"response.output_text.delta","delta":"from `+s.name+`"}`,
		`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
}

func (s *sealer) sent() [][]string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.got
	s.got = nil
	return out
}

// Switching a Codex conversation between two Grok accounts of a routing
// group mid-way (waroy): the second can't decrypt the first's sealed
// reasoning. It's asked again without it, and later turns leave out what
// it refused while its own sealed reasoning still goes along.
func TestForeignSealAcrossGroupMembers(t *testing.T) {
	for _, inStream := range []bool{false, true} {
		fresh(t)
		a, b := &sealer{name: "a"}, &sealer{name: "b", stream: inStream}
		for _, u := range []struct {
			id string
			h  http.Handler
		}{{"grok1", a}, {"grok2", b}} {
			up := httptest.NewServer(u.h)
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: u.id, Name: "Grok (SuperGrok)", Key: "k-" + u.id, Models: []string{"grok-4"}, Responses: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := provider.SaveGroup(provider.Group{Name: "Grok", Members: []string{"grok1/grok-4", "grok2/grok-4"}, Routing: provider.Ordered}); err != nil {
			t.Fatal(err)
		}
		s := New()
		turn := func(items ...string) (int, string) {
			t.Helper()
			in := `{"type":"message","role":"user","content":[{"type":"input_text","text":"count the lines"}]}`
			for _, it := range items {
				in += "," + it
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"group/grok","stream":true,"input":[`+in+`]}`))
			req.Header.Set("session_id", "thread-1")
			s.Handler().ServeHTTP(rec, req)
			return rec.Code, rec.Body.String()
		}
		reasoning := func(by string) string {
			return `{"type":"reasoning","id":"rs_` + by + `","summary":[],"encrypted_content":"sealed-by-` + by + `"}`
		}
		call := func(id string) string {
			return `{"type":"function_call","call_id":"` + id + `","name":"shell","arguments":"{}"},{"type":"function_call_output","call_id":"` + id + `","output":"ok"}`
		}

		// a answers, and reads back what it sealed
		if code, body := turn(); code != 200 || !strings.Contains(body, "from a") {
			t.Fatalf("stream=%v first: %d %s", inStream, code, body)
		}
		if code, body := turn(reasoning("a"), call("c1")); code != 200 || !strings.Contains(body, "from a") {
			t.Fatalf("stream=%v second: %d %s", inStream, code, body)
		}
		if got := a.sent(); len(got) != 2 || strings.Join(got[1], ",") != "sealed-by-a" {
			t.Fatalf("stream=%v a was sent %q", inStream, got)
		}

		// a goes down: b takes the conversation over, without a's seal
		a.down = true
		code, body := turn(reasoning("a"), call("c1"), reasoning("a"), call("c2"))
		if code != 200 || !strings.Contains(body, "from b") {
			t.Fatalf("stream=%v after the switch: %d %s", inStream, code, body)
		}
		if got := b.sent(); len(got) != 2 || len(got[0]) != 2 || len(got[1]) != 0 {
			t.Fatalf("stream=%v b was sent %q", inStream, got)
		}

		// the next turn doesn't hit it again: a's seal is left out up front,
		// b's own goes along
		code, body = turn(reasoning("a"), call("c1"), reasoning("a"), call("c2"), reasoning("b"), call("c3"))
		if code != 200 || !strings.Contains(body, "from b") {
			t.Fatalf("stream=%v next turn: %d %s", inStream, code, body)
		}
		if got := b.sent(); len(got) != 1 || strings.Join(got[0], ",") != "sealed-by-b" {
			t.Fatalf("stream=%v b was then sent %q", inStream, got)
		}
		a.sent()
	}
}

// openaiUnverifiable is what the ChatGPT backend answers for reasoning
// another vendor or account sealed; the item's id is left blank, as the
// request carries no ids (store is false).
const openaiUnverifiable = "The encrypted content for item rs_ could not be verified. Reason: Encrypted content could not be decrypted or parsed."

// chatgptBackend is a ChatGPT-backend-like upstream for a Codex sign-in:
// it seals its reasoning as "sealed-by-openai" and refuses any other, as a
// 400 or in the stream, after the backend's own first events.
type chatgptBackend struct {
	stream bool
	mu     sync.Mutex
	got    [][]string
}

func (c *chatgptBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var q struct {
		Input []sealedItem `json:"input"`
	}
	json.Unmarshal(b, &q)
	var got []string
	foreign := false
	for _, it := range q.Input {
		if it.Enc != "" {
			got = append(got, it.Enc)
			foreign = foreign || it.Enc != "sealed-by-openai"
		}
	}
	c.mu.Lock()
	c.got = append(c.got, got)
	c.mu.Unlock()
	if foreign && !c.stream {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"`+openaiUnverifiable+`","type":"invalid_request_error","param":null,"code":"invalid_encrypted_content"}}`)
		return
	}
	// the ChatGPT backend streams without a Content-Type, and tells of the
	// account's limits before anything else
	lead := []string{
		`event: codex.rate_limits` + "\n" + `data: {"type":"codex.rate_limits","plan_type":"plus","rate_limits":{"allowed":true,"limit_reached":false,"primary":{"used_percent":3,"window_minutes":300,"reset_after_seconds":100}}}`,
		`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"r0","model":"gpt-5.5"}}`,
		`event: response.in_progress` + "\n" + `data: {"type":"response.in_progress","response":{"id":"r0","model":"gpt-5.5"}}`,
	}
	if foreign {
		io.WriteString(w, sse(append(lead,
			`event: response.failed`+"\n"+`data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"invalid_encrypted_content","message":"`+openaiUnverifiable+`"}}}`)...))
		return
	}
	io.WriteString(w, sse(append(lead,
		`event: response.output_item.done`+"\n"+`data: {"type":"response.output_item.done","output_index":0,"item":{"type":"reasoning","id":"rs_o","summary":[],"encrypted_content":"sealed-by-openai"}}`,
		`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"from openai"}`,
		`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`)...))
}

func (c *chatgptBackend) sent() [][]string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.got
	c.got = nil
	return out
}

// A routing group of a Grok member and Codex's GPT on a ChatGPT sign-in
// (waroy: The encrypted content for item rs_ could not be verified): the
// conversation moves from Grok to GPT, which can't read Grok's sealed
// reasoning. It's asked again without it, whether the backend says so as a
// 400 or in the stream after its first events, and later turns leave out
// what it refused while its own sealed reasoning still goes along.
func TestForeignSealGrokToCodexAccount(t *testing.T) {
	for _, inStream := range []bool{false, true} {
		fresh(t)
		home := os.Getenv("HOME")
		claims := func(m map[string]any) string {
			b, _ := json.Marshal(m)
			return "h." + base64.RawURLEncoding.EncodeToString(b) + ".s"
		}
		os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
		os.WriteFile(filepath.Join(home, ".codex", "auth.json"), mustJSON(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{
			"id_token":      claims(map[string]any{"email": "me@example.com"}),
			"access_token":  claims(map[string]any{"exp": time.Now().Add(time.Hour).Unix()}),
			"refresh_token": "r", "account_id": "acct-1"}}), 0o600)
		provider.ForgetAccounts()
		t.Cleanup(provider.ForgetAccounts)

		g, o := &sealer{name: "grok"}, &chatgptBackend{stream: inStream}
		gup := httptest.NewServer(g)
		t.Cleanup(gup.Close)
		oup := httptest.NewServer(o)
		t.Cleanup(oup.Close)
		was := provider.CodexBase
		provider.CodexBase = oup.URL + "/backend-api/codex"
		t.Cleanup(func() { provider.CodexBase = was })
		if err := provider.Save(provider.Provider{ID: "grok1", Name: "Grok (SuperGrok)", Key: "k", Models: []string{"grok-4"}, Responses: gup.URL + "/v1"}); err != nil {
			t.Fatal(err)
		}
		if err := provider.SaveGroup(provider.Group{Name: "Mixed", Members: []string{"grok1/grok-4", "codex/gpt-5.5"}, Routing: provider.Ordered}); err != nil {
			t.Fatal(err)
		}
		s := New()
		turn := func(items ...string) (int, string) {
			t.Helper()
			in := `{"type":"message","role":"user","content":[{"type":"input_text","text":"count the lines"}]}`
			for _, it := range items {
				in += "," + it
			}
			rec := httptest.NewRecorder()
			req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"group/mixed","stream":true,"input":[`+in+`]}`))
			req.Header.Set("session_id", "thread-2")
			s.Handler().ServeHTTP(rec, req)
			return rec.Code, rec.Body.String()
		}
		reasoning := func(by string) string {
			return `{"type":"reasoning","id":"rs_` + by + `","summary":[],"content":null,"encrypted_content":"sealed-by-` + by + `"}`
		}
		call := func(id string) string {
			return `{"type":"function_call","call_id":"` + id + `","name":"shell","arguments":"{}"},{"type":"function_call_output","call_id":"` + id + `","output":"ok"}`
		}

		if code, body := turn(); code != 200 || !strings.Contains(body, "from grok") {
			t.Fatalf("stream=%v first: %d %s", inStream, code, body)
		}
		g.down = true
		code, body := turn(reasoning("grok"), call("c1"))
		if code != 200 || !strings.Contains(body, "from openai") || strings.Contains(body, "could not be verified") {
			t.Fatalf("stream=%v after the switch: %d %s", inStream, code, body)
		}
		if got := o.sent(); len(got) != 2 || len(got[0]) != 1 || len(got[1]) != 0 {
			t.Fatalf("stream=%v openai was sent %q", inStream, got)
		}
		code, body = turn(reasoning("grok"), call("c1"), reasoning("openai"), call("c2"))
		if code != 200 || !strings.Contains(body, "from openai") {
			t.Fatalf("stream=%v next turn: %d %s", inStream, code, body)
		}
		if got := o.sent(); len(got) != 1 || strings.Join(got[0], ",") != "sealed-by-openai" {
			t.Fatalf("stream=%v openai was then sent %q", inStream, got)
		}
		g.sent()
	}
}

// azureSummary is what a relay in front of an Azure OpenAI deployment
// passes back for reasoning another backend sealed (snowshadow): it says
// "invalid encrypted summary", not invalid_encrypted_content, and names
// no item.
const azureSummary = `{"error":{"message":"invalid encrypted summary","type":"invalid_request_error","param":null,"code":"validation_error"}}`

const azureOtherResource = `{"error":{"message":"The requested item was created under a different Azure OpenAI resource. Use the same resource that created the item to access it. [hub-] [trace_id=31cca053bbe31cf3e7c6fd32243c4fc0]","type":"invalid_request_error","param":"","code":null}}`
const azureOtherResourceMasked = "OpenAI Responses bad request: The requested item was created under a different *** OpenAI resource. Use the same resource that created the item to access it. [hub-] [trace_id=eb8b0379f524f78fdaab677503c815dd]"

// relayCompaction is what a key relay that proxies Grok passes back for
// the reasoning item Codex hands it with "content": null beside its
// encrypted_content (zminds #4412): xAI's own compaction-blob refusal,
// spelled by the relay in front of it. It names no item and says nothing
// of encrypted content at all.
const relayCompaction = `{"error":{"code":null,"message":"OpenCode Go: Could not decode the compaction blob. Ensure it is unmodified from the compact response.","param":null,"type":"invalid_request_error"}}`

// grokRelay is a relay-like Responses upstream that proxies Grok: a null
// content beside a sealed blob it refuses with the compaction-blob words
// (a null beside no blob goes by — the issue counted 99 such items pass),
// everything else it answers.
type grokRelay struct {
	mu  sync.Mutex
	got [][]string // the sealed reasoning each request carried
}

func (g *grokRelay) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	var q struct {
		Input []struct {
			Type    string          `json:"type"`
			Content json.RawMessage `json:"content"`
			Enc     string          `json:"encrypted_content"`
		} `json:"input"`
	}
	json.Unmarshal(b, &q)
	var got []string
	refused := false
	for _, it := range q.Input {
		if it.Type != "reasoning" {
			continue
		}
		if it.Enc != "" {
			got = append(got, it.Enc)
			refused = refused || strings.TrimSpace(string(it.Content)) == "null"
		}
	}
	g.mu.Lock()
	g.got = append(g.got, got)
	g.mu.Unlock()
	if refused {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, relayCompaction)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	io.WriteString(w, sse(
		`data: {"type":"response.created","response":{"id":"r1","model":"grok-4.7"}}`,
		`data: {"type":"response.output_text.delta","delta":"from relay"}`,
		`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":7,"output_tokens":1}}}`))
}

func (g *grokRelay) sent() [][]string {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := g.got
	g.got = nil
	return out
}

func TestForeignSealAzureSummary(t *testing.T) {
	fresh(t)
	az := &sealer{name: "azure", errJSON: azureSummary}
	up := httptest.NewServer(az)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "az1", Name: "Azure", Key: "k", Models: []string{"gpt-6.1-sol"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	turn := func(items ...string) (int, string) {
		t.Helper()
		in := `{"type":"message","role":"user","content":[{"type":"input_text","text":"count the lines"}]}`
		for _, it := range items {
			in += "," + it
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"az1/gpt-6.1-sol","stream":true,"input":[`+in+`]}`))
		req.Header.Set("session_id", "thread-azure")
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	sealed := `{"type":"reasoning","id":"rs_1","summary":[],"encrypted_content":"sealed-by-chatgpt"}`
	call := func(id string) string {
		return `{"type":"function_call","call_id":"` + id + `","name":"shell","arguments":"{}"},{"type":"function_call_output","call_id":"` + id + `","output":"ok"}`
	}

	for i := range 2 {
		if code, body := turn(sealed, call("c1")); code != 400 || body != azureSummary {
			t.Fatalf("request %d: %d %s", i+1, code, body)
		}
		if got := az.sent(); len(got) != 1 || strings.Join(got[0], ",") != "sealed-by-chatgpt" {
			t.Fatalf("request %d: sent %q", i+1, got)
		}
	}
}

func TestForeignSealMistralRelay(t *testing.T) {
	fresh(t)
	f := &fake{t: t, reply: responsesSSE("from mistral"), refuse: mistralSealRefuser}
	up := httptest.NewServer(f)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"mistral-medium-latest"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	turn := func() (int, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"relay/mistral-medium-latest","stream":true,"input":[`+codexSealedTurn+`]}`))
		req.Header.Set("session_id", "thread-mistral")
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	for i := range 2 {
		if code, body := turn(); code != 422 || body != mistralSealRefusal || f.calls != i+1 {
			t.Fatalf("request %d: %d after %d calls: %s", i+1, code, f.calls, body)
		}
		if !strings.Contains(gjson.GetBytes(f.got, "input").Raw, "encrypted_content") {
			t.Fatalf("dropped seal: %s", f.got)
		}
	}
}

// An Azure OpenAI resource refuses a history item another resource made,
// without naming encrypted content. Magpie should retry without that item
// and remember the refusal, including an api_error in a 200 SSE reply.
func TestForeignSealAzureOtherResource(t *testing.T) {
	for _, tc := range []struct {
		name, errJSON, errStream string
	}{
		{"json error", azureOtherResource, ""},
		{"masked stream api_error", "", azureOtherResourceMasked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			az := &sealer{name: "azure", errJSON: tc.errJSON, errStream: tc.errStream}
			up := httptest.NewServer(az)
			t.Cleanup(up.Close)
			if err := provider.Save(provider.Provider{ID: "az1", Name: "Azure", Key: "k", Models: []string{"gpt-6.1-sol"}, Responses: up.URL + "/v1"}); err != nil {
				t.Fatal(err)
			}
			s := New()
			turn := func(items ...string) (int, string) {
				t.Helper()
				in := `{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}`
				for _, it := range items {
					in += "," + it
				}
				rec := httptest.NewRecorder()
				req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"az1/gpt-6.1-sol","stream":true,"input":[`+in+`]}`))
				req.Header.Set("session_id", "thread-azure-resource")
				s.Handler().ServeHTTP(rec, req)
				return rec.Code, rec.Body.String()
			}
			sealed := `{"type":"reasoning","id":"rs_other_resource","summary":[],"encrypted_content":"sealed-by-other-resource"}`
			call := `{"type":"function_call","call_id":"call_1","name":"shell","arguments":"{}"},{"type":"function_call_output","call_id":"call_1","output":"ok"}`
			for i := range 2 {
				code, body := turn(sealed, call)
				if tc.errJSON != "" {
					if code != 400 || body != tc.errJSON {
						t.Fatalf("request %d: %d %s", i+1, code, body)
					}
				} else if code != 200 || !strings.Contains(body, "response.failed") || !strings.Contains(body, tc.errStream) || strings.Contains(body, "from azure") {
					t.Fatalf("stream %d: %d %s", i+1, code, body)
				}
				if got := az.sent(); len(got) != 1 || strings.Join(got[0], ",") != "sealed-by-other-resource" {
					t.Fatalf("request %d: sent %q", i+1, got)
				}
			}
		})
	}
}

func TestForeignSealGrokRelayCompactionBlob(t *testing.T) {
	fresh(t)
	rel := &grokRelay{}
	up := httptest.NewServer(rel)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay1", Name: "OpenCode Go", Key: "k", Models: []string{"grok-4.7"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	turn := func(items ...string) (int, string) {
		t.Helper()
		in := `{"type":"message","role":"user","content":[{"type":"input_text","text":"count the lines"}]}`
		for _, it := range items {
			in += "," + it
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"relay1/grok-4.7","stream":true,"input":[`+in+`]}`))
		req.Header.Set("session_id", "thread-relay")
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}
	// Codex's shape: the null content beside the seal (#4412's input[681])
	sealed := `{"type":"reasoning","id":"rs_1","summary":[],"content":null,"encrypted_content":"gAABsealed"}`
	call := func(id string) string {
		return `{"type":"function_call","call_id":"` + id + `","name":"shell","arguments":"{}"},{"type":"function_call_output","call_id":"` + id + `","output":"ok"}`
	}

	for i := range 2 {
		if code, body := turn(sealed, call("c1")); code != 400 || body != relayCompaction {
			t.Fatalf("request %d: %d %s", i+1, code, body)
		}
		if got := rel.sent(); len(got) != 1 || strings.Join(got[0], ",") != "gAABsealed" {
			t.Fatalf("request %d: sent %q", i+1, got)
		}
	}
}

// openaiUndecryptable is what OpenAI told hheei (#3887) of a web search
// another ChatGPT account ran, with code invalid_encrypted_content, and
// magpie passed on as "Codex: Encrypted content could not be decrypted or
// parsed.". It names no item.
const openaiUndecryptable = "Encrypted content could not be decrypted or parsed."

// accountSealer is the ChatGPT backend behind several of Codex's
// accounts, told apart by chatgpt-account-id. Each seals what it writes
// as "gAAAA-<account>-…" and reads no other account's seal: neither its
// sealed reasoning nor, with output token replay, the sealed copy of a
// message, a call or a web search. It refuses one sealed elsewhere as a
// 400, or in the stream after the backend's first events: reasoning as
// openaiUnverifiable, anything else as hheei was told. An account in out
// answers as that says instead.
type accountSealer struct {
	stream bool
	mu     sync.Mutex
	out    map[string]func(w http.ResponseWriter)
	asked  []sealedAsk
}

// sealedAsk is a request accountSealer was sent: the account, and its
// input as heldItems reads it.
type sealedAsk struct{ acct, input string }

func (c *accountSealer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	acct := r.Header.Get("chatgpt-account-id")
	var q struct {
		Input []sealedItem `json:"input"`
	}
	json.Unmarshal(b, &q)
	why := ""
	for _, it := range q.Input {
		if it.Enc != "" && !strings.HasPrefix(it.Enc, "gAAAA-"+acct+"-") && why != openaiUnverifiable {
			why = openaiUndecryptable
			if it.Type == "reasoning" {
				why = openaiUnverifiable
			}
		}
	}
	c.mu.Lock()
	c.asked = append(c.asked, sealedAsk{acct, heldItems(b)})
	out := c.out[acct]
	c.mu.Unlock()
	if out != nil {
		out(w)
		return
	}
	if why != "" && !c.stream {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(400)
		io.WriteString(w, `{"error":{"message":"`+why+`","type":"invalid_request_error","param":null,"code":"invalid_encrypted_content"}}`)
		return
	}
	lead := []string{
		`event: codex.rate_limits` + "\n" + `data: {"type":"codex.rate_limits","plan_type":"plus","rate_limits":{"allowed":true,"limit_reached":false,"primary":{"used_percent":3,"window_minutes":300,"reset_after_seconds":100}}}`,
		`event: response.created` + "\n" + `data: {"type":"response.created","response":{"id":"r0","model":"gpt-5.5"}}`,
		`event: response.in_progress` + "\n" + `data: {"type":"response.in_progress","response":{"id":"r0","model":"gpt-5.5"}}`,
	}
	if why != "" {
		io.WriteString(w, sse(append(lead,
			`event: response.failed`+"\n"+`data: {"type":"response.failed","response":{"id":"r0","status":"failed","error":{"code":"invalid_encrypted_content","message":"`+why+`"}}}`)...))
		return
	}
	// most of it read from the account's cache, which keeps the
	// conversation there while it is warm
	io.WriteString(w, sse(append(lead,
		`event: response.output_text.delta`+"\n"+`data: {"type":"response.output_text.delta","delta":"from `+acct+`"}`,
		`event: response.completed`+"\n"+`data: {"type":"response.completed","response":{"id":"r1","usage":{"input_tokens":24000,"input_tokens_details":{"cached_tokens":20000},"output_tokens":5}}}`)...))
}

func (c *accountSealer) setOut(acct string, answer func(w http.ResponseWriter)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.out == nil {
		c.out = map[string]func(w http.ResponseWriter){}
	}
	c.out[acct] = answer
}

// took is what was asked since the last call.
func (c *accountSealer) took() []sealedAsk {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := c.asked
	c.asked = nil
	return out
}

// on puts c behind Codex's sign-in, for the test.
func (c *accountSealer) on(t *testing.T) {
	t.Helper()
	up := httptest.NewServer(c)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
}

// heldItems is a Responses request's input as these tests check it: each
// item's type, a message's role, a call's call_id, a web search's query,
// and its seal.
func heldItems(body []byte) string {
	var q struct {
		Input []struct {
			Type   string `json:"type"`
			Role   string `json:"role"`
			CallID string `json:"call_id"`
			Action struct {
				Query string `json:"query"`
			} `json:"action"`
			Enc string `json:"encrypted_content"`
		} `json:"input"`
	}
	if json.Unmarshal(body, &q) != nil {
		return "unreadable"
	}
	var out []string
	for _, it := range q.Input {
		out = append(out, strings.Join(strings.Fields(strings.Join([]string{it.Type, it.Role, it.CallID, it.Action.Query, it.Enc}, " ")), " "))
	}
	return strings.Join(out, ", ")
}

// codexUser is the user's message in a Codex conversation.
func codexUser(text string) string {
	return `{"type":"message","role":"user","content":[{"type":"input_text","text":"` + text + `"}]}`
}

// replayedTurn is what turn n on acct leaves in a Codex conversation with
// output token replay on: its sealed reasoning, a web search it ran
// (hheei's), a call with its output, and its answer, the search, the call
// and the answer each with its sealed copy.
func replayedTurn(acct, n string) string {
	seal := func(what string) string { return `"encrypted_content":"gAAAA-` + acct + `-` + what + n + `"` }
	return `{"type":"reasoning","id":"rs_` + n + `","summary":[],"content":null,` + seal("r") + `},` +
		`{"type":"web_search_call","id":"ws_` + n + `","status":"completed","action":{"type":"search","query":"上海天气","sources":[{"type":"url","url":"https://www.weather.com.cn/weather/101020100.shtml"}]},` + seal("w") + `},` +
		`{"type":"function_call","name":"shell","arguments":"{\"cmd\":\"ls\"}","call_id":"c` + n + `",` + seal("f") + `},` +
		`{"type":"function_call_output","call_id":"c` + n + `","output":"a.go"},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"晴，22 度"}],` + seal("m") + `}`
}

// replayedHeld is replayedTurn as heldItems reads it: as acct sealed it,
// or with its reasoning gone and no seal left on the rest.
func replayedHeld(acct, n string, sealed bool) string {
	if !sealed {
		return "web_search_call 上海天气, function_call c" + n + ", function_call_output c" + n + ", message assistant"
	}
	s := " gAAAA-" + acct + "-"
	return "reasoning" + s + "r" + n + ", web_search_call 上海天气" + s + "w" + n + ", function_call c" + n + s + "f" + n +
		", function_call_output c" + n + ", message assistant" + s + "m" + n
}

// askThread is Codex signed in to ChatGPT as signedIn asking s at path for
// model, in its thread 3887, with the conversation's items.
func askThread(s *Server, path, model, signedIn string, items ...string) (int, string) {
	return askThreadAs(s, path, model, signedIn, "", items...)
}

func askThreadAs(s *Server, path, model, signedIn, account string, items ...string) (int, string) {
	body := `{"model":"` + model + `","stream":true,"store":false,` +
		`"include":["reasoning.encrypted_content","output.encrypted_content"],"prompt_cache_key":"thread-3887",` +
		`"tools":[{"type":"web_search"},{"type":"function","name":"shell","parameters":{"type":"object"}}],` +
		`"input":[` + strings.Join(items, ",") + `]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", signedIn)
	req.Header.Set("session_id", "thread-3887")
	if account != "" {
		req.Header.Set(AccountHeader, account)
	}
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// Where a Codex conversation is asked through magpie's Codex accounts: one
// of Codex's own models signed in, the codex provider's model, and a
// routing group of it.
var codexAccountRoutes = []struct{ name, path, model string }{
	{"signed in", CodexPath + "/responses", "gpt-5.5"},
	{"megapie model", "/v1/responses", "codex/gpt-5.5"},
	{"group", "/v1/responses", "auto/gpt-5.5"},
}

var sealRefusals = []struct {
	name   string
	stream bool
}{{"400", false}, {"in the stream", true}}

func sealerGroup(t *testing.T, model, routing string) {
	t.Helper()
	if model != "auto/gpt-5.5" {
		return
	}
	typeCodexModels(t, "gpt-5.5")
	on := true
	if err := provider.ConfigureGroup(provider.AutoGroupID("gpt-5.5"), []string{"codex/gpt-5.5"}, &routing, &on); err != nil {
		t.Fatal(err)
	}
}

func checkSealRefusal(t *testing.T, stream bool, code int, body string) {
	t.Helper()
	if stream {
		checkReply(t, code, body, 200, "response.failed")
	} else {
		checkReply(t, code, body, 400, "invalid_encrypted_content")
	}
	if !strings.Contains(body, "invalid_encrypted_content") || strings.Contains(body, "response.completed") {
		t.Fatalf("refusal: %s", body)
	}
}

func TestForeignSealedItemsStayOnTheirAccount(t *testing.T) {
	for _, x := range codexSpent {
		if x.name != "429 json" && x.name != "response.failed rate_limit_exceeded" {
			continue
		}
		for _, on := range codexAccountRoutes {
			t.Run(x.name+", "+on.name, func(t *testing.T) {
				codexSignedIn(t, "spare@example.com")
				if err := provider.SetRouting("codex", provider.Ordered); err != nil {
					t.Fatal(err)
				}
				up := &accountSealer{}
				up.on(t)
				sealerGroup(t, on.model, provider.Ordered)
				s := New()

				// the account that sealed it all reads it back as it came
				turn := []string{codexUser("上海天气怎么样"), replayedTurn("acct-1", "1"), codexUser("明天呢")}
				if code, body := askThread(s, on.path, on.model, "acct-1", turn...); code != 200 || !strings.Contains(body, "from acct-1") {
					t.Fatalf("first: %d %s", code, body)
				}
				if got := up.took(); len(got) != 1 || got[0] != (sealedAsk{"acct-1", "message user, " + replayedHeld("acct-1", "1", true) + ", message user"}) {
					t.Fatalf("acct-1 was sent %q", got)
				}

				up.setOut("acct-1", x.refuse)
				turn = append(turn, replayedTurn("acct-1", "2"), codexUser("后天呢"))
				code, body := askThread(s, on.path, on.model, "acct-1", turn...)
				if x.name == "429 json" {
					checkReply(t, code, body, 429, "usage_limit_reached")
				} else {
					checkReply(t, code, body, 200, "rate_limit_exceeded")
				}
				if strings.Contains(body, "response.completed") {
					t.Fatalf("completed refused turn: %s", body)
				}
				sealed := "message user, " + replayedHeld("acct-1", "1", true) + ", message user, " + replayedHeld("acct-1", "2", true) + ", message user"
				if got := up.took(); len(got) != 1 || got[0] != (sealedAsk{"acct-1", sealed}) {
					t.Fatalf("asked %q", got)
				}
				if r := lastRoute(s); len(r.Tries) != 1 {
					t.Fatalf("tries: %+v", r.Tries)
				}
				up.setOut("acct-1", nil)
				if code, body := askThread(s, on.path, on.model, "acct-1", turn...); code != 200 || !strings.Contains(body, "from acct-1") {
					t.Fatalf("next turn: %d %s", code, body)
				}
				if got := up.took(); len(got) != 1 || got[0] != (sealedAsk{"acct-1", sealed}) {
					t.Fatalf("then asked %q", got)
				}
			})
		}
	}
}

func TestForeignSealedItemsAfterAColdSwitch(t *testing.T) {
	for _, on := range codexAccountRoutes {
		for _, refusal := range sealRefusals {
			t.Run(on.name+", refused "+refusal.name, func(t *testing.T) {
				codexSignedIn(t, "spare@example.com")
				if err := provider.SetRouting("codex", provider.Ordered); err != nil {
					t.Fatal(err)
				}
				up := &accountSealer{stream: refusal.stream}
				up.on(t)
				sealerGroup(t, on.model, provider.Ordered)
				// the conversation's clock goes back two hours below: the
				// routing was chosen before it began, not since
				provider.ForgetReorders()
				s := New()

				turn := []string{codexUser("上海天气怎么样")}
				if code, body := askThreadAs(s, on.path, on.model, "acct-1", "spare@example.com", turn...); code != 200 || !strings.Contains(body, "from acct-2") {
					t.Fatalf("first: %d %s", code, body)
				}
				if got := up.took(); len(got) != 1 || got[0].acct != "acct-2" {
					t.Fatalf("first: %q", got)
				}
				sticks.Lock()
				for k, st := range sticks.m {
					st.at = st.at.Add(-2 * time.Hour)
					sticks.m[k] = st
				}
				sticks.Unlock()

				turn = append(turn, replayedTurn("acct-2", "1"), codexUser("明天呢"))
				code, body := askThread(s, on.path, on.model, "acct-1", turn...)
				checkSealRefusal(t, refusal.stream, code, body)
				if r := lastRoute(s); r.Affinity == nil || r.Affinity.Why != "cold" {
					t.Fatalf("affinity %+v", r.Affinity)
				}
				want := "message user, " + replayedHeld("acct-2", "1", true) + ", message user"
				if got := up.took(); len(got) != 1 || got[0] != (sealedAsk{"acct-1", want}) {
					t.Fatalf("asked %q", got)
				}
				code, body = askThreadAs(s, on.path, on.model, "acct-1", "spare@example.com", turn...)
				checkReply(t, code, body, 200, "from acct-2")
				if got := up.took(); len(got) != 1 || got[0] != (sealedAsk{"acct-2", want}) {
					t.Fatalf("then asked %q", got)
				}
			})
		}
	}
}

func TestForeignSealedItemsRelayedToAnotherSignIn(t *testing.T) {
	codexSignedIn(t)
	up := &accountSealer{}
	up.on(t)
	turn := []string{codexUser("上海天气怎么样"), replayedTurn("acct-1", "1"), codexUser("明天呢")}
	code, body := askThread(New(), CodexPath+"/responses", "gpt-5.5", "acct-2", turn...)
	if code != 400 || !strings.Contains(body, "could not be verified") {
		t.Fatalf("%d %s", code, body)
	}
	if got := up.took(); len(got) != 1 || got[0] != (sealedAsk{"acct-2", "message user, " + replayedHeld("acct-1", "1", true) + ", message user"}) {
		t.Fatalf("asked %q", got)
	}
}

func TestForeignSealedAgentMessageDoesNotFailOverToCodex(t *testing.T) {
	fresh(t)
	home := os.Getenv("HOME")

	claims := func(m map[string]any) string {
		b, _ := json.Marshal(m)
		return "h." + base64.RawURLEncoding.EncodeToString(b) + ".s"
	}
	os.MkdirAll(filepath.Join(home, ".codex"), 0o755)
	os.WriteFile(filepath.Join(home, ".codex", "auth.json"), mustJSON(map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{
		"id_token":      claims(map[string]any{"email": "me@example.com"}),
		"access_token":  claims(map[string]any{"exp": time.Now().Add(time.Hour).Unix()}),
		"refresh_token": "r", "account_id": "acct-1"}}), 0o600)
	provider.ForgetAccounts()
	t.Cleanup(provider.ForgetAccounts)

	var aDown bool
	var aBodies []string
	var aMu sync.Mutex
	aSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		aBody, _ := io.ReadAll(r.Body)
		aMu.Lock()
		aBodies = append(aBodies, string(aBody))
		down := aDown
		aMu.Unlock()
		if down {
			w.WriteHeader(502)
			io.WriteString(w, `{"error":{"message":"upstream empty reply"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"from provider-a"}`,
			`data: {"type":"response.completed","response":{"id":"r1","status":"completed","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(aSrv.Close)

	var codexMu sync.Mutex
	var codexBodies []string
	codexSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body := string(b)
		codexMu.Lock()
		codexBodies = append(codexBodies, body)
		codexMu.Unlock()
		if strings.Contains(body, "gAAAAASealedReasoningA") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"The encrypted content for item rs_a could not be verified. Reason: Encrypted content could not be decrypted or parsed.","code":"invalid_encrypted_content"}}`)
			return
		}
		if strings.Contains(body, "gAAAAASealedMsgA") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"The encrypted content for item amsg_a could not be verified. Reason: encrypted content hydration failed: Encrypted content could not be decrypted or parsed.","code":"invalid_encrypted_content"}}`)
			return
		}
		if strings.Contains(body, "gAAAAASealedTaskA") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"The encrypted content for item amsg_task could not be verified. Reason: encrypted content hydration failed: Encrypted content could not be decrypted or parsed.","code":"invalid_encrypted_content"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(
			`data: {"type":"response.created","response":{"id":"r2","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"from codex"}`,
			`data: {"type":"response.completed","response":{"id":"r2","status":"completed","usage":{"input_tokens":7,"output_tokens":1}}}`))
	}))
	t.Cleanup(codexSrv.Close)

	was := provider.CodexBase
	provider.CodexBase = codexSrv.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })

	if err := provider.Save(provider.Provider{ID: "provider-a", Name: "Provider A", Key: "k", Models: []string{"gpt-5.5"}, Responses: aSrv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	typeCodexModels(t, "gpt-5.5")
	orderedTestGroup(t, "gpt-5.5", "provider-a/gpt-5.5", "codex/gpt-5.5")

	s := New()
	turn := func(thread string, items ...string) (int, string) {
		t.Helper()
		in := `{"type":"message","role":"user","content":[{"type":"input_text","text":"continue"}]}`
		for _, it := range items {
			in += "," + it
		}
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(`{"model":"auto/gpt-5.5","stream":true,"input":[`+in+`]}`))
		req.Header.Set("session_id", thread)
		s.Handler().ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	rsA := `{"type":"reasoning","id":"rs_a","summary":[],"encrypted_content":"gAAAAASealedReasoningA=="}`
	amsgA := `{"type":"agent_message","id":"amsg_a","author":"/root/sub","recipient":"/root","content":[{"type":"input_text","text":"Message Type: MESSAGE\nTask name: /root\nSender: /root/sub\nPayload:\n"},{"type":"encrypted_content","encrypted_content":"gAAAAASealedMsgA=="}]}`
	amsgCodex := `{"type":"agent_message","id":"amsg_c","author":"/root/sub2","recipient":"/root","content":[{"type":"input_text","text":"Message Type: MESSAGE\nTask name: /root\nSender: /root/sub2\nPayload:\n"},{"type":"encrypted_content","encrypted_content":"gAAAAASealedMsgCodex=="}]}`
	amsgTask := `{"type":"agent_message","id":"amsg_task","author":"/root","recipient":"/root/sub","content":[{"type":"input_text","text":"Message Type: NEW_TASK\nTask name: /root/sub\nPayload:\n"},{"type":"encrypted_content","encrypted_content":"gAAAAASealedTaskA=="}]}`

	// Turn 1: answered by provider-a.
	if code, body := turn("thread-7830"); code != 200 || !strings.Contains(body, "from provider-a") {
		t.Fatalf("turn 1: %d %s", code, body)
	}

	aMu.Lock()
	aDown = true
	aMu.Unlock()
	code, body := turn("thread-7830", rsA, amsgA)
	checkReply(t, code, body, 502, "upstream empty reply")
	code, body = turn("thread-7830", rsA, amsgA, amsgCodex)
	checkReply(t, code, body, 502, "upstream empty reply")
	aMu.Lock()
	sent := append([]string(nil), aBodies...)
	aMu.Unlock()
	if len(sent) != 3 || !strings.Contains(sent[1], "gAAAAASealedReasoningA") || !strings.Contains(sent[1], "gAAAAASealedMsgA") || !strings.Contains(sent[2], "gAAAAASealedMsgCodex") {
		t.Fatalf("provider-a requests: %q", sent)
	}
	codexMu.Lock()
	n := len(codexBodies)
	codexMu.Unlock()
	if n != 0 {
		t.Fatalf("codex received %d requests after provider error", n)
	}

	code, body = turn("thread-7830-task", amsgTask)
	checkReply(t, code, body, 400, "amsg_task")
	codexMu.Lock()
	if len(codexBodies) != 1 || !strings.Contains(codexBodies[0], "gAAAAASealedTaskA") {
		t.Fatalf("codex attempts for NEW_TASK = %d, want 1", len(codexBodies))
	}
	codexMu.Unlock()
}
