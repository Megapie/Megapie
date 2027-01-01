package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// commandCodeCap is Command Code's refusal of a Codex session's
// compaction (EDwinpzy on Discord, v0.1.2605, Codex Desktop on Windows,
// auto/deepseek-v4.1-flash): the history held many screenshots, and the
// summary request was over the vendor's byte cap. It came under a status
// of its own, not 413.
const commandCodeCap = `{"error":{"message":"Request body is 40.1 MB, over the 32 MB limit for one request (33554432 bytes)","type":"commandcode_error","code":400}}`

const commandCodeMost = 32 << 20

// screenshot is a ~2 MB screenshot's data URL, its n in it so each is
// told apart.
func screenshot(n int) string {
	return fmt.Sprintf("data:image/png;base64,SHOT%02d", n) + strings.Repeat("iVBORw0KGgo", 190_000)
}

// screenshotSession is the reporter's shape: a Codex session of twenty
// screenshots, ~42 MB, each read by a tool (view_image's output) or
// pasted into a user message, then the latest user message with a
// screenshot of its own. compact ends it in Codex's compaction trigger.
func screenshotSession(compact bool) string {
	var b strings.Builder
	b.WriteString(`{"model":"fake/m1","stream":true,"store":false,"prompt_cache_key":"thread-shots","input":[`)
	for i := range 19 {
		if i%2 == 0 {
			fmt.Fprintf(&b, `{"type":"message","role":"user","content":[{"type":"input_text","text":"look at screen %d"},{"type":"input_image","image_url":"%s"}]},`, i, screenshot(i))
			continue
		}
		fmt.Fprintf(&b, `{"type":"function_call","call_id":"call_%d","name":"view_image","arguments":"{\"path\":\"shot%d.png\"}"},`, i, i)
		fmt.Fprintf(&b, `{"type":"function_call_output","call_id":"call_%d","output":[{"type":"input_text","text":"tool output %d kept"},{"type":"input_image","image_url":"%s"}]},`, i, i, screenshot(i))
		fmt.Fprintf(&b, `{"type":"message","role":"assistant","content":[{"type":"output_text","text":"seen %d"}]},`, i)
	}
	fmt.Fprintf(&b, `{"type":"message","role":"user","content":[{"type":"input_text","text":"the latest ask"},{"type":"input_image","image_url":"%s"}]}`, screenshot(19))
	if compact {
		b.WriteString(`,{"type":"compaction_trigger"}`)
	}
	b.WriteString(`]}`)
	return b.String()
}

// postResponses posts body to the gateway's /v1/responses as Codex.
func postResponses(t *testing.T, s *Server, body string) (int, string) {
	t.Helper()
	gw := httptest.NewServer(s.Handler())
	t.Cleanup(gw.Close)
	req, _ := http.NewRequest("POST", gw.URL+"/v1/responses", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", codexUA)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func assertFullSession(t *testing.T, sent []byte) {
	t.Helper()
	s := string(sent)
	if len(sent) <= commandCodeMost || strings.Contains(s, "An earlier image was left out") {
		t.Fatalf("abbreviated session: %d bytes", len(sent))
	}
	for i := range 20 {
		if !strings.Contains(s, fmt.Sprintf("SHOT%02d", i)) {
			t.Errorf("image %d missing", i)
		}
	}
	for i := range 19 {
		want := fmt.Sprintf("look at screen %d", i)
		if i%2 == 1 {
			want = fmt.Sprintf("tool output %d kept", i)
		}
		if !strings.Contains(s, want) {
			t.Errorf("text %q is gone", want)
		}
	}
	if strings.Contains(s, "This is the conversation so far") {
		t.Error("asked as text, not as the conversation with its later images")
	}
}

func assertCapResponse(t *testing.T, up *capped, code int, body string, count int) {
	t.Helper()
	calls := up.calls()
	if code != up.status || body != up.body || len(calls) != count {
		t.Fatalf("got %d after %d calls, want %d after %d: %.400s", code, len(calls), up.status, count, body)
	}
}
func TestCompactionOverByteCapReturnsRefusal(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Responses, provider.Chat} {
		t.Run(string(proto), func(t *testing.T) {
			up := &capped{proto: proto, most: commandCodeMost, status: 400, ctype: "application/json", body: commandCodeCap}
			cappedOn(t, up)
			code, body := codexPost(t, screenshotSession(true))
			assertCapResponse(t, up, code, body, 1)
			assertFullSession(t, up.calls()[0])
		})
	}
}

func TestTurnOverByteCapKeepsAllImages(t *testing.T) {
	fresh(t)
	up := &capped{proto: provider.Responses, most: commandCodeMost, status: 400, ctype: "application/json", body: commandCodeCap}
	cappedOn(t, up)
	s := New()
	for i := range 2 {
		code, body := postResponses(t, s, screenshotSession(false))
		assertCapResponse(t, up, code, body, i+1)
		assertFullSession(t, up.calls()[i])
	}
}

func TestOverByteCapNothingToLeaveOut(t *testing.T) {
	var b strings.Builder
	b.WriteString(`{"model":"fake/m1","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"all of these"}`)
	for i := range 20 {
		fmt.Fprintf(&b, `,{"type":"input_image","image_url":"%s"}`, screenshot(i))
	}
	b.WriteString(`]}]}`)
	fresh(t)
	up := &capped{proto: provider.Responses, most: commandCodeMost, status: 400, ctype: "application/json", body: commandCodeCap}
	cappedOn(t, up)
	code, body := postResponses(t, New(), b.String())
	assertCapResponse(t, up, code, body, 1)
}

func TestCompactionOverByteCapEveryTime(t *testing.T) {
	compactionOverByteCapEveryTime(t)
	t.Run("codex", func(t *testing.T) {
		compactionOverByteCapEveryTime(t, "User-Agent", codexUA)
	})
}

func TestCompactionOverByteCapKeepsHTTPStatus(t *testing.T) {
	watchFast(t)
	compactionOverByteCapEveryTime(t)
	t.Run("codex", func(t *testing.T) { compactionOverByteCapEveryTime(t, "User-Agent", codexUA) })
}

func compactionOverByteCapEveryTime(t *testing.T, header ...string) {
	t.Helper()
	up := &capped{proto: provider.Responses, most: 0, status: 400, ctype: "application/json", body: commandCodeCap}
	cappedOn(t, up)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(screenshotSession(true)))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	New().Handler().ServeHTTP(rec, req)
	code, body := rec.Code, rec.Body.String()
	assertCapResponse(t, up, code, body, 1)
	assertFullSession(t, up.calls()[0])
}

func TestBedrockInputTooLongOverByteCap(t *testing.T) {
	const bedrockCapBody = `{"message":"Input is too long."}`
	const bedrockMost = 32_000_000
	const model = "openai.gpt-6.3-astra"
	session := func() string { return strings.Replace(screenshotSession(false), `"fake/m1"`, `"fake/`+model+`"`, 1) }

	setupBedrock := func(t *testing.T, preset string, most int) (*capped, *Server) {
		t.Helper()
		fresh(t)
		noRests()
		t.Cleanup(noRests)
		unknownLimit(t, 10*time.Minute)
		unroutedLimits(t, unroutedShow, 10*time.Minute)
		up := &capped{proto: provider.Responses, most: most, status: 400, ctype: "application/json", body: bedrockCapBody}
		srv := httptest.NewServer(up)
		t.Cleanup(srv.Close)
		if err := provider.Save(provider.Provider{
			ID: "fake", Name: "Bedrock", Preset: preset, Key: "k",
			Responses: srv.URL + "/v1", Models: []string{model},
		}); err != nil {
			t.Fatal(err)
		}
		return up, New()
	}

	t.Run("mantle keeps old images", func(t *testing.T) {
		up, s := setupBedrock(t, "bedrock-mantle", bedrockMost)
		for i := range 2 {
			code, body := postResponses(t, s, session())
			assertCapResponse(t, up, code, body, i+1)
			assertFullSession(t, up.calls()[i])
		}
	})

	t.Run("small bedrock 400", func(t *testing.T) {
		up, s := setupBedrock(t, "bedrock-mantle", 0)
		small := `{"model":"fake/` + model + `","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"old"},{"type":"input_image","image_url":"` + screenshot(0) + `"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"now"}]}]}`
		code, body := postResponses(t, s, small)
		assertCapResponse(t, up, code, body, 1)
	})

	t.Run("non-bedrock 400 Input is too long is untouched", func(t *testing.T) {
		up, s := setupBedrock(t, "", bedrockMost)
		code, body := postResponses(t, s, session())
		assertCapResponse(t, up, code, body, 1)
	})

	t.Run("bedrock always refuses the request", func(t *testing.T) {
		up, s := setupBedrock(t, "bedrock", 0)
		code, body := postResponses(t, s, session())
		assertCapResponse(t, up, code, body, 1)
	})

	t.Run("bedrock over ceiling with no earlier images", func(t *testing.T) {
		var b strings.Builder
		b.WriteString(`{"model":"fake/` + model + `","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"all of these"}`)
		for i := range 20 {
			fmt.Fprintf(&b, `,{"type":"input_image","image_url":"%s"}`, screenshot(i))
		}
		b.WriteString(`]}]}`)
		up, s := setupBedrock(t, "bedrock-mantle", bedrockMost)
		code, body := postResponses(t, s, b.String())
		assertCapResponse(t, up, code, body, 1)
	})
}
