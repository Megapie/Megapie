package gateway

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// mediaVendors serves the providers x and y, each with one chat model and
// one model of every media kind on keys of its own, and says which of them
// was asked, one letter a request. With oneProvider the two are the keys of
// one provider, x.
func mediaVendors(t *testing.T, oneProvider bool) (*Server, func() string) {
	t.Helper()
	fresh(t)
	var mu sync.Mutex
	var asked strings.Builder
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		path := r.URL.Path
		if r.Method != http.MethodPost {
			w.WriteHeader(404)
			return
		}
		mu.Lock()
		asked.WriteString(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer key-"))
		mu.Unlock()
		switch path {
		case "/v1/embeddings":
			io.WriteString(w, `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,-0.2]}],"usage":{"prompt_tokens":5,"total_tokens":5}}`)
		case "/v1/rerank":
			io.WriteString(w, `{"results":[{"index":0,"relevance_score":0.9}]}`)
		case "/v1/audio/speech":
			w.Header().Set("Content-Type", "audio/mpeg")
			w.Write([]byte("ID3\x04\x00 fake mp3"))
		case "/v1/audio/transcriptions":
			io.WriteString(w, `{"text":"Hello","usage":{"type":"duration","seconds":90}}`)
		case "/v1/videos":
			io.WriteString(w, `{"id":"v1","object":"video","status":"queued","progress":0,"model":"vid-1","seconds":"4"}`)
		case "/v1/images/generations":
			io.WriteString(w, `{"created":1,"data":[{"b64_json":"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="}]}`)
		case "/v1/chat/completions":
			io.WriteString(w, `{"id":"c","object":"chat.completion","model":"chat","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":4000,"completion_tokens":10,"total_tokens":4010}}`)
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(up.Close)
	ps := []provider.Provider{
		{ID: "x", Name: "X", Chat: up.URL + "/v1", Key: "key-x", Models: []string{"chat"}},
		{ID: "y", Name: "Y", Chat: up.URL + "/v1", Key: "key-y", Models: []string{"chat"}},
	}
	if oneProvider {
		ps = ps[:1]
		ps[0].Keys = []provider.KeyAccount{{Key: "key-y"}}
	}
	for _, p := range ps {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(p.ID, up.URL+"/v1", []catalog.Model{{ID: "chat"},
			{ID: "embed-1", Serves: catalog.ServesEmbedding}, {ID: "rerank-1", Serves: catalog.ServesRerank},
			{ID: "tts-1", Serves: catalog.ServesSpeech}, {ID: "whisper-1", Serves: catalog.ServesTranscription},
			{ID: "vid-1", Films: true}, {ID: "gpt-image-1", Draws: true}}); err != nil {
			t.Fatal(err)
		}
	}
	return New(), func() string {
		mu.Lock()
		defer mu.Unlock()
		s := asked.String()
		asked.Reset()
		return s
	}
}

var mediaKindModels = []string{"embed-1", "rerank-1", "tts-1", "whisper-1", "vid-1", "gpt-image-1"}

// mediaChats numbers the chats askMedia sends.
var mediaChats atomic.Int64

// askMedia asks at for one answer of the API model is of.
func askMedia(t *testing.T, s *Server, model, at string) {
	t.Helper()
	code, raw := 0, ""
	switch model {
	case "embed-1":
		code, raw = postRetrieval(t, s, "/v1/embeddings", `{"model":"`+at+`","input":"hi"}`)
	case "rerank-1":
		code, raw = postRetrieval(t, s, "/v1/rerank", `{"model":"`+at+`","query":"q","documents":["a"]}`)
	case "tts-1":
		var b []byte
		code, _, b = postSpeech(t, s, "/v1/audio/speech", `{"model":"`+at+`","input":"hello","voice":"alloy"}`)
		raw = string(b)
	case "whisper-1":
		body, ctype := audioFormBody(t, "model", at)
		code, _, raw = postAudio(t, s, "/v1/audio/transcriptions", ctype, body)
	case "vid-1":
		var b []byte
		code, _, b = asKey(t, s.Handler(), "", "POST", "/v1/videos", `{"model":"`+at+`","prompt":"a cat"}`)
		raw = string(b)
	case "gpt-image-1":
		code, _, raw = postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+at+`","prompt":"a cat"}`)
	case "chat":
		// words of its own each time: the same again are the same
		// conversation, which stays where its prompt is cached (affine)
		code, raw = postAs(t, s, "", fmt.Sprintf(`{"model":%q,"messages":[{"role":"user","content":"hi %d"}]}`, at, mediaChats.Add(1)))
	}
	if code != 200 {
		t.Fatalf("%s: %d %s", model, code, raw)
	}
}

func TestSimpleGroupMediaRouting(t *testing.T) {
	for _, m := range mediaKindModels {
		for _, c := range []struct{ routing, want string }{
			{provider.Rotate, "xyxyxyxyxy"},
			{provider.Ordered, "xxxxxxxxxx"},
		} {
			t.Run(m+"/group/"+c.routing, func(t *testing.T) {
				s, asked := mediaVendors(t, false)
				on := true
				if err := provider.ConfigureGroup(provider.AutoGroupID(m), []string{"x/" + m, "y/" + m}, &c.routing, &on); err != nil {
					t.Fatal(err)
				}
				for range 10 {
					askMedia(t, s, m, "auto/"+m)
				}
				if got := asked(); got != c.want {
					t.Errorf("asked %s, want %s", got, c.want)
				}
			})
			t.Run(m+"/keys/"+c.routing, func(t *testing.T) {
				s, asked := mediaVendors(t, true)
				if err := provider.SetRouting("x", c.routing); err != nil {
					t.Fatal(err)
				}
				for range 10 {
					askMedia(t, s, m, "x/"+m)
				}
				if got := asked(); got != c.want {
					t.Errorf("asked %s, want %s", got, c.want)
				}
			})
		}
	}
}
