package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// ebaoCap is a custom provider's gateway turning away a reply limit over
// the 128000 it takes, in FastAPI's own words: models.dev lists the model
// at 384000, magpie published that to DeepSeek Harness, and every turn
// asking it was refused "body -> max_tokens: Input should be less than or
// equal to 128000" (reported 2026-11-13).
const ebaoCap = `{"detail":[{"type":"less_than_equal","loc":["body","max_tokens"],"msg":"Input should be less than or equal to 128000","input":384000,"ctx":{"le":128000}}]}`

const ebaoMost = 128000

// replyCapped is an OpenAI-compatible upstream that answers a max_tokens
// over most with ebaoCap, for the model named only (for every one, when it
// names none), and answers otherwise.
type replyCapped struct {
	most int
	name string
	mu   sync.Mutex
	got  [][]byte
}

func (c *replyCapped) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	c.mu.Lock()
	c.got = append(c.got, b)
	c.mu.Unlock()
	var q struct {
		Model     string `json:"model"`
		MaxTokens int    `json:"max_tokens"`
	}
	json.Unmarshal(b, &q)
	w.Header().Set("Content-Type", "application/json")
	if q.MaxTokens > c.most && (c.name == "" || strings.HasSuffix(q.Model, c.name)) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		io.WriteString(w, ebaoCap)
		return
	}
	io.WriteString(w, `{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
}

func (c *replyCapped) calls() [][]byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([][]byte(nil), c.got...)
}

// askedMax is the reply limit of a body the upstream was sent.
func askedMax(t *testing.T, body []byte) int {
	t.Helper()
	var q struct {
		MaxTokens int `json:"max_tokens"`
	}
	if err := json.Unmarshal(body, &q); err != nil {
		t.Fatal(err)
	}
	return q.MaxTokens
}

func TestReplyLimitRejectedWithoutChangingLaterTurns(t *testing.T) {
	fresh(t)
	up := &replyCapped{most: ebaoMost, name: "deepseek-v4.1-flash"}
	srv := httptest.NewServer(up)
	t.Cleanup(srv.Close)
	if err := provider.Save(provider.Provider{ID: "ebao", Name: "ebao", Key: "k", Models: []string{"deepseek-v4.1-flash", "glm-5.3"}, Chat: srv.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	s := New()
	for i, model := range []string{"deepseek-v4.1-flash", "deepseek-v4.1-flash", "glm-5.3"} {
		body := `{"model":"ebao/` + model + `","messages":[{"role":"user","content":"hi"}],"max_tokens":384000}`
		code, raw := postJSON(t, s, "/v1/chat/completions", body)
		if model == up.name && (code != 422 || raw != ebaoCap) || model != up.name && code != 200 {
			t.Fatalf("%s: got %d %.400s", model, code, raw)
		}
		calls := up.calls()
		if len(calls) != i+1 || askedMax(t, calls[i]) != 384000 {
			t.Fatalf("%s: original limit not sent once, %d total calls", model, len(calls))
		}
	}
}
