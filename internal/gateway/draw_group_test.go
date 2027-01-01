package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestImageGroupReturnsFirstMemberError(t *testing.T) {
	s, e := easeled(t)
	var mu sync.Mutex
	var asked []string
	status, said := 502, `{"error":{"message":"upstream error: bad gateway for `+echoedMediaKey+`","type":"upstream_error"}}`
	broke := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.Path)
		code, body := status, said
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		io.WriteString(w, body)
	}))
	t.Cleanup(broke.Close)
	if err := provider.Save(provider.Provider{ID: "flare-a", Name: "Flare A", Chat: broke.URL + "/v1", Key: echoedMediaKey, Models: []string{"gpt-image-2.5-flare"}}); err != nil {
		t.Fatal(err)
	}
	art, _ := provider.Find("art")
	art.Models = append(art.Models, "gpt-image-2.5-flare")
	if err := provider.Save(*art); err != nil {
		t.Fatal(err)
	}
	orderedTestGroup(t, "gpt-image-2.5-flare", "flare-a/gpt-image-2.5-flare", "art/gpt-image-2.5-flare")
	ref := provider.GroupPrefix + provider.AutoGroupID("gpt-image-2.5-flare")

	code, a, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+ref+`","prompt":"a MegaPie","size":"1024x1024"}`)
	if code != 502 || !strings.Contains(raw, "bad gateway") || strings.Contains(raw, echoedMediaKey) || len(e.got("/v1/images/generations")) != 0 {
		t.Fatalf("upstream: %d %s", code, raw)
	}
	orderedTestGroup(t, "gpt-image-2.5-flare", "art/gpt-image-2.5-flare", "flare-a/gpt-image-2.5-flare")
	code, a, raw = postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+ref+`","prompt":"a MegaPie","size":"1024x1024"}`)
	if code != 200 || len(a.Data) != 1 || a.Model != "art/gpt-image-2.5-flare" {
		t.Fatalf("the group's second member didn't draw: %d %s", code, raw)
	}
	if sent := e.got("/v1/images/generations"); len(sent) != 1 || !strings.Contains(sent[0], `"model":"gpt-image-2.5-flare"`) {
		t.Fatalf("the second member was sent %v", sent)
	}
	mu.Lock()
	first := len(asked)
	mu.Unlock()
	if first != 1 {
		t.Fatal("the group's first member did not receive exactly one request")
	}
	if c := s.Recent()[0]; c.Provider != "art" || c.Status != 200 || c.Fallback != "" {
		t.Fatalf("call recorded as %+v", c)
	}

	// an edit to the group goes the same way
	checkMediaRequests(t, s, "generate_content", "flare-a", "art", "key")

	code, a, raw = postImages(t, s, "/v1/images/edits", "application/json", `{"model":"`+ref+`","prompt":"bluer","images":[{"image_url":"data:image/png;base64,iVBORw0KGgo="}]}`)
	if code != 200 || len(a.Data) != 1 || a.Model != "art/gpt-image-2.5-flare" {
		t.Fatalf("the group's second member didn't edit: %d %s", code, raw)
	}

	orderedTestGroup(t, "gpt-image-2.5-flare", "flare-a/gpt-image-2.5-flare", "art/gpt-image-2.5-flare")
	mu.Lock()
	status, said = 400, `{"error":{"message":"Invalid size '13x13'. Supported sizes are 1024x1024, 1024x1536, 1536x1024, and auto.","type":"invalid_request_error","param":"size","code":"invalid_value"}}`
	mu.Unlock()
	before := len(e.got("/v1/images/generations"))
	code, _, raw = postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+ref+`","prompt":"a MegaPie"}`)
	if code != 400 || !strings.Contains(raw, "Invalid size") {
		t.Fatalf("the request's own refusal: %d %s", code, raw)
	}
	if n := len(e.got("/v1/images/generations")); n != before {
		t.Fatalf("a refusal of the request was sent on to the next member (%d asks)", n-before)
	}

	orderedTestGroup(t, "gpt-image-2.5-flare", "flare-a/gpt-image-2.5-flare")
	mu.Lock()
	status, said = 503, `{"error":{"message":"no available channel"}}`
	mu.Unlock()
	if code, _, raw = postImages(t, s, "/v1/images/generations", "application/json", `{"model":"`+ref+`","prompt":"a MegaPie"}`); code != 503 || !strings.Contains(raw, "no available channel") {
		t.Fatalf("all failing: %d %s", code, raw)
	}
}

func TestVideoGroupReturnsFirstMemberError(t *testing.T) {
	fresh(t)
	var mu sync.Mutex
	var started int
	broke := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == "GET" && r.URL.Path == "/v1/models" {
			io.WriteString(w, `{"object":"list","data":[{"id":"vid-1","object":"model","kind":"video"}]}`)
			return
		}
		mu.Lock()
		started++
		mu.Unlock()
		w.WriteHeader(502)
		io.WriteString(w, `{"error":{"message":"upstream error: bad gateway for `+echoedMediaKey+`"}}`)
	}))
	t.Cleanup(broke.Close)
	saveFetched(t, provider.Provider{ID: "reel-a", Name: "Reel A", Chat: broke.URL + "/v1", Key: echoedMediaKey})
	up := newOpenAIVideos(t)
	saveFetched(t, provider.Provider{ID: "studio", Name: "Studio", Chat: up.URL + "/v1", Key: "sk-studio"})
	orderedTestGroup(t, "vid-1", "reel-a/vid-1", "studio/vid-1")
	s := New()
	h := s.Handler()
	code, obj, raw := asKey(t, h, "", "POST", "/v1/videos", `{"model":"group/auto-vid-1","prompt":"a cat on a fence","seconds":4}`)
	if code != 502 || !strings.Contains(string(raw), "bad gateway") || strings.Contains(string(raw), echoedMediaKey) || len(up.videos()) != 0 {
		t.Fatalf("video: %d %s", code, raw)
	}
	orderedTestGroup(t, "vid-1", "studio/vid-1", "reel-a/vid-1")
	code, obj, raw = asKey(t, h, "", "POST", "/v1/videos", `{"model":"group/auto-vid-1","prompt":"a cat on a fence","seconds":4}`)
	id, _ := obj["id"].(string)
	if code != 200 || !strings.HasPrefix(id, "video_studio.") || obj["model"] != "studio/vid-1" {
		t.Fatalf("the group's second member didn't start it: %d %s", code, raw)
	}
	mu.Lock()
	n := started
	mu.Unlock()
	if n != 1 {
		t.Fatalf("the first member was asked %d times", n)
	}
	if code, obj, raw = asKey(t, h, "", "GET", "/v1/videos/"+id, ""); code != 200 || obj["status"] != "in_progress" {
		t.Fatalf("poll: %d %s", code, raw)
	}
	checkMediaRequests(t, s, "generate_content", "reel-a", "studio", "sk-studio")
}
