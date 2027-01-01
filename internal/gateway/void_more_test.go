package gateway

import (
	"fmt"
	"io"

	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// gaubeebangeel on X (Open Design's plugin in a group): "Open Design: an
// empty reply (the model answered nothing; try again) — cut at its length,
// the whole output spent on reasoning (the request's limit was 8192
// tokens: …)", a 502 the group handed on, and a conversation held to that
// provider for its cache got it turn after turn. #7098 (juliasadler) and
// #10538 have the same from other agents and vendors. A reply cut void at
// the limit its request named is asked for once more with the room the
// model has (void_more.go).

// spender is a Chat vendor whose model spends a reply limit under needs on
// reasoning alone, and answers at one with room. It records the limit each
// request named.
type spender struct {
	mu    sync.Mutex
	asked []int64
	needs int64
	// spent is what a void counts, 0 for the whole limit it was asked at
	spent int64
	// refuse turns a request for n away; 0 for one it takes
	refuse func(n int64) (status int, body string)
}

const spenderSays = "here is the page"

func (v *spender) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	n := gjson.GetBytes(b, "max_tokens").Int()
	if n == 0 {
		n = gjson.GetBytes(b, "max_completion_tokens").Int()
	}
	v.mu.Lock()
	v.asked = append(v.asked, n)
	needs, spent, refuse := v.needs, v.spent, v.refuse
	v.mu.Unlock()
	if refuse != nil {
		if status, body := refuse(n); status > 0 {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			io.WriteString(w, body)
			return
		}
	}
	if spent == 0 {
		spent = n
	}
	thought := fmt.Sprintf("thinking within %d. ", n)
	say, end, out, reasoned := "", "length", spent, spent
	if n >= needs {
		say, end, out, reasoned = spenderSays, "stop", 12000, 11900
	}
	used := fmt.Sprintf(`"usage":{"prompt_tokens":1000,"completion_tokens":%d,"completion_tokens_details":{"reasoning_tokens":%d}}`, out, reasoned)
	if !gjson.GetBytes(b, "stream").Bool() {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"id":"c1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":%q,"reasoning_content":%q},"finish_reason":%q}],%s}`, say, thought, end, used)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	lines := []string{fmt.Sprintf(`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":%q}}]}`, thought)}
	if say != "" {
		lines = append(lines, fmt.Sprintf(`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{"content":%q}}]}`, say))
	}
	lines = append(lines, fmt.Sprintf(`data: {"id":"c1","object":"chat.completion.chunk","choices":[{"index":0,"delta":{},"finish_reason":%q}],%s}`, end, used), `data: [DONE]`)
	io.WriteString(w, sse(lines...))
}

// take is the limits asked for since the last take.
func (v *spender) take() []int64 {
	v.mu.Lock()
	defer v.mu.Unlock()
	a := v.asked
	v.asked = nil
	return a
}

func (v *spender) set(f func()) {
	v.mu.Lock()
	defer v.mu.Unlock()
	f()
}

// spenderAt saves v as the provider id, with model.
func spenderAt(t *testing.T, id, model string, v *spender, also ...func(*provider.Provider)) provider.Provider {
	t.Helper()
	srv := httptest.NewServer(v)
	t.Cleanup(srv.Close)
	p := provider.Provider{ID: id, Name: strings.ToUpper(id), Key: "k", Models: []string{model}, Chat: srv.URL + "/v1"}
	for _, f := range also {
		f(&p)
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return p
}

// voidPath is one of the four protocols an agent asks in, streamed or not.
type voidPath struct {
	name   string
	stream bool
	path   func(model string) string
	body   func(model string, limit int) string
	// once are what a stream that ended well says, once each
	once []string
}

func voidPaths() []voidPath {
	at := func(p string) func(string) string { return func(string) string { return p } }
	var out []voidPath
	for _, stream := range []bool{true, false} {
		kind, verb := " whole", ":generateContent"
		if stream {
			kind, verb = " streamed", ":streamGenerateContent?alt=sse"
		}
		out = append(out,
			voidPath{"chat" + kind, stream, at("/v1/chat/completions"), func(m string, n int) string {
				return fmt.Sprintf(`{"model":%q,"stream":%v,"max_tokens":%d,"messages":[{"role":"user","content":"draw the page"}]}`, m, stream, n)
			}, []string{"data: [DONE]"}},
			voidPath{"messages" + kind, stream, at("/v1/messages"), func(m string, n int) string {
				return fmt.Sprintf(`{"model":%q,"stream":%v,"max_tokens":%d,"messages":[{"role":"user","content":"draw the page"}]}`, m, stream, n)
			}, []string{"event: message_start", "event: message_stop"}},
			voidPath{"responses" + kind, stream, at("/v1/responses"), func(m string, n int) string {
				return fmt.Sprintf(`{"model":%q,"stream":%v,"max_output_tokens":%d,"input":"draw the page"}`, m, stream, n)
			}, []string{"event: response.created", "event: response.completed"}},
			voidPath{"gemini" + kind, stream, func(m string) string { return "/v1beta/models/" + m + verb }, func(m string, n int) string {
				return fmt.Sprintf(`{"generationConfig":{"maxOutputTokens":%d},"contents":[{"role":"user","parts":[{"text":"draw the page"}]}]}`, n)
			}, []string{`"finishReason":"STOP"`}},
		)
	}
	return out
}

// askTurn sends a request of session's.
func askTurn(s *Server, session, path, body string) (int, string) {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("x-session-id", session)
	s.Handler().ServeHTTP(rec, req)
	return rec.Code, rec.Body.String()
}

func askTurnChat(s *Server, session, model string, limit int) (int, string) {
	return askTurn(s, session, "/v1/chat/completions",
		fmt.Sprintf(`{"model":%q,"stream":true,"max_tokens":%d,"messages":[{"role":"user","content":"draw the page"}]}`, model, limit))
}

// ledgerOut is the output tokens written to the ledger once it has want of
// them, or after a while without.
func ledgerOut(want int) (got int) {
	for end := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got = 0
		for _, r := range usage.Load(time.Time{}) {
			got += r.Output
		}
		if got == want || time.Now().After(end) {
			return got
		}
	}
}

func TestLimitNeverReissues(t *testing.T) {
	for _, model := range []string{"kimi-k9-lab", "deepseek-v9-lab"} {
		for _, a := range voidPaths() {
			t.Run(model+" "+a.name, func(t *testing.T) {
				fresh(t)
				v := &spender{needs: 32768}
				spenderAt(t, "od", model, v)
				id := "od/" + model
				s := New()
				for range 2 {
					code, body := askTurn(s, "one", a.path(id), a.body(id, 8192))
					if asks := v.take(); !slices.Equal(asks, []int64{8192}) || strings.Contains(body, spenderSays) || body == "" {
						t.Errorf("asked for %v, got %d: %.240s", asks, code, body)
					}
				}
				if got := ledgerOut(16384); got != 16384 {
					t.Errorf("charged %d output tokens for two requests, want 16384", got)
				}
			})
		}
	}
}

// A reply cut well short of the limit it named was cut by the vendor's
// own, which more asked for doesn't move: it fails at once, as before.
func TestVoidCutShortOfItsLimitIsNotRaised(t *testing.T) {
	fresh(t)
	v := &spender{needs: 1 << 30, spent: 4096}
	spenderAt(t, "od", "kimi-k9-lab", v)
	_, body := askTurnChat(New(), "one", "od/kimi-k9-lab", 8192)
	if asked := v.take(); !slices.Equal(asked, []int64{8192}) || !strings.Contains(body, "an empty reply") {
		t.Errorf("cut at 4096 of 8192, asked for %v: %s", asked, body)
	}
}
