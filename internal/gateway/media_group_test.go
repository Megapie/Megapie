package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// busyVendor answers every request 429, out of quota, and counts them.
func busyVendor(t *testing.T) (string, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var asked []string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.Method+" "+r.URL.Path)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"quota exceeded"}}`)
	}))
	t.Cleanup(up.Close)
	return up.URL, func() []string { mu.Lock(); defer mu.Unlock(); return append([]string(nil), asked...) }
}

// Chat picks do not disqualify an advertised media model from its own
// ordered group (#3911).
func TestMediaGroupOfProvidersWithChatPicks(t *testing.T) {
	fresh(t)
	busy, busyAsked := busyVendor(t)
	l, sp, sc := &library{}, &speaker{more: make(chan struct{})}, &scribe{}
	lib, voice, ears := httptest.NewServer(l), httptest.NewServer(sp), httptest.NewServer(sc)
	t.Cleanup(lib.Close)
	t.Cleanup(voice.Close)
	t.Cleanup(ears.Close)
	models := []catalog.Model{
		{ID: "chat-model"}, {ID: "chat-model-old"},
		{ID: "embed-1", Serves: catalog.ServesEmbedding},
		{ID: "rerank-1", Serves: catalog.ServesRerank},
		{ID: "tts-1", Serves: catalog.ServesSpeech},
		{ID: "whisper-1", Serves: catalog.ServesTranscription},
	}
	for _, p := range []provider.Provider{
		{ID: "busy", Name: "Busy", Chat: busy + "/v1", Key: "k", Models: []string{"chat-model"}},
		{ID: "lib", Name: "Lib", Chat: lib.URL + "/v1", Key: "key", Models: []string{"chat-model"}},
		{ID: "voice", Name: "Voice", Chat: voice.URL + "/v1", Key: "key", Models: []string{"chat-model"}},
		{ID: "ears", Name: "Ears", Chat: ears.URL + "/v1", Key: "key", Models: []string{"chat-model"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(p.ID, p.Chat, models); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "embed-1", "busy/embed-1", "lib/embed-1")
	orderedTestGroup(t, "rerank-1", "busy/rerank-1", "lib/rerank-1")
	orderedTestGroup(t, "tts-1", "busy/tts-1", "voice/tts-1")
	orderedTestGroup(t, "whisper-1", "busy/whisper-1", "ears/whisper-1")
	s := New()
	const exceeded = `{"error":{"message":"quota exceeded"}}`
	if code, raw := postRetrieval(t, s, "/v1/embeddings", `{"model":"group/auto-embed-1","input":"hi"}`); code != 429 || string(raw) != exceeded {
		t.Fatalf("media limit: %d %s", code, raw)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Status != 429 || r.Tries[0].Rest != nil {
		t.Fatalf("media request: %+v", r.Tries)
	}
	orderedTestGroup(t, "embed-1", "lib/embed-1", "busy/embed-1")
	if code, raw := postRetrieval(t, s, "/v1/embeddings", `{"model":"group/auto-embed-1","input":"hi"}`); code != 200 || !strings.Contains(raw, `"embedding":[0.1,-0.2]`) {
		t.Fatalf("embeddings: %d %s", code, raw)
	}
	if sent := l.got("/v1/embeddings"); len(sent) != 1 || !strings.Contains(sent[0], `"model":"embed-1"`) {
		t.Fatalf("lib was sent %v", sent)
	}
	if code, raw := postRetrieval(t, s, "/v1/rerank", `{"model":"group/auto-rerank-1","query":"q","documents":["a","b"]}`); code != 429 || string(raw) != exceeded {
		t.Fatalf("media limit: %d %s", code, raw)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Status != 429 || r.Tries[0].Rest != nil {
		t.Fatalf("media request: %+v", r.Tries)
	}
	orderedTestGroup(t, "rerank-1", "lib/rerank-1", "busy/rerank-1")
	if code, raw := postRetrieval(t, s, "/v1/rerank", `{"model":"group/auto-rerank-1","query":"q","documents":["a","b"]}`); code != 200 || !strings.Contains(raw, `"relevance_score":0.9`) {
		t.Fatalf("rerank: %d %s", code, raw)
	}
	if code, _, raw := postSpeech(t, s, "/v1/audio/speech", `{"model":"group/auto-tts-1","input":"hello","voice":"alloy"}`); code != 429 || string(raw) != exceeded {
		t.Fatalf("media limit: %d %s", code, raw)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Status != 429 || r.Tries[0].Rest != nil {
		t.Fatalf("media request: %+v", r.Tries)
	}
	orderedTestGroup(t, "tts-1", "voice/tts-1", "busy/tts-1")
	if code, _, raw := postSpeech(t, s, "/v1/audio/speech", `{"model":"group/auto-tts-1","input":"hello","voice":"alloy"}`); code != 200 || string(raw) != string(mp3) {
		t.Fatalf("speech: %d %.200s", code, raw)
	}
	body, ctype := audioFormBody(t, "model", "group/auto-whisper-1")
	if code, _, raw := postAudio(t, s, "/v1/audio/transcriptions", ctype, body); code != 429 || string(raw) != exceeded {
		t.Fatalf("media limit: %d %s", code, raw)
	}
	if r := lastRoute(s); len(r.Tries) != 1 || r.Tries[0].Status != 429 || r.Tries[0].Rest != nil {
		t.Fatalf("media request: %+v", r.Tries)
	}
	orderedTestGroup(t, "whisper-1", "ears/whisper-1", "busy/whisper-1")
	if code, _, raw := postAudio(t, s, "/v1/audio/transcriptions", ctype, body); code != 200 || !strings.Contains(raw, "Hello from the MegaPie.") {
		t.Fatalf("transcription: %d %s", code, raw)
	}
	want := []string{"POST /v1/embeddings", "POST /v1/rerank", "POST /v1/audio/speech", "POST /v1/audio/transcriptions"}
	if got := busyAsked(); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("the busy member was asked %v, want %v", got, want)
	}
	if code, raw := postRetrieval(t, s, "/v1/embeddings", `{"model":"group/auto-chat-model-old","input":"hi"}`); code != 404 || len(l.got("/v1/embeddings")) != 1 {
		t.Fatalf("a group of a chat model the user unticked was asked: %d %s", code, raw)
	}
}

func TestVideoGroupOfProvidersWithChatPicks(t *testing.T) {
	fresh(t)
	a, b := newOpenAIVideos(t), newOpenAIVideos(t)
	a.lacks = "sk-a"
	saveFetched(t, provider.Provider{ID: "a", Name: "A", Chat: a.URL + "/v1", Key: "sk-a", Models: []string{"gpt-5.5"}})
	saveFetched(t, provider.Provider{ID: "b", Name: "B", Chat: b.URL + "/v1", Key: "sk-b", Models: []string{"gpt-5.5"}})
	orderedTestGroup(t, "vid-1", "a/vid-1", "b/vid-1")
	code, obj, raw := asKey(t, New().Handler(), "", "POST", "/v1/videos", `{"model":"group/auto-vid-1","prompt":"a cat on a fence"}`)
	if code != 404 || string(raw) != `{"error":{"message":"Model \"vid-1\" is not supported by any configured account in this group","type":"invalid_request_error"}}` || len(b.videos()) != 0 || strings.Join(a.videos(), ",") != "POST /v1/videos sk-a" {
		t.Fatalf("video: %d %s first %v other %v", code, raw, a.videos(), b.videos())
	}
	orderedTestGroup(t, "vid-1", "b/vid-1", "a/vid-1")
	code, obj, raw = asKey(t, New().Handler(), "", "POST", "/v1/videos", `{"model":"group/auto-vid-1","prompt":"a cat on a fence"}`)
	if code != 200 || obj["model"] != "b/vid-1" {
		t.Fatalf("video: %d %s", code, raw)
	}
	if got := strings.Join(a.log(), ","); !strings.Contains(got, "POST /v1/videos sk-a") {
		t.Fatalf("the first member was never asked: %v", a.log())
	}
}

func TestVideoGroupRejectsChatMembers(t *testing.T) {
	fresh(t)
	a, b := newOpenAIVideos(t), newOpenAIVideos(t)
	saveFetched(t, provider.Provider{ID: "a", Name: "A", Chat: a.URL + "/v1", Key: "sk-a", Models: []string{"gpt-5.5"}})
	saveFetched(t, provider.Provider{ID: "b", Name: "B", Chat: b.URL + "/v1", Key: "sk-b", Models: []string{"gpt-5.5"}})
	orderedTestGroup(t, "vid-1", "a/vid-1")
	mixed := []string{"b/gpt-5.5", "a/vid-1"}
	if err := provider.ConfigureGroup(provider.AutoGroupID("vid-1"), mixed, nil, nil); err == nil || !strings.Contains(err.Error(), "invalid group member") {
		t.Fatalf("adding a chat model to a video group: %v", err)
	}
	code, obj, raw := asKey(t, New().Handler(), "", "POST", "/v1/videos", `{"model":"group/auto-vid-1","prompt":"a cat on a fence"}`)
	if code != 200 || obj["model"] != "a/vid-1" {
		t.Fatalf("video: %d %s", code, raw)
	}
	if got := b.videos(); len(got) != 0 {
		t.Fatalf("the chat provider received a video request: %v", got)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.bodies) != 1 || !strings.Contains(a.bodies[0], `"model":"vid-1"`) {
		t.Fatalf("video request: %v", a.bodies)
	}
}

func TestBareEmbeddingKeepsEnabledGroupOrder(t *testing.T) {
	fresh(t)
	busy, log := busyVendor(t)
	lib := httptest.NewServer(&library{})
	t.Cleanup(lib.Close)
	for _, p := range []provider.Provider{
		{ID: "busy", Name: "Busy", Chat: busy + "/v1", Key: "key", Models: []string{"chat-model"}},
		{ID: "lib", Name: "Lib", Chat: lib.URL + "/v1", Key: "key", Models: []string{"chat-model"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(p.ID, p.Chat, []catalog.Model{{ID: "chat-model"}, {ID: "embed-1", Serves: catalog.ServesEmbedding}}); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "embed-1", "lib/embed-1", "busy/embed-1")
	s := New()
	code, body := postRetrieval(t, s, "/v1/embeddings", `{"model":"embed-1","input":"hi"}`)
	if code != 200 || !strings.Contains(body, "embedding") || len(log()) != 0 {
		t.Fatalf("enabled group goes to lib only: %d %.200s busy=%v", code, body, log())
	}
}

func TestMediaOversizeErrorKeepsStatusAndHeaders(t *testing.T) {
	fresh(t)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.Header().Set("Retry-After", "450")
		w.Header().Set("X-Request-Id", "oversize")
		w.WriteHeader(429)
		io.WriteString(w, strings.Repeat("x", (16<<20)+1))
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Chat: up.URL + "/v1", Key: "key", Models: []string{"embed-1"}}); err != nil {
		t.Fatal(err)
	}
	s := New()
	rec := keysCall(s.Handler(), "POST", "/v1/embeddings", fromHere, "", `{"model":"relay/embed-1","input":"hi"}`)
	if rec.Code != 429 || rec.Header().Get("Retry-After") != "450" || rec.Header().Get("X-Request-Id") != "oversize" || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), "upstream error body exceeds") || len(lastRoute(s).Tries) != 1 {
		t.Fatalf("got %d %.200s %#v", rec.Code, rec.Body.String(), rec.Header())
	}
}
