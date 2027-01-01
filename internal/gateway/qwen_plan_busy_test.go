package gateway

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// The Qwen Token Plan's words for the 429 it answers under many requests
// at once, its quota far from used, as the reporter quoted them
// (pelikanade on X: "HTTP 429: Qwen Token Plan: Allocated quota exceeded,
// please increase your quota limit"; "Qwen Token Plan: " is magpie's
// label), in OpenAI's error shape on /compatible-mode/v1 and DashScope's
// own.
var qwenPlanBusyBodies = []string{
	`{"error":{"message":"Allocated quota exceeded, please increase your quota limit","type":"limit_requests","param":null,"code":"limit_requests"},"request_id":"x"}`,
	`{"code":"Throttling.AllocationQuota","message":"Allocated quota exceeded, please increase your quota limit.","request_id":"x"}`,
}

// scriptedAs is scriptedOn for a provider of the preset given, named
// name.
func scriptedAs(t *testing.T, id, name, preset string, s *scripted) {
	t.Helper()
	up := httptest.NewServer(s)
	t.Cleanup(up.Close)
	p := provider.Provider{ID: id, Name: name, Preset: preset, Key: "k", Models: []string{"m"}, Chat: up.URL + "/compatible-mode/v1"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
}

// qwenStreamOK is a whole reply streamed: magpie asks DashScope's Token
// Plan for one streamed (TestDashScopeWholeAskedStreamed).
const qwenStreamOK = "data: {\"id\":\"ok\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"hello\"},\"finish_reason\":null}]}\n\n" +
	"data: {\"id\":\"ok\",\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"

func qwenBusyTimes(n int, body string) *scripted {
	a := &scripted{}
	for range n {
		a.replies = append(a.replies, reply{429, "", body})
	}
	a.replies = append(a.replies, reply{200, "text/event-stream", qwenStreamOK})
	return a
}

func TestQwenPlanConcurrencyIsReturned(t *testing.T) {
	for _, said := range qwenPlanBusyBodies {
		fresh(t)
		a := qwenBusyTimes(2, said)
		scriptedAs(t, "qwen", "Qwen Token Plan", "qwen-token-plan", a)
		s := New()
		code, body := postAs(t, s, "", `{"model":"qwen/m","messages":[{"role":"user","content":"hi"}]}`)
		if code != 429 || a.n != 1 || body != said {
			t.Fatalf("first: %d %s after %d asks", code, body, a.n)
		}
		r := lastRoute(s)
		if len(r.Tries) != 1 || r.Tries[0].Status != 429 || r.Tries[0].Rest != nil || r.Tries[0].Fail != failRate {
			t.Errorf("%s: tries %+v", said, r.Tries)
		}
		restingUntil.Lock()
		rests := len(restingUntil.m)
		restingUntil.Unlock()
		if rests != 0 {
			t.Errorf("%s: %d rests after it answered", said, rests)
		}

		for i := range 2 {
			code, body = postAs(t, s, "", `{"model":"qwen/m","messages":[{"role":"user","content":"hi"}]}`)
			if a.n != i+2 || i == 0 && (code != 429 || body != said) || i == 1 && (code != 200 || !strings.Contains(body, "hello")) {
				t.Fatalf("client turn %d got %d %s after %d asks", i+2, code, body, a.n)
			}
		}
		fresh(t)
		a = qwenBusyTimes(99, said)
		scriptedAs(t, "qwen", "Qwen Token Plan", "qwen-token-plan", a)
		code, body = postAs(t, New(), "", `{"model":"qwen/m","messages":[{"role":"user","content":"hi"}]}`)
		if code != 429 || a.n != 1 || !strings.Contains(body, "Allocated quota exceeded") {
			t.Errorf("%s never clearing: %d after %d tries: %s", said, code, a.n, body)
		}
	}
}

func TestQwenPlanConcurrencyInAGroup(t *testing.T) {
	said := qwenPlanBusyBodies[0]
	group := func(t *testing.T, a *scripted) (*scripted, *Server) {
		b := &scripted{replies: []reply{{200, "", chatOK}}}
		scriptedAs(t, "qwen", "Qwen Token Plan", "qwen-token-plan", a)
		scriptedOn(t, "b", provider.Chat, b)
		orderedTestGroup(t, "m", "qwen/m", "b/m")
		return b, New()
	}

	for _, busy := range []int{2, 99} {
		fresh(t)
		a := qwenBusyTimes(busy, said)
		b, s := group(t, a)
		for turn := range 3 {
			code, body := postAs(t, s, "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`)
			if turn < busy {
				if code != 429 || body != said {
					t.Fatalf("turn %d: %d %s", turn, code, body)
				}
			} else {
				checkReply(t, code, body, 200, "hello")
			}
			if r := lastRoute(s); a.n != turn+1 || b.n != 0 || len(r.Tries) != 1 || r.Tries[0].Rest != nil || len(liveRests()) != 0 {
				t.Fatalf("turn %d: qwen %d b %d tries %+v", turn, a.n, b.n, r.Tries)
			}
		}
	}
}

func TestOtherVendorsAllocatedQuotaUnchanged(t *testing.T) {
	said := qwenPlanBusyBodies[0]
	for _, x := range []struct{ name, preset string }{
		{"Qwen (China)", "qwen-cn"},
		{"Bailian Token Plan", "bailian-token-plan"},
		{"Relay", ""},
	} {
		fresh(t)
		a := qwenBusyTimes(2, said)
		scriptedAs(t, "a", x.name, x.preset, a)
		if code, body := postAs(t, New(), "", `{"model":"a/m","messages":[{"role":"user","content":"hi"}]}`); body != said || code != 429 || a.n != 1 {
			t.Errorf("%s alone: %d after %d tries: %s", x.name, code, a.n, body)
		}

		fresh(t)
		a = qwenBusyTimes(2, said)
		b := &scripted{replies: []reply{{200, "", chatOK}}}
		scriptedAs(t, "a", x.name, x.preset, a)
		scriptedOn(t, "b", provider.Chat, b)
		orderedTestGroup(t, "m", "a/m", "b/m")
		if code, body := postAs(t, New(), "", `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`); code != 429 || body != said || a.n != 1 || b.n != 0 {
			t.Errorf("%s in a group: %d (a %d, b %d): %s", x.name, code, a.n, b.n, body)
		}
	}
}

// The rule is the Qwen Token Plan's host's, a custom provider's at it too,
// and its concurrency words only: its free allowance or a plan window
// used up, or a 429 of other words, isn't it.
func TestQwenPlanBusyScope(t *testing.T) {
	plan := provider.Provider{ID: "c", Chat: "https://token-plan.maas.qianwenaiapi.com/compatible-mode/v1", Key: "k"}
	for _, x := range []struct {
		p      provider.Provider
		status int
		body   string
		want   bool
	}{
		{plan, 429, qwenPlanBusyBodies[0], true},
		{plan, 429, qwenPlanBusyBodies[1], true},
		{provider.Provider{Preset: "qwen-token-plan"}, 429, qwenPlanBusyBodies[0], true},
		{plan, 500, qwenPlanBusyBodies[0], false},
		{plan, 429, `{"code":"Throttling.AllocationQuota","message":"Free allocated quota exceeded.","request_id":"x"}`, false},
		{plan, 429, `{"code":"Throttling.AllocationQuota","message":"hour allocated quota exceeded.","request_id":"x"}`, false},
		{plan, 429, `{"error":{"message":"You've used up this month's credits"}}`, false},
		{provider.Provider{Chat: "https://dashscope.aliyuncs.com/compatible-mode/v1"}, 429, qwenPlanBusyBodies[0], false},
		{provider.Provider{Chat: "https://token-plan.cn-beijing.maas.aliyuncs.com/compatible-mode/v1"}, 429, qwenPlanBusyBodies[0], false},
		{provider.Provider{Chat: "https://api.openai.com/v1"}, 429, qwenPlanBusyBodies[0], false},
	} {
		sample, words := provider.ErrorSample([]byte(x.body))
		_, throttle := x.p.Refusal(x.status, sample, words)
		if got := throttle == provider.ConcurrencyQueue; got != x.want {
			t.Errorf("%s %d %s: %v, want %v", x.p.Host(), x.status, x.body, got, x.want)
		}
	}
}

func TestQwenPlanConcurrencyOnAnthropic(t *testing.T) {
	fresh(t)
	ok := `{"id":"msg_1","type":"message","role":"assistant","model":"m","content":[{"type":"text","text":"hello"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`
	a := &scripted{replies: []reply{
		{429, "", `{"type":"error","error":{"type":"rate_limit_error","message":"Allocated quota exceeded, please increase your quota limit"}}`},
		{200, "", ok},
	}}
	up := httptest.NewServer(a)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "qwen", Name: "Qwen Token Plan", Preset: "qwen-token-plan", Key: "k", Models: []string{"m"}, Anthropic: up.URL + "/apps/anthropic"}); err != nil {
		t.Fatal(err)
	}
	code, body := postTo(t, New(), "/v1/messages", `{"model":"qwen/m","max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`)
	if code != 429 || !strings.Contains(body, "Allocated quota exceeded") || a.n != 1 {
		t.Fatalf("%d after %d tries: %s", code, a.n, body)
	}
}
