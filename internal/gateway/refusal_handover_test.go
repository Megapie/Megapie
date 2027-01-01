package gateway

import (
	"regexp"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// GLM on a Chat API reasoning, its filter then ending the reply with
// nothing said: Zhipu's finish_reason "sensitive" (yhwangl on X: the
// thinking was shown, the answer never came, and the next model wasn't
// asked).
var glmThoughtThenSensitive = sse(
	`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"first thought"}}]}`,
	`data: {"id":"c1","choices":[{"index":0,"delta":{"reasoning_content":" second thought"}}]}`,
	`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"sensitive"}],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}`,
	`data: [DONE]`)

// The same, ended by OpenAI's content_filter.
var chatThoughtThenFiltered = strings.Replace(glmThoughtThenSensitive, `"sensitive"`, `"content_filter"`, 1)

// The same, ended by Zhipu's 1301 error mid-stream.
var glmThoughtThen1301 = sse(
	`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"first thought"}}]}`,
	`data: {"id":"c1","choices":[{"index":0,"delta":{"reasoning_content":" second thought"}}]}`,
	`data: {"error":{"code":"1301","message":"系统检测到输入或生成内容可能包含不安全或敏感内容，请您避免输入易产生敏感内容的提示语，感谢您的配合。"}}`)

// An Anthropic API's reasoning, its thinking block still open when the
// filter's stop_reason "refusal" ends it.
var glmAnthropicThoughtThenRefused = sse(
	`event: message_start`+"\n"+`data: {"type":"message_start","message":{"id":"m1","role":"assistant","model":"glm-5.1","content":[],"usage":{"input_tokens":3}}}`,
	`event: content_block_start`+"\n"+`data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"first thought"}}`,
	`event: content_block_delta`+"\n"+`data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":" second thought"}}`,
	`event: message_delta`+"\n"+`data: {"type":"message_delta","delta":{"stop_reason":"refusal","stop_sequence":null},"usage":{"output_tokens":5}}`,
	`event: message_stop`+"\n"+`data: {"type":"message_stop"}`)

const chatStreamAsk = `{"model":"group/g","stream":true,"messages":[{"role":"user","content":"hi"}]}`

func TestRefusalAfterShownThinkingStaysInStream(t *testing.T) {
	for _, up := range []struct {
		name  string
		proto provider.Protocol
		body  string
	}{
		{"chat sensitive", provider.Chat, glmThoughtThenSensitive},
		{"chat content_filter", provider.Chat, chatThoughtThenFiltered},
		{"chat 1301", provider.Chat, glmThoughtThen1301},
		{"anthropic refusal", provider.Anthropic, glmAnthropicThoughtThenRefused},
	} {
		for _, client := range []struct {
			name, path, ask string
		}{
			{"messages", "/v1/messages", claudeCodeAsk},
			{"chat", "/v1/chat/completions", chatStreamAsk},
			{"responses", "/v1/responses", codexAsk},
		} {
			t.Run(up.name+" to "+client.name, func(t *testing.T) {
				fresh(t)
				a := &scripted{replies: []reply{{200, "text/event-stream", up.body}}}
				b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
				scriptedOn(t, "a", up.proto, a)
				scriptedOn(t, "b", provider.Anthropic, b)
				orderedTestGroup(t, "m", "a/m", "b/m")
				s := New()
				code, body := sendTo(s, client.path, strings.Replace(client.ask, "group/g", "auto/m", 1))
				if code != 200 || a.n != 1 || b.n != 0 || !strings.Contains(body, "first thought") || !strings.Contains(body, " second thought") || strings.Contains(body, "from b") {
					t.Fatalf("%d (a %d b %d) %s", code, a.n, b.n, body)
				}
				said := withoutMinted(body)
				if !strings.Contains(said, "sensitive") && !strings.Contains(said, "filter") && !strings.Contains(said, "refusal") && !strings.Contains(said, "1301") && !strings.Contains(said, "敏感") {
					t.Fatalf("lost refusal: %s", body)
				}
				if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil {
					t.Fatalf("tries: %+v", r.Tries)
				}
				if s.resting("a") {
					t.Fatal("the refused member was set aside")
				}
			})
		}
	}
}

// With nobody behind it, the refusal after shown reasoning is the
// agent's, as before.
func TestRefusalAfterShownThinkingWithNoOneElse(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", glmThoughtThenSensitive}}}
	scriptedOn(t, "a", provider.Chat, a)
	s := New()
	code, body := sendTo(s, "/v1/chat/completions", strings.Replace(chatStreamAsk, "group/g", "a/m", 1))
	if code != 200 || a.n != 1 || !strings.Contains(body, "first thought") || !strings.Contains(body, `"finish_reason":"sensitive"`) {
		t.Fatalf("%d (a %d): %s", code, a.n, body)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Rest != nil {
		t.Fatalf("tries: %+v", r.Tries)
	}
}

func TestRefusalAfterThinkingAndTextGoesToClient(t *testing.T) {
	fresh(t)
	late := sse(
		`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant","reasoning_content":"first thought"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"half"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"sensitive"}]}`,
		`data: [DONE]`)
	a := &scripted{replies: []reply{{200, "text/event-stream", late}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Anthropic, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := sendTo(s, "/v1/chat/completions", strings.Replace(chatStreamAsk, "group/g", "auto/m", 1))
	if code != 200 || a.n != 1 || b.n != 0 || body != late {
		t.Fatalf("%d (a %d b %d) %s", code, a.n, b.n, body)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil {
		t.Fatalf("tries: %+v", r.Tries)
	}
	if s.resting("a") {
		t.Fatal("the member that answered before its filter's code was set aside")
	}
}

func TestRefusalDoesNotGoToEitherAlternate(t *testing.T) {
	fresh(t)
	a := &scripted{replies: []reply{{200, "text/event-stream", glmAnthropicThoughtThenRefused}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", glmAnthropicThoughtThenRefused}}}
	c := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "a", provider.Anthropic, a)
	scriptedOn(t, "b", provider.Anthropic, b)
	scriptedOn(t, "c", provider.Anthropic, c)
	orderedTestGroup(t, "m", "a/m", "b/m", "c/m")
	s := New()
	code, body := sendTo(s, "/v1/messages", strings.Replace(claudeCodeAsk, "group/g", "auto/m", 1))
	if code != 200 || a.n != 1 || b.n != 0 || c.n != 0 || strings.Contains(body, "from b") || !strings.Contains(body, "refusal") || strings.Count(body, `"type":"message_start"`) != 1 {
		t.Fatalf("%d (a %d b %d c %d) %s", code, a.n, b.n, c.n, body)
	}
}

// The vendors' words for their filter refusing, beside OpenAI's and
// Anthropic's: Zhipu's, DashScope's and Volcengine Ark's.
func TestSensitiveContentRefusals(t *testing.T) {
	for _, raw := range []string{
		`{"error":{"code":"1301","message":"系统检测到输入或生成内容可能包含不安全或敏感内容"}}`,
		`{"error":{"code":"data_inspection_failed","type":"data_inspection_failed","message":"Input data may contain inappropriate content."}}`,
		`{"code":"DataInspectionFailed","message":"Output data may contain inappropriate content."}`,
		`{"error":{"code":"OutputTextSensitiveContentDetected","message":"The request failed because the output text may contain sensitive information."}}`,
		`{"error":{"code":"InputTextSensitiveContentDetected","message":"x"}}`,
	} {
		if _, ok := policyRefusal([]byte(raw)); !ok {
			t.Errorf("not a refusal: %s", raw)
		}
	}
	for _, raw := range []string{
		`{"error":{"code":"1301","message":"rate limited"}}`,
		`{"error":{"code":"1113","message":"余额不足"}}`,
	} {
		if _, ok := policyRefusal([]byte(raw)); ok {
			t.Errorf("a refusal: %s", raw)
		}
	}
	if stopFromChat("sensitive") != "filter" {
		t.Error("Zhipu's sensitive is not the filter's stop")
	}
	if stopFromChat("content-filter") != "filter" {
		t.Error("xiaomi's hyphenated content-filter is not the filter's stop")
	}
	if stopFromAnthropic("content-filter") != "filter" {
		t.Error("an Anthropic-shaped relay's hyphenated content-filter is not the filter's stop")
	}
}

func TestHyphenatedFilterFinishGoesToClient(t *testing.T) {
	fresh(t)
	late := sse(
		`data: {"id":"c1","choices":[{"index":0,"delta":{"role":"assistant"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{"content":"The request was rejected because it was considered high risk"}}]}`,
		`data: {"id":"c1","choices":[{"index":0,"delta":{},"finish_reason":"content-filter"}]}`,
		`data: [DONE]`)
	a := &scripted{replies: []reply{{200, "text/event-stream", late}}}
	b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
	scriptedOn(t, "a", provider.Chat, a)
	scriptedOn(t, "b", provider.Anthropic, b)
	orderedTestGroup(t, "m", "a/m", "b/m")
	s := New()
	code, body := sendTo(s, "/v1/chat/completions", strings.Replace(chatStreamAsk, "group/g", "auto/m", 1))
	if code != 200 || a.n != 1 || b.n != 0 || body != late {
		t.Fatalf("%d (a %d b %d) %s", code, a.n, b.n, body)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Fail != failRefused || r.Tries[0].Rest != nil {
		t.Fatalf("tries: %+v", r.Tries)
	}
	if s.resting("a") {
		t.Fatal("the member that answered before its filter's code was set aside")
	}
}

func TestThinkingErrorsDoNotSwitchOnEveryPath(t *testing.T) {
	chatThought := strings.Join(strings.SplitAfter(glmThoughtThenSensitive, "\n\n")[:2], "")
	anthropicThought := strings.Join(strings.SplitAfter(glmAnthropicThoughtThenRefused, "\n\n")[:4], "")
	anthropicError := func(typ, msg string) string {
		return anthropicThought + sse(`event: error`+"\n"+`data: {"type":"error","error":{"type":"`+typ+`","message":"`+msg+`"}}`)
	}
	for _, up := range []struct {
		name, model string
		proto       provider.Protocol
		refused     string
		overloaded  string
		invalid     string
	}{
		{"claude", "claude-opus-5-5", provider.Anthropic, glmAnthropicThoughtThenRefused,
			anthropicError("overloaded_error", "Overloaded"), anthropicError("invalid_request_error", "invalid tool schema")},
		{"gpt", "gpt-5.5", provider.Chat, chatThoughtThenFiltered,
			chatThought + sse(`data: {"error":{"message":"Overloaded","type":"server_error"}}`),
			chatThought + sse(`data: {"error":{"message":"invalid tool schema","type":"invalid_request_error"}}`)},
		{"gemini", "gemini-3-pro", provider.Chat, chatThoughtThenFiltered,
			chatThought + sse(`data: {"error":{"message":"Overloaded","type":"server_error"}}`),
			chatThought + sse(`data: {"error":{"message":"invalid tool schema","type":"invalid_request_error"}}`)},
	} {
		for _, end := range []string{"refused", "overloaded", "invalid"} {
			for _, client := range []struct {
				name, path, ask string
			}{
				{"messages", "/v1/messages", claudeCodeAsk},
				{"chat", "/v1/chat/completions", chatStreamAsk},
				{"responses", "/v1/responses", codexAsk},
			} {
				t.Run(up.name+" "+end+" to "+client.name, func(t *testing.T) {
					fresh(t)
					last := map[string]string{"refused": up.refused, "overloaded": up.overloaded, "invalid": up.invalid}[end]
					a := &scripted{replies: []reply{
						{200, "text/event-stream", last},
					}}
					scriptedOn(t, "a", up.proto, a)
					pa, err := provider.Find("a")
					if err != nil {
						t.Fatal(err)
					}
					pa.Models = []string{up.model}
					if err := provider.Save(*pa); err != nil {
						t.Fatal(err)
					}
					b := &scripted{replies: []reply{{200, "text/event-stream", anthropicAnswer}}}
					scriptedOn(t, "b", provider.Anthropic, b)
					change(t, "b", func(p *provider.Provider) { p.Models = []string{up.model} })
					orderedTestGroup(t, up.model, "a/"+up.model, "b/"+up.model)
					s := New()
					code, body := sendTo(s, client.path, strings.Replace(client.ask, "group/g", "auto/"+up.model, 1))
					r := lastRoute(s)
					if code != 200 || a.n != 1 || b.n != 0 || !strings.Contains(body, "first thought") || strings.Contains(body, "from b") || len(r.Tries) != 1 || r.Tries[0].Rest != nil {
						t.Fatalf("%d (a %d b %d) %s, tries %+v", code, a.n, b.n, body, r.Tries)
					}
					switch end {
					case "invalid":
						if !strings.Contains(body, "invalid tool schema") {
							t.Fatal(body)
						}
					case "overloaded":
						if !strings.Contains(strings.ToLower(body), "overloaded") {
							t.Fatal(body)
						}
					case "refused":
						if r.Tries[0].Fail != failRefused || (!strings.Contains(body, "refusal") && !strings.Contains(body, "filter")) {
							t.Fatalf("%s: %+v", body, r.Tries)
						}
					}
				})
			}
		}
	}
}

// minted is a value the gateway makes up for a reply: its ids and its
// times. A random id or a Unix second can spell a refusal's code
// ("created":1795713014 has 1301 in it, #5761).
var minted = regexp.MustCompile(`"(id|[a-z_]*_id|created|created_at)":\s*("[^"]*"|\d+)`)

// withoutMinted is a reply with every minted value blanked, for a check
// that a word the upstream said is gone from it.
func withoutMinted(body string) string { return minted.ReplaceAllString(body, `"$1":_`) }

// The check looks past what the gateway mints and still sees a refusal:
// a time or an id that spells 1301 is blanked, the upstream's code and
// words are not (#5761).
func TestWithoutMintedKeepsTheRefusal(t *testing.T) {
	minted := `data: {"id":"msg_9a1301f","created":1795713014,"response":{"created_at":1795713014,"item_id":"rs_1301"}}`
	if got := withoutMinted(minted); strings.Contains(got, "1301") {
		t.Errorf("a minted value kept: %s", got)
	}
	for _, said := range []string{
		`data: {"error":{"code":"1301","message":"系统检测到输入或生成内容可能包含不安全或敏感内容"}}`,
		`data: {"choices":[{"finish_reason":"sensitive"}]}`,
		`{"type":"refusal","refusal":"no"}`,
	} {
		if withoutMinted(said) != said {
			t.Errorf("the upstream's words changed: %s → %s", said, withoutMinted(said))
		}
	}
}
