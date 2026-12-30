package gateway

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// imageCall is one images call an upstream was sent.
type imageCall struct {
	path, model string
	head        http.Header
}

// imageUpstream stands in for a provider's API, or the ChatGPT backend:
// it answers a turn and draws, and notes each images call.
type imageUpstream struct {
	mu    sync.Mutex
	calls []imageCall
}

func (u *imageUpstream) got() []imageCall {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]imageCall(nil), u.calls...)
}

func (u *imageUpstream) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	w.Header().Set("Content-Type", "application/json")
	if strings.HasSuffix(r.URL.Path, "/responses") {
		io.WriteString(w, `{"id":"resp-test","object":"response","status":"completed","model":"text","output":[{"type":"message","id":"msg-test","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`)
		return
	}
	u.mu.Lock()
	u.calls = append(u.calls, imageCall{r.URL.Path, modelOf(b), r.Header.Clone()})
	u.mu.Unlock()
	io.WriteString(w, `{"created":1,"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString(pngBytes)+`"}]}`)
}

// codexImagesSetup signs Codex in to ChatGPT, with the backend faked, and
// saves a relay reached with a key whose list has images, the ones named.
func codexImagesSetup(t *testing.T, images ...string) (chatgpt, relay *imageUpstream) {
	t.Helper()
	codexSignedIn(t)
	chatgpt, relay = &imageUpstream{}, &imageUpstream{}
	cg := httptest.NewServer(chatgpt)
	t.Cleanup(cg.Close)
	was := provider.CodexBase
	provider.CodexBase = cg.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	up := httptest.NewServer(relay)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "relay", Name: "Relay", Responses: up.URL + "/v1", Key: "relay-key"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	models := []catalog.Model{{ID: "text"}}
	for _, m := range images {
		models = append(models, catalog.Model{ID: m, Draws: true})
	}
	if err := catalog.SaveLive("relay", p.Responses, models); err != nil {
		t.Fatal(err)
	}
	return chatgpt, relay
}

// codexBackendCall is a request of Codex's at /backend-api/codex, signed
// in to ChatGPT, as Codex CLI sends it.
func codexBackendCall(t *testing.T, s *Server, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(http.MethodPost, CodexPath+path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("User-Agent", "codex_cli_rs/0.130.0 (Mac OS 26.2.0; arm64)")
	r.Header.Set("originator", "codex_cli_rs")
	r.Header.Set("Authorization", "Bearer chatgpt-token")
	r.Header.Set("chatgpt-account-id", "acct-1")
	r.Header.Set("session-id", "session-1")
	r.Header.Set("x-codex-image-turn-id", "turn-1")
	r.Header.Set("x-codex-imagegen-request-id", "req-1")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, r)
	return w
}

// codexRelayTurn is a turn of Codex's on the relay's model, turn-1 of
// session-1.
func codexRelayTurn(t *testing.T, s *Server) {
	t.Helper()
	metadata, _ := json.Marshal(map[string]string{"turn_id": "turn-1", "thread_source": "user"})
	body, _ := json.Marshal(map[string]any{"model": "relay/text", "input": "hi", "client_metadata": map[string]string{"x-codex-turn-metadata": string(metadata)}})
	if w := codexBackendCall(t, s, "/responses", string(body)); w.Code != 200 {
		t.Fatalf("turn: %d %s", w.Code, w.Body)
	}
}

const codexImageAsk = `{"model":"gpt-image-2","prompt":"a MegaPie","image":"data:image/png;base64,iVBORw0KGgo="}`

// Unset, Codex's image tool draws on the ChatGPT accounts as before, its
// turn on a relay with an image model or not (kaitalinq on Discord).
func TestCodexImagesStayOnChatGPTByDefault(t *testing.T) {
	chatgpt, relay := codexImagesSetup(t, "gpt-image-2")
	s := New()
	codexRelayTurn(t, s)
	for _, path := range []string{"/images/generations", "/images/edits"} {
		if w := codexBackendCall(t, s, path, codexImageAsk); w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
	}
	if n := len(relay.got()); n != 0 {
		t.Fatalf("the relay was sent %d images calls with nothing set", n)
	}
	if got := chatgpt.got(); len(got) != 2 || got[0].path != "/backend-api/codex/images/generations" || got[1].path != "/backend-api/codex/images/edits" {
		t.Fatalf("ChatGPT was sent %+v", got)
	}
}
