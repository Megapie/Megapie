package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
)

// A reply given as one body, and the connection it comes on lost before all
// of it is there: half a JSON body is no answer, half an audio file is not
// the file.

// wholeReplies is one answer as each API gives it whole.
var wholeReplies = map[provider.Protocol]string{
	provider.Chat: `{"id":"c","object":"chat.completion","created":1700000000,"model":"m1","choices":[{"index":0,"message":{"role":"assistant","content":"It is forty two."},"finish_reason":"stop"}],
		"usage":{"prompt_tokens":11,"completion_tokens":5,"total_tokens":16}}`,
	provider.Anthropic: `{"id":"msg_1","type":"message","role":"assistant","model":"m1","content":[{"type":"text","text":"It is forty two."}],"stop_reason":"end_turn","stop_sequence":null,
		"usage":{"input_tokens":11,"output_tokens":5}}`,
	provider.Responses: `{"id":"resp_1","object":"response","created_at":1700000000,"status":"completed","model":"m1","output":[{"id":"msg_1","type":"message","status":"completed","role":"assistant",
		"content":[{"type":"output_text","text":"It is forty two.","annotations":[]}]}],"usage":{"input_tokens":11,"output_tokens":5,"total_tokens":16}}`,
}

// breaksAfter answers with the first n bytes of reply and then loses the
// connection; announced says it told the whole length first.
func breaksAfter(w http.ResponseWriter, ctype, reply string, n int, announced bool) {
	w.Header().Set("Content-Type", ctype)
	if announced {
		w.Header().Set("Content-Length", strconv.Itoa(len(reply)))
	}
	io.WriteString(w, reply[:n])
	w.(http.Flusher).Flush()
	panic(http.ErrAbortHandler)
}

// wholeVendor is provider "up", a vendor of proto's API whose nth answer,
// from 1, answer writes; it gives how often it was asked.
func wholeVendor(t *testing.T, proto provider.Protocol, answer func(w http.ResponseWriter, n int32)) *atomic.Int32 {
	t.Helper()
	fresh(t)
	asked := new(atomic.Int32)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		answer(w, asked.Add(1))
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "up", Name: "UP", Key: "k", Models: []string{"m1"}}
	switch proto {
	case provider.Chat:
		p.Chat = up.URL + "/v1"
	case provider.Anthropic:
		p.Anthropic = up.URL
	case provider.Responses:
		p.Responses = up.URL + "/v1"
	}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return asked
}

// clientsAskingWhole is each client that asks for one body, and the API it
// is answered from.
var clientsAskingWhole = map[string]struct {
	proto      provider.Protocol
	path, body string
}{
	"Chat":                   {provider.Chat, "/v1/chat/completions", `{"model":"up/m1","messages":[{"role":"user","content":"hi"}]}`},
	"Messages":               {provider.Anthropic, "/v1/messages", `{"model":"up/m1","max_tokens":4000,"messages":[{"role":"user","content":"hi"}]}`},
	"Responses":              {provider.Responses, "/v1/responses", `{"model":"up/m1","input":"hi"}`},
	"Ollama":                 {provider.Chat, "/api/chat", `{"model":"up/m1","stream":false,"messages":[{"role":"user","content":"hi"}]}`},
	"Messages, a Chat model": {provider.Chat, "/v1/messages", `{"model":"up/m1","max_tokens":4000,"messages":[{"role":"user","content":"hi"}]}`},
}

func TestWholeReplyCutIsNoReply(t *testing.T) {
	for name, c := range clientsAskingWhole {
		for how, announced := range map[string]bool{"its length announced": true, "chunked": false} {
			t.Run(name+", "+how, func(t *testing.T) {
				reply := wholeReplies[c.proto]
				wholeVendor(t, c.proto, func(w http.ResponseWriter, _ int32) {
					breaksAfter(w, "application/json", reply, len(reply)/2, announced)
				})
				code, body := post(t, c.path, c.body)
				if code != 502 || !strings.Contains(body, "unexpected EOF") || strings.Contains(body, "It is") {
					t.Errorf("half a reply came; the client got %d: %s", code, body)
				}
			})
		}
	}
}

func TestWholeReplyCutNeedsANewClientRequest(t *testing.T) {
	for name, c := range clientsAskingWhole {
		t.Run(name, func(t *testing.T) {
			reply := wholeReplies[c.proto]
			asked := wholeVendor(t, c.proto, func(w http.ResponseWriter, n int32) {
				if n == 1 {
					breaksAfter(w, "application/json", reply, len(reply)/2, false)
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, reply)
			})
			code, body := post(t, c.path, c.body)
			if code != 502 || !strings.Contains(body, "unexpected EOF") || strings.Contains(body, "It is") || asked.Load() != 1 {
				t.Fatalf("incomplete: %d %s (%d calls)", code, body, asked.Load())
			}
			code, body = post(t, c.path, c.body)
			if code != 200 || !strings.Contains(body, "It is forty two.") || asked.Load() != 2 {
				t.Errorf("the second ask brought the reply; asked %d times, the client got %d: %s", asked.Load(), code, body)
			}
		})
	}
}

// A body that is all there is a whole reply, whatever its connection does
// next: it is not bought again.
func TestWholeReplyInHandOutlivesItsConnection(t *testing.T) {
	for name, c := range clientsAskingWhole {
		t.Run(name, func(t *testing.T) {
			reply := wholeReplies[c.proto]
			asked := wholeVendor(t, c.proto, func(w http.ResponseWriter, _ int32) {
				breaksAfter(w, "application/json", reply, len(reply), false)
			})
			code, body := post(t, c.path, c.body)
			if code != 200 || !strings.Contains(body, "It is forty two.") || asked.Load() != 1 {
				t.Errorf("the whole reply came, then its connection went; asked %d times, the client got %d: %s", asked.Load(), code, body)
			}
		})
	}
}

// What goes to the client as it comes has said 200 by the time it is cut:
// the client's connection breaks off as the vendor's did, or it would keep
// half a file as the file. Requests shows it as cut.
func TestFileCutBreaksOffTheClient(t *testing.T) {
	was := isArk
	isArk = func(p provider.Provider) bool { return p.ID == "up" }
	t.Cleanup(func() { isArk = was })
	file := strings.Repeat("0123456789abcdef", 8<<10)
	for name, c := range map[string]struct{ path, body string }{
		"speech":                      {"/v1/audio/speech", `{"model":"up/m1","input":"Hello there.","voice":"alloy"}`},
		"the vendor's API":            {NativePath + "up/v1/files/f1/content", `{"model":"m1"}`},
		"Ark's image and video tasks": {NativePath + "up/images/generations", `{"model":"m1","prompt":"a bird"}`},
	} {
		for _, cut := range []bool{true, false} {
			t.Run(name+map[bool]string{true: ", cut", false: ", whole"}[cut], func(t *testing.T) {
				wholeVendor(t, provider.Chat, func(w http.ResponseWriter, _ int32) {
					if cut {
						breaksAfter(w, "audio/mpeg", file, len(file)/2, false)
					}
					w.Header().Set("Content-Type", "audio/mpeg")
					io.WriteString(w, file)
				})
				gw := httptest.NewServer(New().Handler())
				defer gw.Close()
				res, err := http.Post(gw.URL+c.path, "application/json", strings.NewReader(c.body))
				if err != nil {
					t.Fatal(err)
				}
				defer res.Body.Close()
				b, err := io.ReadAll(res.Body)
				if res.StatusCode != 200 || !strings.HasPrefix(file, string(b)) {
					t.Fatalf("%d, %d bytes: %.80s", res.StatusCode, len(b), b)
				}
				if cut != (err != nil) || !cut && len(b) != len(file) {
					t.Errorf("%d of %d bytes, read to %v", len(b), len(file), err)
				}
				recs := usage.Load(time.Time{})
				if len(recs) != 1 || cut != (recs[0].Error != "") {
					t.Errorf("cut %v, recorded %+v", cut, recs)
				}
			})
		}
	}
}
