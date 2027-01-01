package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestGeminiEmptyReplyIsAnError(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	f := &fake{t: t}
	up := httptest.NewServer(f)
	t.Cleanup(up.Close)
	saveGem(t, up.URL, "gemini-3.8-flash")

	const model = "gem/gemini-3.8-flash"
	asks := []struct{ name, path, body, ended string }{
		{"chat", "/v1/chat/completions", `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"hi"}]}`, `"finish_reason":"stop"`},
		{"anthropic", "/v1/messages", `{"model":"` + model + `","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`, `"end_turn"`},
		{"responses", "/v1/responses", `{"model":"` + model + `","stream":true,"input":"hi"}`, `response.completed`},
	}
	empties := map[string]string{
		"STOP and no parts": `data: {"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":0}}` + "\n\n",
		"only reasoning": `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Let me see.","thought":true}]}}]}` + "\n\n" +
			`data: {"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP"}]}` + "\n\n",
		"no candidate": `data: {"usageMetadata":{"promptTokenCount":0}}` + "\n\n",
	}
	for what, reply := range empties {
		f.reply = reply
		for _, a := range asks {
			f.calls = 0
			code, body := post(t, a.path, a.body)
			if (code != 200 && code != 502) || strings.Contains(body, a.ended) || !strings.Contains(body, "an empty reply") {
				t.Errorf("%s, %s: a normal end, not an error: %d %s", what, a.name, code, body)
			}
			if f.calls != 1 {
				t.Errorf("%s, %s: asked %d times, want once", what, a.name, f.calls)
			}
		}
		f.calls = 0
		code, body := post(t, "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		if code != 502 || f.calls != 1 || !strings.Contains(body, "an empty reply") {
			t.Errorf("%s, not streamed: %d %s", what, code, body)
		}
	}

	// what says something, or ended at its length, still goes as it came
	for what, reply := range map[string]string{
		"text":                    `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}]}` + "\n\n",
		"reasoning to its length": `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Let me see.","thought":true}]},"finishReason":"MAX_TOKENS"}]}` + "\n\n",
	} {
		f.reply = reply
		code, body := post(t, "/v1/chat/completions", asks[0].body)
		if code != 200 || strings.Contains(body, "an empty reply") || !strings.Contains(body, `"finish_reason"`) {
			t.Errorf("%s: %d %s", what, code, body)
		}
	}
}

func TestGeminiEmptyRepliesOnlyRetriedByClients(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, ".cache"))
	t.Setenv("XDG_DATA_HOME", filepath.Join(home, ".local", "share"))

	calls, emptyFor := 0, 0
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.ReadAll(r.Body)
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		if calls <= emptyFor {
			io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"Let me see.","thought":true}]}}]}`+"\n\n"+
				`data: {"candidates":[{"content":{"role":"model","parts":[{"text":""}]},"finishReason":"STOP"}]}`+"\n\n")
			return
		}
		io.WriteString(w, `data: {"candidates":[{"content":{"role":"model","parts":[{"text":"hello"}]},"finishReason":"STOP"}]}`+"\n\n")
	}))
	t.Cleanup(up.Close)
	saveGem(t, up.URL, "gemini-3.8-flash")

	const model = "gem/gemini-3.8-flash"
	for _, a := range []struct{ name, path, body string }{
		{"chat", "/v1/chat/completions", `{"model":"` + model + `","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"anthropic", "/v1/messages", `{"model":"` + model + `","stream":true,"max_tokens":64,"messages":[{"role":"user","content":"hi"}]}`},
	} {
		calls, emptyFor = 0, 3
		for turn := range 3 {
			code, body := post(t, a.path, a.body)
			if calls != turn+1 || (code != 200 && code != 502) || strings.Contains(body, "hello") || !strings.Contains(body, "an empty reply") {
				t.Fatalf("%s turn %d: %d calls, %d %s", a.name, turn, calls, code, body)
			}
		}
		code, body := post(t, a.path, a.body)
		if calls != 4 || code != 200 || !strings.Contains(body, "hello") || strings.Contains(body, "an empty reply") {
			t.Errorf("%s: fourth client request: %d calls, %d %s", a.name, calls, code, body)
		}
		if a.name == "anthropic" && strings.Count(body, "event: message_start") != 1 {
			t.Errorf("%s: not one message: %s", a.name, body)
		}

		calls, emptyFor = 0, 1<<20
		code, body = post(t, a.path, a.body)
		if !strings.Contains(body, "an empty reply") {
			t.Errorf("%s: a model that never answers isn't told as the error: %d %s", a.name, code, body)
		}
		if calls != 1 {
			t.Errorf("%s: a model that never answers asked %d times", a.name, calls)
		}
	}
}

func TestGeminiEmptyReplyGroupDoesNotSwitch(t *testing.T) {
	for _, stream := range []bool{true, false} {
		t.Run(map[bool]string{true: "stream", false: "nostream"}[stream], func(t *testing.T) {
			s, askedUsage := googleGroupFor(t, []string{"u1@example.com", "u2@example.com"}, "gemini-3.8-flash", func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				io.WriteString(w, sse(
					`data: {"response":{"candidates":[{"content":{"role":"model","parts":[{"text":"thinking...","thought":true}]}}]}}`,
					`data: {"response":{"candidates":[{"content":{"role":"model","parts":[]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":10,"thoughtsTokenCount":5}}}`))
			})
			reqBody := fmt.Sprintf(`{"model":"auto/gemini-3.8-flash","stream":%t,"max_tokens":100,"messages":[{"role":"user","content":"hello"}]}`, stream)
			rec := httptest.NewRecorder()
			s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(reqBody)))
			want := 502
			if stream {
				want = 200
			}
			if rec.Code != want || !strings.Contains(rec.Body.String(), "an empty reply") || strings.Contains(rec.Body.String(), "from the other") || strings.Contains(rec.Body.String(), "event: message_stop") || *askedUsage != 0 {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body.String())
			}
			r := lastRoute(s)
			if len(r.Tries) != 1 {
				t.Fatalf("expected exactly one try, got %d: %+v", len(r.Tries), r.Tries)
			}
			if r.Tries[0].ID != "gemini" {
				t.Fatalf("unexpected member %s", r.Tries[0].ID)
			}
			for i, try := range r.Tries {
				if try.Rest != nil {
					t.Fatalf("try %d unexpectedly rested: %+v", i, try)
				}
			}
			for _, user := range []string{"u1@example.com", "u2@example.com"} {
				if _, ok := restOf("gemini@" + user); ok {
					t.Fatalf("gemini@%s unexpectedly placed in rest", user)
				}
			}
		})
	}
}

// saveGem saves a Gemini API of the user's own at up, serving models.
func saveGem(t *testing.T, up string, models ...string) {
	t.Helper()
	if err := provider.Save(provider.Provider{ID: "gem", Name: "Gem", Key: "AIza-test", Gemini: up + "/v1beta", Models: models}); err != nil {
		t.Fatal(err)
	}
}
