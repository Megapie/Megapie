package gateway

import (
	"bytes"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// m4Refusal is MiniMax-M4's answer to thinking disabled or effort none,
// as MiniMax's text generation guide gives it (Limitations: "Sending
// thinking: {"type": "disabled"} or effort: "none" returns 400"), in the
// Messages error envelope MiniMax's #1141 refusal came in.
const m4Refusal = `{"type":"error","error":{"type":"invalid_request_error","message":"model \"MiniMax-M4\" requires adaptive thinking"}}`

// restCount is how many rests the package has recorded.
func restCount() int {
	restingUntil.Lock()
	defer restingUntil.Unlock()
	return len(restingUntil.m)
}

func TestAnthropicPassthroughReturnsThinkingOffRefusal(t *testing.T) {
	for _, c := range []struct {
		name   string
		levels []string
	}{
		{"MiniMax-M4's levels", []string{"low", "medium", "high", "xhigh", "max"}},
		{"none low", []string{"medium", "high", "max"}},
		{"unknown", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			var sent []string
			f := &fake{t: t, ctype: "application/json", reply: `{"id":"msg","type":"message","content":[]}`}
			f.refuse = func(b []byte) (int, string) {
				sent = append(sent, string(b))
				if bytes.Contains(b, []byte(`"disabled"`)) {
					return 400, m4Refusal
				}
				return 0, ""
			}
			setup(t, provider.Anthropic, f)
			if c.levels != nil {
				if err := provider.SetModelEfforts("fake/m1", c.levels); err != nil {
					t.Fatal(err)
				}
			}
			s := New()
			title := `{"model":"m1","max_tokens":64,"output_config":{"effort":"high"},"messages":[{"role":"user","content":"title?"}]}`
			for turn := range 2 {
				sent = nil
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(title)))
				if rec.Code != 400 || rec.Body.String() != m4Refusal || len(sent) != 1 {
					t.Fatalf("turn %d: %d %s after %d calls", turn+1, rec.Code, rec.Body, len(sent))
				}
				last := sent[len(sent)-1]
				var v struct {
					Thinking     json.RawMessage `json:"thinking"`
					OutputConfig struct {
						Effort string `json:"effort"`
					} `json:"output_config"`
				}
				json.Unmarshal([]byte(last), &v)
				if string(v.Thinking) != `{"type":"disabled"}` || v.OutputConfig.Effort != "high" || !strings.Contains(last, `"title?"`) {
					t.Fatalf("turn %d: unexpected upstream request %s", turn+1, last)
				}
			}
			if n := restCount(); n != 0 {
				t.Errorf("%d rests after a refusal of the model's thinking off", n)
			}
		})
	}
}

func TestAnthropicPassthroughThinkingOffKeptWhereTaken(t *testing.T) {
	f := &fake{t: t, ctype: "application/json", reply: `{"id":"msg","type":"message","content":[]}`}
	f.refuse = func(b []byte) (int, string) {
		if bytes.Contains(b, []byte(`"model":"m1"`)) && bytes.Contains(b, []byte(`"disabled"`)) {
			return 400, m4Refusal
		}
		return 0, ""
	}
	up := setup(t, provider.Anthropic, f)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1", "m2"}, Anthropic: up.URL}); err != nil {
		t.Fatal(err)
	}
	s := New()
	ask := func(model string, want int) {
		t.Helper()
		f.calls = 0
		rec := httptest.NewRecorder()
		s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"`+model+`","max_tokens":64,"output_config":{"effort":"high"},"messages":[{"role":"user","content":"title?"}]}`)))
		if rec.Code != want || want == 400 && rec.Body.String() != m4Refusal {
			t.Fatalf("%s: %d %s", model, rec.Code, rec.Body)
		}
	}
	ask("m1", 400)
	if f.calls != 1 || !bytes.Contains(f.got, []byte(`"thinking":{"type":"disabled"}`)) {
		t.Fatalf("m1 asked %d times", f.calls)
	}
	for range 2 {
		ask("m2", 200)
		if f.calls != 1 || !bytes.Contains(f.got, []byte(`"thinking":{"type":"disabled"}`)) || !bytes.Contains(f.got, []byte(`"effort":"high"`)) {
			t.Fatalf("m2 after %d calls sent %s", f.calls, f.got)
		}
	}
}

func TestCantTurnOffOnEveryRoute(t *testing.T) {
	t.Run("translated to Messages", func(t *testing.T) {
		translatedThinkingOffRefused(t, `model \"MiniMax-M4\" requires adaptive thinking`)
	})
	const refusal = `{"error":{"message":"model \"MiniMax-M4\" requires adaptive thinking","type":"invalid_request_error"}}`
	// Translated, a Responses client's none goes to Chat as low where the
	// model's levels don't say it stops (effortOf), so it is never refused.
	for _, c := range []struct {
		name, path, body string
		want             string
		status           int
	}{
		{"relayed Chat", "/v1/chat/completions", `{"model":"m1","stream":true,"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"none"}`, "none", 400},
		{"translated to Chat", "/v1/responses", `{"model":"m1","stream":true,"input":"hi","reasoning":{"effort":"none"}}`, "low", 200},
	} {
		t.Run(c.name, func(t *testing.T) {
			var sent []string
			f := &fake{t: t, reply: chatHi}
			f.refuse = func(b []byte) (int, string) {
				var v struct {
					Effort string `json:"reasoning_effort"`
				}
				json.Unmarshal(b, &v)
				sent = append(sent, v.Effort)
				if v.Effort == "none" {
					return 400, refusal
				}
				return 0, ""
			}
			setup(t, provider.Chat, f)
			s := New()
			for turn := range 2 {
				sent = nil
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", c.path, strings.NewReader(c.body)))
				if rec.Code != c.status || c.status == 400 && rec.Body.String() != refusal {
					t.Fatalf("turn %d: %d %s", turn+1, rec.Code, rec.Body)
				}
				if strings.Join(sent, ",") != c.want {
					t.Errorf("turn %d: reasoning_effort sent %v, want %s", turn+1, sent, c.want)
				}
			}
			if n := restCount(); n != 0 {
				t.Errorf("%d rests", n)
			}
		})
	}
}

// A Chat model that takes reasoning off still gets none.
func TestChatReasoningOffKeptWhereTaken(t *testing.T) {
	var sent []string
	f := &fake{t: t, reply: chatHi}
	f.refuse = func(b []byte) (int, string) {
		var v struct {
			Effort string `json:"reasoning_effort"`
		}
		json.Unmarshal(b, &v)
		sent = append(sent, v.Effort)
		return 0, ""
	}
	setup(t, provider.Chat, f)
	if err := provider.SetModelEfforts("fake/m1", []string{"none", "low", "medium", "high"}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"m1","stream":true,"messages":[{"role":"user","content":"hi"}],"reasoning_effort":"none"}`)))
	if rec.Code != 200 || strings.Join(sent, ",") != "none" {
		t.Fatalf("%d, reasoning_effort sent %v", rec.Code, sent)
	}
}

func TestCantTurnOffReturnsRefusalWhereNoEffortSent(t *testing.T) {
	f := &fake{t: t, ctype: "application/json", reply: `{"id":"msg","type":"message","content":[]}`}
	f.refuse = func(b []byte) (int, string) {
		if bytes.Contains(b, []byte(`"disabled"`)) {
			return 400, m4Refusal
		}
		return 0, ""
	}
	up := setup(t, provider.Anthropic, f)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"MiniMax-M4"}, Anthropic: up.URL}); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/messages", strings.NewReader(`{"model":"MiniMax-M4","max_tokens":64,"thinking":{"type":"disabled"},"messages":[{"role":"user","content":"title?"}]}`)))
	if rec.Code != 400 || rec.Body.String() != m4Refusal || f.calls != 1 {
		t.Fatalf("%d %s after %d calls", rec.Code, rec.Body, f.calls)
	}
	if !bytes.Contains(f.got, []byte(`"thinking":{"type":"disabled"}`)) || bytes.Contains(f.got, []byte(`"output_config"`)) {
		t.Errorf("sent %s, want disabled without an effort override", f.got)
	}
}
