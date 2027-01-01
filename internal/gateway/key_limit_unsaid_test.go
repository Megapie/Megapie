package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/usage"
)

// A call of these tests is 4,000 characters asked and 2,000 answered: at
// about four characters a token, 1,000 tokens in and 500 out. A few more
// may be counted for what frames the prompt.
var (
	unsaidAsk    = strings.Repeat("ask. ", 800)
	unsaidAnswer = strings.Repeat("said ", 400)
)

const (
	unsaidIn, unsaidOut = 1000, 500
	unsaidFraming       = 20
)

// unsaidUpstream serves plan/m1, $1 a million tokens in and $10 out, with
// reply, in the API proto.
func unsaidUpstream(t *testing.T, proto provider.Protocol, reply http.HandlerFunc) {
	t.Helper()
	freshRates(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		reply(w, r)
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "plan", Name: "Plan", Key: "sk-plan", Models: []string{"m1"}}
	switch proto {
	case provider.Anthropic:
		p.Anthropic = up.URL
	case provider.Responses:
		p.Responses = up.URL + "/v1"
	default:
		p.Chat = up.URL + "/v1"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	s := settings.Load()
	s.ModelPrices = map[string]settings.ModelPrice{"plan/m1": {Input: new(1.0), Output: new(10.0), CacheRead: new(0.1), CacheWrite: new(0.0)}}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
}

// streams is a vendor's stream of events, then after.
func streams(after func(*http.Request), events ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(events...))
		w.(http.Flusher).Flush()
		if after != nil {
			after(r)
		}
	}
}

// open keeps a vendor's stream open until its caller is gone.
func open(r *http.Request) {
	select {
	case <-r.Context().Done():
	case <-time.After(30 * time.Second):
	}
}

// A vendor that says no usage of a stream, asked for it as every one is, had
// its caller's key spend nothing however much it streamed. What MegaPie
// estimates of it counts: of 4,000 tokens the third call takes the key to
// 4,500, so the fourth is refused, after a restart too. The usage log still
// says the vendor told none.
func TestKeyLimitCountsAStreamThatSaysNoUsage(t *testing.T) {
	fresh(t)
	budget.Forget()
	now := pinLimitClock(t)
	unsaidUpstream(t, provider.Chat, streams(nil,
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"`+unsaidAnswer+`"},"finish_reason":null}]}`,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`))
	keys, secrets := newCaller(t, "Alice")
	limit := &access.Limit{Period: "day", Tokens: 4000}
	setLimit(t, keys[0].ID, limit)
	h := New().Handler()
	call := func() int {
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"plan/m1","stream":true,"messages":[{"role":"user","content":"`+unsaidAsk+`"}]}`))
		r.Header.Set("Authorization", "Bearer "+secrets[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code
	}
	for i := range 3 {
		if code := call(); code != http.StatusOK {
			t.Fatalf("call %d, under the limit: %d", i+1, code)
		}
	}
	if code := call(); code != http.StatusTooManyRequests {
		t.Errorf("a key held to 4000 tokens a day was let in after three calls of 1500: %d", code)
	}
	budget.Forget()
	if code := call(); code != http.StatusTooManyRequests {
		t.Errorf("and after a restart: %d", code)
	}
	st := budget.Of(access.Key{ID: keys[0].ID, Limit: limit}, now)
	const in, out = 3 * unsaidIn, 3 * unsaidOut
	if st.Calls != 3 || st.Tokens < in+out || st.Tokens > in+out+3*unsaidFraming {
		t.Errorf("the key shows %d calls and %d tokens used, want 3 and about %d", st.Calls, st.Tokens, in+out)
	}
	// 3,000 in at $1 and 1,500 out at $10 a million: $0.003 + $0.015
	if want := in*1e-6 + out*10e-6; st.Cost < want || st.Cost > want+3*unsaidFraming*1e-6 {
		t.Errorf("the key shows $%.6f used, want about $%.6f", st.Cost, want)
	}
	for _, r := range usage.Load(time.Time{}) {
		if !r.IsRejected() && r.Input+r.Output != 0 {
			t.Errorf("the usage log has %d in and %d out of a call whose vendor said none", r.Input, r.Output)
		}
	}
}

// However a reply ends, a key's limit counts what its vendor said it used,
// and MegaPie's estimate of what the vendor didn't say; a request the
// vendor turned away used nothing.
func TestKeyLimitCountsWhatAVendorDidNotSay(t *testing.T) {
	const word = "END"
	answer := unsaidAnswer[:len(unsaidAnswer)-len(word)] + word
	chatDelta := `data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"` + answer + `"},"finish_reason":null}]}`
	responsesOpen := []string{
		`data: {"type":"response.created","response":{"id":"r1","status":"in_progress","output":[]}}`,
		`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
		`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"` + answer + `"}`,
	}
	anthropicOpen := []string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m1","content":[],"usage":{"input_tokens":700,"output_tokens":1}}}`,
		`event: content_block_start` + "\n" + `data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`event: content_block_delta` + "\n" + `data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"` + answer + `"}}`,
	}
	whole := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, body)
		}
	}
	const chat, responses, messages = "/v1/chat/completions", "/v1/responses", "/v1/messages"
	var leave context.CancelFunc // the agent goes away
	for _, c := range []struct {
		name  string
		proto provider.Protocol
		path  string
		// whole asks the reply unstreamed; leaves has the agent go away
		// when it has the reply's last word
		whole, leaves bool
		reply         http.HandlerFunc
		// the tokens counted, less than unsaidFraming more allowed for an
		// estimated prompt
		in, out int
	}{
		{name: "the vendor said both", proto: provider.Chat, path: chat, in: 700, out: 90,
			reply: streams(nil, chatDelta, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":700,"completion_tokens":90}}`, `data: [DONE]`)},
		{name: "a whole Chat reply with no usage", proto: provider.Chat, path: chat, whole: true, in: unsaidIn, out: unsaidOut,
			reply: whole(`{"choices":[{"index":0,"message":{"role":"assistant","content":"` + answer + `"},"finish_reason":"stop"}]}`)},
		{name: "a whole Messages reply with no usage", proto: provider.Anthropic, path: messages, whole: true, in: unsaidIn, out: unsaidOut,
			reply: whole(`{"id":"msg_1","type":"message","role":"assistant","model":"m1","content":[{"type":"text","text":"` + answer + `"}],"stop_reason":"end_turn"}`)},
		{name: "a whole Responses reply with no usage", proto: provider.Responses, path: responses, whole: true, in: unsaidIn, out: unsaidOut,
			reply: whole(`{"id":"r1","object":"response","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"` + answer + `","annotations":[]}]}]}`)},
		{name: "a Chat reply told as Messages", proto: provider.Chat, path: messages, in: unsaidIn, out: unsaidOut,
			reply: streams(nil, chatDelta, `data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`)},
		{name: "a Chat stream the agent left", proto: provider.Chat, path: chat, leaves: true, in: unsaidIn, out: unsaidOut,
			reply: streams(open, chatDelta)},
		{name: "a Responses stream the agent left", proto: provider.Responses, path: responses, leaves: true, in: unsaidIn, out: unsaidOut,
			reply: streams(open, responsesOpen...)},
		// its prompt was said as it began, and one token of its output
		{name: "a Messages stream the agent left", proto: provider.Anthropic, path: messages, leaves: true, in: 700, out: unsaidOut,
			reply: streams(open, anthropicOpen...)},
		{name: "a whole reply the agent didn't wait for", proto: provider.Chat, path: chat, whole: true, in: unsaidIn,
			reply: func(w http.ResponseWriter, r *http.Request) { leave(); open(r) }},
		{name: "a stream its vendor broke off", proto: provider.Responses, path: responses, in: unsaidIn, out: unsaidOut,
			reply: streams(nil, append(responsesOpen, `data: {"type":"response.failed","response":{"id":"r1","status":"failed","error":{"code":"server_error","message":"it broke"}}}`)...)},
		{name: "a request turned away", proto: provider.Chat, path: chat,
			reply: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, `{"error":{"message":"no such parameter","type":"invalid_request_error"}}`)
			}},
		{name: "a request turned away in its stream", proto: provider.Responses, path: responses,
			reply: streams(nil, responsesOpen[0], `data: {"type":"response.failed","response":{"id":"r1","status":"failed","error":{"code":"rate_limit_exceeded","message":"too many requests"}}}`)},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			budget.Forget()
			now := pinLimitClock(t)
			unsaidUpstream(t, c.proto, c.reply)
			keys, secrets := newCaller(t, "Alice")
			limit := &access.Limit{Period: "day", Tokens: 1e6}
			setLimit(t, keys[0].ID, limit)
			body := `{"model":"plan/m1","stream":true,"max_tokens":4000,"messages":[{"role":"user","content":"` + unsaidAsk + `"}]}`
			if c.path == responses {
				body = `{"model":"plan/m1","stream":true,"input":"` + unsaidAsk + `"}`
			}
			if c.whole {
				body = strings.Replace(body, `"stream":true`, `"stream":false`, 1)
			}
			var ctx context.Context
			ctx, leave = context.WithCancel(context.Background())
			defer leave()
			w := newHearing(0, word)
			if c.leaves {
				go func() { w.heard(0); leave() }()
			}
			r := httptest.NewRequestWithContext(ctx, "POST", c.path, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+secrets[0])
			New().Handler().ServeHTTP(w, r)
			if c.out > 0 && !strings.Contains(w.Body.String(), word) {
				t.Fatalf("the agent wasn't sent the reply: %d %.300s", w.Code, w.Body.String())
			}
			budget.Forget()
			st := budget.Of(access.Key{ID: keys[0].ID, Limit: limit}, now)
			more := int64(0)
			if c.in == unsaidIn {
				more = unsaidFraming
			}
			if want := int64(c.in + c.out); st.Tokens < want || st.Tokens > want+more {
				t.Errorf("the key shows %d tokens used, want about %d in and %d out", st.Tokens, c.in, c.out)
			}
		})
	}
}

// A key's turn relayed on Codex's own sign-in, which the user stops before
// ChatGPT's usage comes with its end, counts the same.
func TestKeyLimitCountsACodexTurnLeft(t *testing.T) {
	codexSignedIn(t)
	budget.Forget()
	freshRates(t)
	now := pinLimitClock(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		streams(open, `data: {"type":"response.created","response":{"id":"r1","model":"gpt-5.5"}}`,
			`data: {"type":"response.output_text.delta","delta":"`+unsaidAnswer+`END"}`)(w, r)
	}))
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	keys, secrets := newCaller(t, "Alice")
	limit := &access.Limit{Period: "day", Tokens: 1e6}
	setLimit(t, keys[0].ID, limit)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := newHearing(0, "END")
	go func() { w.heard(0); cancel() }()
	r := httptest.NewRequestWithContext(ctx, "POST", CodexPath+"/responses", strings.NewReader(`{"model":"gpt-5.5","stream":true,"input":"`+unsaidAsk+`"}`))
	r.Header.Set("Authorization", "Bearer "+secrets[0])
	New().Handler().ServeHTTP(w, r)
	if !strings.Contains(w.Body.String(), "END") {
		t.Fatalf("Codex wasn't sent the reply: %d %.300s", w.Code, w.Body.String())
	}
	st := budget.Of(access.Key{ID: keys[0].ID, Limit: limit}, now)
	if want := int64(unsaidIn + unsaidOut); st.Tokens < want || st.Tokens > want+unsaidFraming {
		t.Errorf("the key shows %d tokens used, want about %d in and %d out", st.Tokens, unsaidIn, unsaidOut)
	}
}

// A provider's budget counts the same: a call whose vendor said no usage
// is not free of it.
func TestBudgetCountsAStreamThatSaysNoUsage(t *testing.T) {
	fresh(t)
	unsaidUpstream(t, provider.Chat, streams(nil,
		`data: {"choices":[{"index":0,"delta":{"role":"assistant","content":"`+unsaidAnswer+`"},"finish_reason":null}]}`,
		`data: {"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`))
	// a call is 1,000 in at $1 and 500 out at $10 a million, $0.006: two
	// go past a cent
	if err := provider.SetBudget("plan", "day", &provider.SpendCap{USD: 0.01}); err != nil {
		t.Fatal(err)
	}
	h := New().Handler()
	body := `{"model":"plan/m1","stream":true,"messages":[{"role":"user","content":"` + unsaidAsk + `"}]}`
	for i := range 2 {
		if code, said, _ := postBody(t, h, body); code != http.StatusOK {
			t.Fatalf("call %d, under the budget: %d %s", i+1, code, said)
		}
	}
	if code, _, msg := postBody(t, h, body); code != http.StatusTooManyRequests || !strings.Contains(msg, "Plan has spent $0.01 of the $0.01 daily budget") {
		t.Errorf("a third call past the budget: %d %q", code, msg)
	}
}

// The prompt of a conversation's turn is mostly what its vendor read from
// its cache the turn before. A turn the agent stopped before its usage
// came counts that part as read from the cache again: a stop is not a
// whole conversation sent anew.
func TestKeyLimitCountsAStoppedTurnsPromptAsCached(t *testing.T) {
	fresh(t)
	budget.Forget()
	now := pinLimitClock(t)
	history := strings.Repeat("ask. ", 8000) // 40,000 characters, 10,000 tokens
	turns := 0
	unsaidUpstream(t, provider.Responses, func(w http.ResponseWriter, r *http.Request) {
		turns++
		if turns == 1 {
			streams(nil, `data: {"type":"response.created","response":{"id":"r1","status":"in_progress","output":[]}}`,
				`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_1","role":"assistant","content":[]}}`,
				`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_1","delta":"ok"}`,
				`data: {"type":"response.completed","response":{"id":"r1","object":"response","status":"completed","output":[{"type":"message","id":"msg_1","role":"assistant","content":[{"type":"output_text","text":"ok"}]}],"usage":{"input_tokens":10000,"input_tokens_details":{"cached_tokens":9900},"output_tokens":20}}}`)(w, r)
			return
		}
		streams(open, `data: {"type":"response.created","response":{"id":"r2","status":"in_progress","output":[]}}`,
			`data: {"type":"response.output_item.added","output_index":0,"item":{"type":"message","id":"msg_2","role":"assistant","content":[]}}`,
			`data: {"type":"response.output_text.delta","output_index":0,"content_index":0,"item_id":"msg_2","delta":"`+unsaidAnswer+`END"}`)(w, r)
	})
	keys, secrets := newCaller(t, "Alice")
	limit := &access.Limit{Period: "day", Tokens: 1e6}
	setLimit(t, keys[0].ID, limit)
	h := New().Handler()
	ask := func(input string, leaves bool) {
		t.Helper()
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		w := newHearing(0, "END")
		if leaves {
			go func() { w.heard(0); cancel() }()
		}
		r := httptest.NewRequestWithContext(ctx, "POST", "/v1/responses", strings.NewReader(`{"model":"plan/m1","stream":true,"input":[`+input+`]}`))
		r.Header.Set("Authorization", "Bearer "+secrets[0])
		r.Header.Set(SessionHeader, "s1")
		h.ServeHTTP(w, r)
		if w.Code != http.StatusOK {
			t.Fatalf("%d %.300s", w.Code, w.Body.String())
		}
	}
	first := `{"type":"message","role":"user","content":[{"type":"input_text","text":"` + history + `"}]}`
	ask(first, false)
	ask(first+`,{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}`+
		`,{"type":"message","role":"user","content":[{"type":"input_text","text":"`+unsaidAsk+`"}]}`, true)
	st := budget.Of(access.Key{ID: keys[0].ID, Limit: limit}, now)
	// the first turn: 100 not cached and 20 out, as the vendor said. The
	// second: the 1,000 it adds, and 500 out
	const want = 100 + 20 + unsaidIn + unsaidOut
	if st.Tokens < want || st.Tokens > want+2*unsaidFraming {
		t.Errorf("the key shows %d tokens used, want about %d: the 10,000 of the turn before are the vendor's cache's", st.Tokens, want)
	}
	// and at the prices: 1,100 in at $1, 520 out at $10, and 9,900 and then
	// 10,000 read from the cache at $0.10 a million
	if cost := 1100e-6 + 520*10e-6 + 19900*0.1e-6; st.Cost < cost-1e-6 || st.Cost > cost+2*unsaidFraming*1e-6 {
		t.Errorf("the key shows $%.6f used, want about $%.6f", st.Cost, cost)
	}
}
