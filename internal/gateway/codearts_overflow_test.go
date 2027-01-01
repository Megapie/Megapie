package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/tidwall/gjson"
)

// codeArtsTooLong is the codearts plugin's answer to a prompt past the
// model's input (鸭神0.0 on Discord, DeepSeek Harness on
// codearts/deepseek-v4.1-flash-1017): Huawei's words as the reporter's
// agent showed them, after the provider's name, with its InferHub code.
const codeArtsTooLong = `{"error":{"message":"Bad request,Prompt length exceeds: the prompt length 1614992 must less than the maximum input length 1044480 (InferHub.ModelArts.81001.400)","type":"upstream_error","code":"InferHub.ModelArts.81001.400"}}`

// CodeArts' two ways of saying the prompt is past the model's input are an
// overflow, which the agent compacts on, and no account's fault; a length
// that isn't the prompt's is neither.
func TestCodeArtsPromptLengthIsAnOverflow(t *testing.T) {
	for _, msg := range []string{
		"CodeArts: Bad request,Prompt length exceeds: the prompt length 1614992 must less than the maximum input length 1044480 (InferHub.ModelArts.81001.400)",
		codeArtsTooLong,
		// #7495, the same 400 to Codex
		"CodeArts: input token limit is 1048576 (InferHub.ModelArts.81001.400)",
		`{"error":{"message":"input token limit is 1048576 (InferHub.ModelArts.81001.400)","type":"upstream_error","code":"InferHub.ModelArts.81001.400"}}`,
	} {
		if !tooLong(400, msg) || !overflowed(400, wordsOf([]byte(msg))) {
			t.Errorf("%q isn't taken for a conversation too long", msg)
		}
		checkErrorOutput(t, 400, []byte(msg))
		if f := failure(400, []byte(msg)); f != failOther {
			t.Errorf("%q is a %s failure", msg, f)
		}
	}
	for _, msg := range []string{
		"Bad request,the output length 70000 must less than the maximum output length 65536 (InferHub.ModelArts.81001.400)",
		"Bad request,tool name length 80 must less than the maximum length 64",
		"the prompt length 1614992 must less than the maximum input length 1044480, please wait",
		"title length 300 exceeds the maximum input length 256",
		"max_tokens: the prompt length 2000 must less than the maximum input length 1000 minus max_tokens",
		"your daily input token limit is 1000000, reached for today",
	} {
		if tooLong(400, msg) {
			t.Errorf("%q taken for a conversation too long", msg)
		}
	}
}

func TestCodeArtsPromptLengthThroughThePlugin(t *testing.T) {
	var asked atomic.Int32
	pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		asked.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, codeArtsTooLong)
	}))
	s := New()
	for _, tc := range []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"` + pid + `/fake-1","messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/chat/completions", `{"model":"` + pid + `/fake-1","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", `{"model":"` + pid + `/fake-1","max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"` + pid + `/fake-1","input":"hi"}`},
	} {
		asked.Store(0)
		status, got := sendTo(s, tc.path, tc.body)
		if status != 400 || gjson.Get(got, "error.code").String() != gjson.Get(codeArtsTooLong, "error.code").String() || gjson.Get(got, "error.message").String() != gjson.Get(codeArtsTooLong, "error.message").String() || gjson.Get(got, "error.type").String() != "upstream_error" {
			t.Errorf("%s %s: %d %s", tc.path, tc.body, status, got)
		}
		if asked.Load() != 1 {
			t.Errorf("%s: the vendor was asked %d times for a prompt it can't take", tc.path, asked.Load())
		}
	}
}

func TestCodeArtsPromptLengthBeforeStreamStart(t *testing.T) {
	for _, tc := range []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"MODEL","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/messages", `{"model":"MODEL","stream":true,"max_tokens":10,"messages":[{"role":"user","content":"hi"}]}`},
		{"/v1/responses", `{"model":"MODEL","stream":true,"input":"hi"}`},
	} {
		t.Run(tc.path, func(t *testing.T) {
			var asked atomic.Int32
			pid := besideFake(t, "fakeco", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				asked.Add(1)
				io.Copy(io.Discard, r.Body)
				time.Sleep(5 * watchEvery)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusBadRequest)
				io.WriteString(w, codeArtsTooLong)
			}))
			quietFast(t)
			gw := httptest.NewServer(New().Handler())
			t.Cleanup(gw.Close)
			resp, err := http.Post(gw.URL+tc.path, "application/json", strings.NewReader(strings.Replace(tc.body, "MODEL", pid+"/fake-1", 1)))
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			raw, err := io.ReadAll(resp.Body)
			body := string(raw)
			if err != nil || resp.StatusCode != 400 || strings.Contains(body, ": keepalive") {
				t.Fatalf("expected HTTP 400: %d %v %s", resp.StatusCode, err, body)
			}
			msg := gjson.Get(body, "error.message").String()
			code := gjson.Get(body, "error.code").String()
			if asked.Load() != 1 || msg != gjson.Get(codeArtsTooLong, "error.message").String() {
				t.Fatalf("the stream's error says %q: %s", msg, body)
			}
			if code != "InferHub.ModelArts.81001.400" {
				t.Fatalf("the stream's error is coded %q: %s", code, body)
			}
		})
	}
}
