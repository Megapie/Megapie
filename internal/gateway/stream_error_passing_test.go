package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

func checkUnchangedMessage(t *testing.T, status int, msg string) {
	t.Helper()
	rec := httptest.NewRecorder()
	streamError(rec, provider.Chat, "m", status, msg)
	for _, line := range strings.Split(rec.Body.String(), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if ok && gjson.Get(data, "error.message").String() == msg {
			return
		}
	}
	t.Errorf("%d %q changed on the wire: %s", status, msg, rec.Body.String())
}

func TestStreamErrorKeepsMessage(t *testing.T) {
	for _, c := range []struct {
		status int
		msg    string
	}{
		{503, "Upstream service temporarily unavailable"},
		{502, "Upstream response stream was interrupted"},
		{504, "A: no first token in 30s"},
		{502, "Upstream request failed"},
		{502, "Upstream HTTP/2 stream failed"},
		{521, "521 status code (no body)"},
		{503, "The service is temporarily unavailable. Please retry later."},
		{429, "Too many pending requests, please retry later"},
		{408, "the request took too long"},
		{400, "Invalid request parameters"},
		{401, "invalid api key"},
		{404, "model not found"},
		{400, "Concurrency limit exceeded for account, please retry later"},
		{400, "Too many pending requests, please retry later"},
		{400, "The service is temporarily unavailable. Please retry later."},
		{422, "当前并发请求过多，请稍后重试"},
		{400, "insufficient balance, please retry later after topping up"},
		{400, "Monthly usage limit reached, try again later"},
		{400, "Upstream rate limit exceeded, please retry later"},
	} {
		checkUnchangedMessage(t, c.status, c.msg)
	}
	for _, msg := range []string{"Upstream rate limit exceeded, please retry later", "503: Service temporarily unavailable", "connection error"} {
		checkUnchangedMessage(t, 503, msg)
	}
}

func TestSlowChatByteCapKeepsUpstreamReason(t *testing.T) {
	quietFast(t)
	fresh(t)
	const nginx = "<html>\r\n<head><title>413 Request Entity Too Large</title></head>\r\n<body>\r\n<center><h1>413 Request Entity Too Large</h1></center>\r\n<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n"
	hang := make(chan struct{})
	scriptedOn(t, "a", provider.Chat, &scripted{hang: hang, replies: []reply{{413, "text/html", nginx}}})
	time.AfterFunc(5*watchEvery, func() { close(hang) })
	code, body, _ := askChat(t, New(), "a/m", make(chan struct{}))
	if code != 413 || body != nginx {
		t.Fatalf("byte limit: %d %s", code, body)
	}
}

func TestStreamErrorByteCapInEveryShape(t *testing.T) {
	const capped = "A: 413 Request Entity Too Large"
	for _, c := range []struct {
		proto provider.Protocol
		msg   string
		kind  string
	}{
		{provider.Chat, capped, `"type":"request_too_large"`},
		{provider.Anthropic, capped, `"type":"request_too_large"`},
		{provider.Responses, capped, `"code":"request_too_large"`},
		{provider.Gemini, capped, `"status"`},
		{provider.Chat, "A: 413 prompt is too long: 300000 tokens > 200000 maximum", `"code":"context_length_exceeded"`},
	} {
		rec := httptest.NewRecorder()
		streamError(rec, c.proto, "a/m", http.StatusRequestEntityTooLarge, c.msg)
		body := rec.Body.String()
		if !strings.Contains(body, c.kind) {
			t.Errorf("%s %q: want %s in %s", c.proto, c.msg, c.kind, body)
		}
		if !strings.Contains(body, string(mustJSON(c.msg))) || strings.Contains(body, "(request_too_large)") {
			t.Errorf("%s: changed size error %q in %s", c.proto, c.msg, body)
		}
	}
}

func TestGroupReturnsBusyRelayMessage(t *testing.T) {
	const busy = `{"message":"Concurrency limit exceeded for account, please retry later","type":"upstream_error"}`
	for _, stream := range []bool{false, true} {
		t.Run(map[bool]string{false: "whole", true: "stream"}[stream], func(t *testing.T) {
			fresh(t)
			a := &scripted{replies: []reply{{400, "application/json", busy}}}
			b := &scripted{replies: []reply{{400, "application/json", busy}}}
			scriptedOn(t, "a", provider.Chat, a)
			scriptedOn(t, "b", provider.Chat, b)
			orderedTestGroup(t, "m", "a/m", "b/m")
			s := New()
			body := `{"model":"auto/m","messages":[{"role":"user","content":"hi"}]}`
			if stream {
				body = `{"model":"auto/m","stream":true,"messages":[{"role":"user","content":"hi"}]}`
			}
			status, raw := postAs(t, s, "", body)
			if status != 400 || raw != busy || a.n != 1 || b.n != 0 {
				t.Fatalf("%d calls %d/%d: %q", status, a.n, b.n, raw)
			}
		})
	}
}

func TestSlowHTTPErrorPreservesNumericCode(t *testing.T) {
	quietFast(t)
	fresh(t)
	const refusal = `{"error":{"type":"capacity_error","message":"busy","code":1302,"param":"model"}}`
	hang := make(chan struct{})
	up := &scripted{hang: hang, replies: []reply{{429, "application/json", refusal}}, limited: http.Header{"Retry-After": {"61"}}}
	scriptedOn(t, "a", provider.Responses, up)
	time.AfterFunc(5*watchEvery, func() { close(hang) })
	code, headers, body := askCodexStream(t, New(), "a/m", codexUA)
	if code != 429 || up.n != 1 || body != refusal || headers.Get("Retry-After") != "61" {
		t.Fatalf("error response: %d %v %s, %d requests", code, headers, body, up.n)
	}
}
