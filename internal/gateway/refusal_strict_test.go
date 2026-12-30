package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// What a member says, as refusedMember answers.
const (
	sayAnswer   = ""
	say451      = "451"     // HTTP 451 with an error object
	sayMagpie   = "magpie"  // another magpie's refusal, as it tells its agent
	sayFiltered = "filter"  // the vendor's safety filter ending the reply with nothing said
	sayLimited  = "limited" // a rate limit: the account's own
	sayUnserved = "404"     // the model isn't one it serves (modelRefused)
)

// magpieRefused is what a magpie answers a Chat client when its member's
// safety filter refused and nobody else answered (refusalTold), the
// reporter's 400 "… refused this request (safety filter: 451)" (Winnie7572
// on X), byte for byte as this gateway writes it; magpieRefusedMessages is
// the same on Messages.
const (
	magpieRefused         = `{"error":{"code":null,"message":"A: The request was blocked. (HTTP 451)\nmagpie: m refused this request (safety filter: 451) via A","param":null,"type":"invalid_request_error"}}`
	magpieRefusedMessages = `{"error":{"message":"A: The request was blocked. (HTTP 451)\nmagpie: m refused this request (safety filter: 451) via A","type":"invalid_request_error"},"type":"error"}`
)

// refusedMember is a member that answers, or says what it is set to.
type refusedMember struct {
	mu  sync.Mutex
	n   int
	say string
}

func (m *refusedMember) set(say string) {
	m.mu.Lock()
	m.say = say
	m.mu.Unlock()
}

func (m *refusedMember) asked() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.n
}

func (m *refusedMember) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	m.mu.Lock()
	m.n++
	say := m.say
	m.mu.Unlock()
	messages := strings.HasSuffix(r.URL.Path, "/messages")
	stream := strings.Contains(string(b), `"stream":true`)
	w.Header().Set("Content-Type", "application/json")
	switch say {
	case say451:
		w.WriteHeader(http.StatusUnavailableForLegalReasons)
		io.WriteString(w, `{"error":{"message":"The request was blocked.","type":"invalid_request_error"}}`)
		return
	case sayMagpie:
		w.Header().Set(providerHeader, "a")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, map[bool]string{false: magpieRefused, true: magpieRefusedMessages}[messages])
		return
	case sayUnserved:
		w.WriteHeader(http.StatusNotFound)
		io.WriteString(w, `{"error":{"message":"The model `+"`m`"+` does not exist or you do not have access to it.","type":"invalid_request_error","code":"model_not_found"}}`)
		return
	case sayLimited:
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, `{"error":{"message":"Rate limit reached","type":"rate_limit_error"}}`)
		return
	}
	switch {
	case messages && stream:
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, map[bool]string{false: anthropicAnswer, true: anthropicRefusal}[say == sayFiltered])
	case messages:
		io.WriteString(w, map[bool]string{false: anthropicAnswerWhole, true: anthropicRefusalWhole}[say == sayFiltered])
	case stream:
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, map[bool]string{false: chatStreamOK, true: chatFiltered}[say == sayFiltered])
	case say == sayFiltered:
		io.WriteString(w, `{"id":"c1","choices":[{"index":0,"message":{"role":"assistant","content":""},"finish_reason":"content_filter"}]}`)
	default:
		io.WriteString(w, chatOK)
	}
}

// conversation sends turns of one session's conversation to s, each a
// user message more than the last.
type conversation struct {
	s      *Server
	proto  provider.Protocol
	stream bool
	turns  []string
}

func (c *conversation) next(say string) (int, string) {
	c.turns = append(c.turns, say)
	var msgs []string
	for i, x := range c.turns {
		if i > 0 {
			msgs = append(msgs, `{"role":"assistant","content":"ok"}`)
		}
		msgs = append(msgs, fmt.Sprintf(`{"role":"user","content":%q}`, x))
	}
	path, body := "/v1/chat/completions", fmt.Sprintf(`{"model":"group/g","stream":%v,"messages":[%s]}`, c.stream, strings.Join(msgs, ","))
	if c.proto == provider.Anthropic {
		path, body = "/v1/messages", fmt.Sprintf(`{"model":"group/g","max_tokens":16,"stream":%v,"messages":[%s]}`, c.stream, strings.Join(msgs, ","))
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("x-session-id", "s1")
	c.s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

// answerer is the member a turn went to: the only one asked so far.
func answerer(t *testing.T, ms map[string]*refusedMember) string {
	t.Helper()
	who := ""
	for id, m := range ms {
		if m.asked() > 0 {
			if who != "" {
				t.Fatalf("first turn asked %s and %s", who, id)
			}
			who = id
		}
	}
	return who
}
