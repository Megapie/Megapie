package gateway

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"

	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
)

// @Airan_FS on X (11-17): an agy-cli account out of its quota answered
// "⚠ Individual quota reached. Please upgrade your subscription to
// increase your limits. Resets in …" as the model's reply, and the next
// account was never asked. The agy-cli plugin (plugins packages/agy-cli,
// 0.1.87) now ends such a turn with a rate_limit_error in these words,
// after the message_start it has already streamed; the reset is Google's,
// written as Go prints a duration ("Resets in 1h18m40s.", the words a
// user quoted on discuss.ai.google.dev).
const agyQuotaNotice = "Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 1h18m40s."

func agyQuotaStream(text string) string {
	lines := []string{
		"event: message_start\ndata: " + `{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"usage":{"input_tokens":0,"output_tokens":0}}}`,
	}
	if text != "" {
		lines = append(lines,
			"event: content_block_start\ndata: "+`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			"event: content_block_delta\ndata: "+`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"`+text+`"}}`,
			"event: content_block_stop\ndata: "+`{"type":"content_block_stop","index":0}`)
	}
	return sse(append(lines, "event: error\ndata: "+`{"type":"error","error":{"type":"rate_limit_error","message":"agy bridge: Antigravity quota reached: `+agyQuotaNotice+`"}}`)...)
}

func TestAgyCLIQuotaNoticeDoesNotChangeProvider(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", agyQuotaStream("")}}}
	b := &scripted{replies: []reply{{200, "", chatOK}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	scriptedOn(t, "b", provider.Chat, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := postAs(t, s, "", `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	checkReply(t, code, body, 200, "Individual quota reached")
	if !strings.Contains(body, `"error"`) || strings.Contains(body, "hello") {
		t.Fatalf("wrong stream: %s", body)
	}
	if a.n != 1 || b.n != 0 {
		t.Errorf("calls %d/%d", a.n, b.n)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Status != 429 || r.Tries[0].Rest != nil {
		t.Fatalf("tries %+v", r.Tries)
	}
	checkNoAccountPenalty(t, "a", "a/m")
}

func TestAgyCLIQuotaNoticeMidReplyPreservesPartialText(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", agyQuotaStream("PARTIAL answer")}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	s := New()
	code, body := postAs(t, s, "", `{"model":"a/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 200 || a.n != 1 || !strings.Contains(body, "PARTIAL answer") || !strings.Contains(body, "Individual quota reached") {
		t.Fatalf("the client got %s", body)
	}
	checkNoAccountPenalty(t, "a", "a/m")
}

// The reset as agy's notice writes it, as Go prints a duration.
func TestAgyQuotaNoticeResetIsRead(t *testing.T) {
	for _, c := range []struct {
		body string
		want time.Duration
	}{
		{agyQuotaNotice, time.Hour + 18*time.Minute + 40*time.Second},
		{"Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 45m2s.", 45*time.Minute + 2*time.Second},
		{"Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 26s.", 26 * time.Second},
		{"Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 120h5m0s.", 120*time.Hour + 5*time.Minute},
		{"Individual quota reached. Please upgrade your subscription to increase your limits. Resets in 4h.", 4 * time.Hour},
		{"Individual quota reached. Please upgrade your subscription to increase your limits.", 0},
	} {
		if got := provider.ResetInterval([]byte(c.body)); got != c.want {
			t.Errorf("%s: %v, want %v", c.body, got, c.want)
		}
	}
}

// Through the gateway and the plugin host: the agy-cli plugin's Claude
// model refused with agy's notice, the next request for its other model on
// the same account goes to it and is answered.
func TestAgyCLIQuotaLeavesTheOtherPoolAsked(t *testing.T) {
	var mu sync.Mutex
	var paths []string
	// no model of it free, as agy-cli lists none: a paid model beside a
	// free one rests alone anyway (PaidBesideFree)
	t.Setenv("FAKE_NO_FREE", "1")
	pid := besideFake(t, "agy-cli", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/messages") {
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"agy bridge: Antigravity quota reached: `+agyQuotaNotice+`"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"choices":[{"delta":{"content":"hello"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`))
	}))
	s := New()
	if code, body := postAs(t, s, "", `{"model":"`+pid+`/fake-claude","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusTooManyRequests {
		t.Fatalf("the Claude model answered %d %s", code, body)
	}
	code, body := postAs(t, s, "", `{"model":"`+pid+`/fake-1","messages":[{"role":"user","content":"hi"}]}`)
	mu.Lock()
	defer mu.Unlock()
	if code != 200 || !strings.Contains(body, "hello") {
		t.Fatalf("the other pool's model: %d %s (vendor asked %v)", code, body, paths)
	}
}

// @Airan_FS on X (11-23): with an Antigravity account's Claude quota used
// up, agy ends the turn "⚠ Third-party quota reached. Please switch to
// Gemini models or upgrade your subscription to increase your limits.
// Resets in 3h22m19s." The quota is of the Claude and GPT-OSS pool, not
// the account: Gemini's is still there. The agy-cli plugin (0.1.114)
// relays it as a rate_limit_error in agy's words.
const agyThirdPartyNotice = "Third-party quota reached. Please switch to Gemini models or upgrade your subscription to increase your limits. Resets in 3h22m19s."

const agyThirdPartyReset = 3*time.Hour + 22*time.Minute + 19*time.Second

func TestAgyThirdPartyQuotaThroughThePlugin(t *testing.T) {
	var mu sync.Mutex
	var claude, other int
	t.Setenv("FAKE_NO_FREE", "1")
	pid := besideFake(t, "agy-cli", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/messages") {
			claude++
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"agy bridge: Antigravity quota reached: `+agyThirdPartyNotice+`"}}`)
			return
		}
		other++
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"choices":[{"delta":{"content":"hello"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`))
	}))
	s := New()
	post := func(model string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"`+pid+`/`+model+`","messages":[{"role":"user","content":"hi"}]}`)))
		return rec
	}
	for i := range 2 {
		rec := post("fake-claude")
		if rec.Code != http.StatusTooManyRequests || strings.Contains(rec.Body.String(), `"content":"`) {
			t.Fatalf("the Claude model, ask %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
		checkReply(t, rec.Code, rec.Body.String(), 429, agyThirdPartyNotice)
		if delay := rec.Header().Get("Retry-After"); delay != "" {
			t.Errorf("synthesized retry delay %q", delay)
		}
	}
	rec := post("fake-1")
	mu.Lock()
	defer mu.Unlock()
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "hello") {
		t.Fatalf("the other pool's model: %d %s", rec.Code, rec.Body.String())
	}
	if claude != 2 || other != 1 {
		t.Fatalf("the vendor was asked for Claude %d times and the other model %d, want two and one", claude, other)
	}
}

// plugins#2093 (evan-hakuya, 12-07): through the agy-tui plugin (0.1.40 and
// later), Opus 5.5 was refused with agy's "Third-party quota reached", and
// magpie held the whole account until the reset: the next request for
// agy-tui/gemini-4-neon on the same account was answered the stored 429 in
// about 10 ms, while its Gemini pool had 97.57% left. agy-tui words the
// notice as agy-cli does, behind its own "agy-tui:" (sinsoul's agy 1.5.25
// screen, in plugins#2093), so the Claude & GPT pool rests and Gemini is
// still asked.
const agyTUIThirdParty = "agy-tui: Antigravity quota reached: Third-party quota reached. Please switch to Gemini models or upgrade your subscription to increase your limits. Resets in 4h41m53s."

const agyTUIThirdPartyReset = 4*time.Hour + 41*time.Minute + 53*time.Second

func TestAgyTUIQuotaThroughThePlugin(t *testing.T) {
	var mu sync.Mutex
	var claude, other int
	t.Setenv("FAKE_NO_FREE", "1")
	pid := besideFake(t, "agy-tui", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		mu.Lock()
		defer mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/messages") {
			claude++
			w.Header().Set("Retry-After", "16913")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"`+agyTUIThirdParty+`"}}`)
			return
		}
		other++
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"choices":[{"delta":{"content":"hello"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`))
	}))
	s := New()
	for i := range 2 {
		if code, body := postAs(t, s, "", `{"model":"`+pid+`/fake-claude","messages":[{"role":"user","content":"hi"}]}`); code != http.StatusTooManyRequests {
			t.Fatalf("the Claude model, ask %d: %d %s", i+1, code, body)
		}
	}
	code, body := postAs(t, s, "", `{"model":"`+pid+`/fake-1","messages":[{"role":"user","content":"hi"}]}`)
	mu.Lock()
	defer mu.Unlock()
	if code != 200 || !strings.Contains(body, "hello") {
		t.Fatalf("the Gemini pool's model: %d %s", code, body)
	}
	if claude != 2 || other != 1 {
		t.Fatalf("the vendor was asked for Claude %d times and the other model %d, want two and one", claude, other)
	}
}

// CNYellowMaster on X (magpie 0.1.6650, agy-tui 0.1.86): the 首选账号's
// Gemini pool at 0%, Claude and GPT at 86%. agy's 429 for Gemini came out
// of the agy-tui plugin as "Antigravity quota or rate limit reached:
// RESOURCE_EXHAUSTED (code 429): …", words that named no pool, so it rested
// the whole account. Each agy plugin's 429 of a model, in each of its
// framings, rests that model on the account (its pool upstream), and the
// account's other models are still asked; the AI credits refusal, the one
// of the whole account, still rests the account.
const agyTUIExhausted = "agy-tui: Antigravity quota or rate limit reached: RESOURCE_EXHAUSTED (code 429): Resource has been exhausted (e.g. check quota)."

// agy-tui 0.1.92 reports a bare RESOURCE_EXHAUSTED without a reset
// (plugins#2702). It only limits the model's pool, even via a relay (#10633).
const agyTUIBareRate = "agy-tui: Antigravity rate limited (RESOURCE_EXHAUSTED, no reset given)"

func TestAgyTUIGeminiPoolOutKeepsClaudeOnTheAccount(t *testing.T) {
	for _, said := range []string{agyTUIExhausted, agyTUIBareRate} {
		t.Run(said[9:44], func(t *testing.T) { geminiPoolOutKeepsClaude(t, said) })
	}
}

func geminiPoolOutKeepsClaude(t *testing.T, said string) {
	var mu sync.Mutex
	var asked []string
	t.Setenv("FAKE_NO_FREE", "1")
	pid := besideFake(t, "agy-tui", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		claude := strings.HasSuffix(r.URL.Path, "/messages")
		mu.Lock()
		asked = append(asked, who+map[bool]string{true: " claude", false: " gemini"}[claude])
		mu.Unlock()
		if claude {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, sse(`event: message_start
data: {"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"fake-claude","content":[],"usage":{"input_tokens":1,"output_tokens":0}}}`,
				`event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
				`event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"claude from `+who+`"}}`,
				`event: content_block_stop
data: {"type":"content_block_stop","index":0}`,
				`event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":3}}`,
				`event: message_stop
data: {"type":"message_stop"}`))
			return
		}
		if who == "k1" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusTooManyRequests)
			io.WriteString(w, `{"type":"error","error":{"type":"rate_limit_error","message":"`+said+`"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"choices":[{"delta":{"content":"gemini from `+who+`"}}]}`,
			`data: {"choices":[{"delta":{},"finish_reason":"stop"}]}`, `data: [DONE]`))
	}))
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if _, err := plugin.APIKey(ctx, "agy-tui", 0, nil, "k2", plugin.NewAccount); err != nil {
		t.Fatal(err)
	}
	plugin.WaitListed(ctx)
	ls := provider.Logins(pid)
	if len(ls) != 2 || !ls[0].Active || !ls[1].On {
		t.Fatalf("accounts %+v, want the first in use and a second on beside it", ls)
	}
	s := New()
	took := func() func() time.Duration { at := time.Now(); return func() time.Duration { return time.Since(at) } }
	reset := func() []string {
		mu.Lock()
		defer mu.Unlock()
		was := asked
		asked = nil
		return was
	}

	since := took()
	code, body := postAs(t, s, "", `{"model":"`+pid+`/fake-1","messages":[{"role":"user","content":"hi"}]}`)
	checkReply(t, code, body, 429, said)
	if d := since(); d > 20*time.Second {
		t.Fatalf("refusal took %v", d)
	}
	if got := strings.Join(reset(), ","); got != "k1 gemini" {
		t.Fatalf("first request: %s", got)
	}
	code, body = postAs(t, s, "", `{"model":"`+pid+`/fake-1","messages":[{"role":"user","content":"hi"}]}`)
	checkReply(t, code, body, 429, said)
	if got := strings.Join(reset(), ","); got != "k1 gemini" {
		t.Fatalf("second request: %s", got)
	}
	code, body = postAs(t, s, "", `{"model":"`+pid+`/fake-claude","messages":[{"role":"user","content":"hi"}]}`)
	if got := strings.Join(reset(), ","); code != 200 || !strings.Contains(body, "claude from k1") || got != "k1 claude" {
		t.Fatalf("Claude after Gemini's pool ran out: %d %s, asked %s; want the 首选账号", code, body, got)
	}
}
