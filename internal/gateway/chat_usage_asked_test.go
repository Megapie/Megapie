package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// OpenAI's Chat API counts a stream's usage only for a request that asks
// (stream_options.include_usage), in a last chunk whose choices are []. Most
// SDKs don't ask, and magpie books, bills and limits by it.

// countsWhenAsked is a Chat vendor that counts a stream only when asked, and
// answers 400 with refuses to a request that names stream_options at all
// where refuses says so. It gives back the bodies it was sent.
func countsWhenAsked(t *testing.T, refuses string) func() []string {
	t.Helper()
	fresh(t)
	var mu sync.Mutex
	var bodies []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, string(b))
		mu.Unlock()
		if refuses != "" && gjson.GetBytes(b, "stream_options").Exists() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(400)
			io.WriteString(w, refuses)
			return
		}
		counts := gjson.GetBytes(b, "stream_options.include_usage").Bool()
		said := ``
		if counts {
			said = `,"usage":null`
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, sse(`data: {"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{"role":"assistant","content":"Hello"},"finish_reason":null}]`+said+`}`,
			`data: {"id":"c","object":"chat.completion.chunk","model":"m1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]`+said+`}`))
		if counts {
			io.WriteString(w, sse(`data: {"id":"c","object":"chat.completion.chunk","model":"m1","choices":[],"usage":{"prompt_tokens":40000,"completion_tokens":10000,"total_tokens":50000}}`))
		}
		io.WriteString(w, sse(`data: [DONE]`))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"m1"}, Chat: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}
}

// chatStream asks up/m1 streamed, options its stream_options ("" for none),
// as the client agent names itself, and gives the events it was sent.
func chatStream(t *testing.T, options, agent string) []string {
	t.Helper()
	if options != "" {
		options = `"stream_options":` + options + `,`
	}
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"up/m1","stream":true,`+options+`"messages":[{"role":"user","content":"hi"}]}`))
	req.Header.Set("User-Agent", agent)
	rec := httptest.NewRecorder()
	New().Handler().ServeHTTP(rec, req)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.Contains(body, "Hello") {
		t.Fatalf("%d: %s", rec.Code, body)
	}
	var events []string
	for _, e := range strings.Split(strings.TrimSuffix(body, "\n\n"), "\n\n") {
		data, ok := strings.CutPrefix(e, "data: ")
		if !ok || strings.Contains(data, "\n") {
			t.Fatalf("not one event of one data line: %q in %q", e, body)
		}
		events = append(events, data)
	}
	if last := events[len(events)-1]; last != "[DONE]" {
		t.Fatalf("the stream ends on %q", last)
	}
	return events[:len(events)-1]
}

// usageChunks is the usage chunks among a stream's.
func usageChunks(events []string) (n int) {
	for _, e := range events {
		if gjson.Get(e, "choices.#").Int() == 0 {
			n++
		}
	}
	return n
}

// whoCounts is each way a client says whether it wants a stream's usage, and
// the usage chunks it is given: OpenAI's own rule, but for another magpie,
// which books by what it is told whether its client asked or not.
var whoCounts = []struct {
	name, options, agent string
	chunks               int
}{
	{"asks", `{"include_usage":true}`, "openai-python/2.1", 1},
	{"says nothing", ``, "openai-python/2.1", 0},
	{"asks for none", `{"include_usage":false}`, "openai-python/2.1", 0},
	{"asks for something else", `{"include_obfuscation":false}`, "openai-python/2.1", 0},
	{"another magpie", ``, "magpie/0.2", 1},
}

// Relayed: what the vendor counted is booked whoever asks, and the client is
// told as it asked.
func TestChatStreamIsCountedWhetherItsClientAsks(t *testing.T) {
	for _, c := range whoCounts {
		t.Run(c.name, func(t *testing.T) {
			sent := countsWhenAsked(t, "")
			events := chatStream(t, c.options, c.agent)
			if n := usageChunks(events); n != c.chunks {
				t.Errorf("the client is given %d usage chunk(s), want %d: %q", n, c.chunks, events)
			}
			recs := usage.Load(time.Time{})
			if len(recs) != 1 || recs[0].Input != 40000 || recs[0].Output != 10000 {
				t.Errorf("the vendor counted 40000 in and 10000 out; booked %+v", recs)
			}
			if c.name == "asks for something else" && !strings.Contains(sent()[0], `"include_obfuscation":false`) {
				t.Errorf("the client's own stream option is lost: %s", sent()[0])
			}
		})
	}
}

// Translated, from every API: the client is told as it asked too.
func TestTranslatedChatStreamTellsUsageAsAsked(t *testing.T) {
	for _, proto := range []provider.Protocol{provider.Anthropic, provider.Responses, provider.Gemini} {
		for _, c := range whoCounts {
			t.Run(string(proto)+" "+c.name, func(t *testing.T) {
				v := vendorStreams[proto]
				text := make([]string, len(v.text))
				for i, e := range v.text {
					text[i] = strings.Replace(e, "First the backup, then", "Hello", 1)
				}
				serveVendor(t, proto, joinEvents(v.start, text, v.end), nil)
				events := chatStream(t, c.options, c.agent)
				if n := usageChunks(events); n != c.chunks {
					t.Errorf("the client is given %d usage chunk(s), want %d: %q", n, c.chunks, events)
				}
				if recs := usage.Load(time.Time{}); len(recs) != 1 || recs[0].Input != 11 || recs[0].Output != 5 {
					t.Errorf("the vendor counted 11 in and 5 out; booked %+v", recs)
				}
			})
		}
	}
}

// A key held to 100,000 tokens a day, asking streams of 50,000 each and
// never for their usage, is turned away once they are spent.
func TestKeyLimitHoldsAStreamThatAsksForNoUsage(t *testing.T) {
	countsWhenAsked(t, "")
	budget.Forget()
	pinLimitClock(t)
	keys, secrets := newCaller(t, "Capped")
	setLimit(t, keys[0].ID, &access.Limit{Period: "day", Tokens: 100000})
	h := New().Handler()
	var codes []int
	for range 4 {
		r := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"up/m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`))
		r.Header.Set("Authorization", "Bearer "+secrets[0])
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		codes = append(codes, w.Code)
	}
	if codes[0] != 200 || codes[1] != 200 || codes[2] != 429 || codes[3] != 429 {
		t.Errorf("100,000 tokens a day, 50,000 a call: answered %v, want two served and then 429", codes)
	}
}

func TestChatVendorStreamOptionsErrorPasses(t *testing.T) {
	for name, refusal := range map[string]string{
		"unknown field":                 `{"error":{"message":"Unknown parameter: 'stream_options'.","type":"invalid_request_error","param":"stream_options","code":"unknown_parameter"}}`,
		"OpenAI's words, no quotes":     `{"error":{"message":"Unrecognized request argument supplied: stream_options","type":"invalid_request_error","param":null,"code":null}}`,
		"OpenAI's words, several names": `{"error":{"message":"Unrecognized request arguments supplied: foo, stream_options","type":"invalid_request_error","param":null,"code":null}}`,
	} {
		t.Run(name, func(t *testing.T) {
			sent := countsWhenAsked(t, refusal)
			h := New().Handler()
			for range 2 {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"up/m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`)))
				if w.Code != 400 || w.Body.String() != refusal {
					t.Fatalf("%d: %s", w.Code, w.Body)
				}
			}
			if n := len(sent()); n != 2 {
				t.Errorf("two requests asked the vendor %d times, want 2", n)
			}
		})
	}
}

func TestStreamOptionsErrorReachesEveryClient(t *testing.T) {
	const refusal = `{"error":{"message":"Unrecognized request argument supplied: stream_options","type":"invalid_request_error","param":null,"code":null}}`
	for _, c := range []struct{ client, path, body string }{
		{"Chat", "/v1/chat/completions", `{"model":"up/m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`},
		{"Messages", "/v1/messages", `{"model":"up/m1","stream":true,"max_tokens":100,"messages":[{"role":"user","content":"hi"}]}`},
		{"Responses", "/v1/responses", `{"model":"up/m1","stream":true,"input":"hi"}`},
		{"Gemini", "/v1beta/models/up/m1:streamGenerateContent?alt=sse", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}]}`},
		{"Chat with its own", "/v1/chat/completions", `{"model":"up/m1","stream":true,"stream_options":{"include_usage":true},"messages":[{"role":"user","content":"hi"}]}`},
	} {
		for _, pass := range []bool{false, true} {
			sent := countsWhenAsked(t, refusal)
			p, _ := provider.Find("up")
			p.PassErrors = pass
			if err := provider.Save(*p); err != nil {
				t.Fatal(err)
			}
			h := New().Handler()
			for range 2 {
				w := httptest.NewRecorder()
				h.ServeHTTP(w, httptest.NewRequest("POST", c.path, strings.NewReader(c.body)))
				if w.Code != 400 || !strings.Contains(w.Body.String(), "supplied: stream_options") || strings.HasPrefix(c.client, "Chat") && w.Body.String() != refusal {
					t.Fatalf("%s, errors passed on %v: %d %s", c.client, pass, w.Code, w.Body)
				}
			}
			if n := len(sent()); n != 2 {
				t.Errorf("%s, errors passed on %v: two requests asked the vendor %d times, want 2", c.client, pass, n)
			}
		}
	}
}
