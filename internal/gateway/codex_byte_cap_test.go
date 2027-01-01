package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
)

// nginx413 is the page nginx answers a body past client_max_body_size
// with, as a key provider in front of DeepSeek's chat API gave it to a
// Codex user (celestial_eagle_99230 on Discord: "1017dp: 413 Request
// Entity Too Large: a web page, not an API reply").
const nginx413 = "<html>\r\n<head><title>413 Request Entity Too Large</title></head>\r\n<body>\r\n<center><h1>413 Request Entity Too Large</h1></center>\r\n<hr><center>nginx</center>\r\n</body>\r\n</html>\r\n"

func askCodexStream(t *testing.T, s *Server, model, ua string) (int, http.Header, string) {
	t.Helper()
	gw := httptest.NewServer(s.Handler())
	t.Cleanup(gw.Close)
	req, _ := http.NewRequest("POST", gw.URL+"/v1/responses",
		strings.NewReader(`{"model":"`+model+`","stream":true,"input":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", ua)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode, resp.Header, string(b)
}

func byteCapRestsNobody(t *testing.T, s *Server) {
	t.Helper()
	for _, try := range lastRoute(s).Tries {
		if try.Rest != nil || try.Fail == failOverflow && try.Status == 413 {
			t.Fatalf("a byte cap rested the provider or was booked as an overflow: %+v", lastRoute(s).Tries)
		}
	}
	restingUntil.Lock()
	n := len(restingUntil.m)
	restingUntil.Unlock()
	if n != 0 {
		t.Fatalf("a byte cap persisted %d rests", n)
	}
}

const codexUA = "codex_cli_rs/0.162.3 (Mac OS 26.6.0; arm64) kitty"

func TestSlowCodexByteCapKeepsHTTPError(t *testing.T) {
	quietFast(t)
	fresh(t)
	hang := make(chan struct{})
	up := &scripted{hang: hang, replies: []reply{{413, "text/html", nginx413}}}
	scriptedOn(t, "dp", provider.Chat, up)
	time.AfterFunc(5*watchEvery, func() { close(hang) })
	s := New()
	code, headers, body := askCodexStream(t, s, "dp/m", codexUA)
	if code != 413 || headers.Get("Content-Type") != "text/html" || body != nginx413 {
		t.Fatalf("byte limit %d %v %q", code, headers, body)
	}
	if up.n != 1 {
		t.Fatalf("the refused body was sent %d times", up.n)
	}
	byteCapRestsNobody(t, s)
}

func TestCodexBeforeStreamKeepsHTTPError(t *testing.T) {
	for _, c := range []struct {
		name  string
		reply reply
	}{
		{"nginx 413", reply{413, "text/html", nginx413}},
		{"overflow 400", reply{400, "application/json", `{"error":{"message":"This model's maximum context length is 131072 tokens. However, you requested 140000 tokens.","type":"invalid_request_error","code":"invalid_request_error"}}`}},
		// the reporter's vendor (#4040), whose words carry no 's on the
		// model and only the code names the context
		{"overflow 400 without the model's", reply{400, "application/json", `{"error":{"code":"context_length_exceeded","message":"The message is longer than the model context length","type":"invalid_request_error"}}`}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			up := &scripted{replies: []reply{c.reply}}
			scriptedOn(t, "dp", provider.Chat, up)
			s := New()
			code, headers, body := askCodexStream(t, s, "dp/m", codexUA)
			ctype := headers.Get("Content-Type")
			if code != c.reply.code || ctype != c.reply.ctype || body != c.reply.body {
				t.Fatalf("changed API error: %d %s %s", code, ctype, body)
			}
			if up.n != 1 {
				t.Fatalf("the refused body was sent %d times", up.n)
			}
			byteCapRestsNobody(t, s)
		})
	}
}

func TestByteCapBeforeStreamStaysStatusForOthers(t *testing.T) {
	fresh(t)
	scriptedOn(t, "dp", provider.Chat, &scripted{replies: []reply{{413, "text/html", nginx413}}})
	code, _, body := askCodexStream(t, New(), "dp/m", "opencode/1.4.0 ai-sdk/openai")
	if code != 413 || body != nginx413 {
		t.Fatalf("another client's 413: %d %s", code, body)
	}
}

func TestSlowCodexRefusalPreservesReason(t *testing.T) {
	quietFast(t)
	fresh(t)
	const said = "agy bridge: this message's images come to 32.0 MB, more than the 30.0 MB agy takes in one request, so it was not sent. The largest is image 1 of 17 (13.8 MB)."
	hang := make(chan struct{})
	up := &scripted{hang: hang, replies: []reply{{400, "application/json", `{"error":{"type":"invalid_request_error","message":"` + said + `"}}`}}}
	scriptedOn(t, "ag", provider.Chat, up)
	time.AfterFunc(5*watchEvery, func() { close(hang) })
	code, headers, body := askCodexStream(t, New(), "ag/m", codexUA)
	if code != 400 || headers.Get("Content-Type") != "application/json" || gjson.Get(body, "error.type").String() != "invalid_request_error" || gjson.Get(body, "error.message").String() != said {
		t.Fatalf("lost refusal: %d %v %s", code, headers, body)
	}
	if up.n != 1 {
		t.Fatalf("the refused body was sent %d times", up.n)
	}
}
