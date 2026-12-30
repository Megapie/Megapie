package gateway

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// A resolution tier goes to each vendor in its own field (skingstyle48487
// on X: a 4K asked through the image MCP came back at 2K).
func TestTierReachesEachProtocol(t *testing.T) {
	t.Run("gemini", func(t *testing.T) {
		c := imageConfigOf("gemini-3-pro-image-preview", "16:9", "4K")
		if c["imageSize"] != "4K" || c["aspectRatio"] != "16:9" {
			t.Fatalf("imageConfig %v", c)
		}
		// a model that draws at 1K alone is asked the ratio only
		if c := imageConfigOf("gemini-2.5-flash-image", "16:9", "4K"); c["imageSize"] != "" {
			t.Fatalf("2.x imageConfig %v", c)
		}
	})
	t.Run("chat", func(t *testing.T) {
		c := chatImageConfig("google/gemini-3-pro-image-preview", drawing{Size: "16:9", Tier: "4K"})
		if c["image_size"] != "4K" || c["aspect_ratio"] != "16:9" {
			t.Fatalf("image_config %v", c)
		}
		// a pixel size over 1K asked in chat is its tier, not dropped
		if c := chatImageConfig("gemini-3-pro-image-preview", drawing{Size: "2048x2048"}); c["image_size"] != "2K" || c["aspect_ratio"] != "1:1" {
			t.Fatalf("pixels' image_config %v", c)
		}
		if c := chatImageConfig("some-painter", drawing{Tier: "4K"}); c != nil {
			t.Fatalf("a model not Gemini's is sent %v", c)
		}
	})
	t.Run("openrouter", func(t *testing.T) {
		req := openRouterImagesReq("google/gemini-3-pro-image-preview", drawing{Prompt: "p", N: 1, Size: "16:9", Tier: "4K"})
		if req["resolution"] != "4K" || req["aspect_ratio"] != "16:9" || req["size"] != nil {
			t.Fatalf("sent %v", req)
		}
		// a tier as size goes as resolution, not as size
		d := drawing{Prompt: "p", N: 1, Size: "2k"}
		d.settleTier("")
		if req := openRouterImagesReq("google/gemini-3-pro-image-preview", d); req["resolution"] != "2K" || req["size"] != nil {
			t.Fatalf("tier as size: sent %v", req)
		}
	})
	t.Run("grok", func(t *testing.T) {
		if req := grokImagesReq("grok-imagine-image", drawing{Tier: "4K", Size: "16:9"}); req["resolution"] != "2k" || req["aspect_ratio"] != "16:9" {
			t.Fatalf("4K: sent %v", req)
		}
		if req := grokImagesReq("grok-imagine-image", drawing{Tier: "1K"}); req["resolution"] != "1k" {
			t.Fatalf("1K: sent %v", req)
		}
	})
	t.Run("ark", func(t *testing.T) {
		for _, c := range []struct{ model, size, tier, want string }{
			{"doubao-seedream-4-5-251128", "", "4K", "4K"},
			{"doubao-seedream-4-5-251128", "16:9", "4K", "5504x3040"},
			{"doubao-seedream-4-5-251128", "", "1K", "2K"}, // 4.5 draws at 2K at the least
			{"doubao-seedream-4-0-250828", "", "1K", "1K"},
			{"doubao-seedream-4-0-250828", "9:16", "1K", "720x1280"},
			{"doubao-seedream-5-0-pro-260628", "", "4K", "2K"}, // 5.0 pro's largest
			{"doubao-seedream-5-0-pro-260628", "16:9", "1K", "1424x800"},
			{"doubao-seedream-5-0-lite-20260812", "", "4K", "4K"},
			{"doubao-seedream-4-5-251128", "1536x1024", "", "1536x1024"},
		} {
			b, err := arkBody(c.model, drawing{Prompt: "p", N: 1, Size: c.size, Tier: c.tier})
			if err != nil {
				t.Fatal(err)
			}
			var m map[string]any
			json.Unmarshal(b, &m)
			if m["size"] != c.want {
				t.Errorf("%s %q at %s: size %v, want %s", c.model, c.size, c.tier, m["size"], c.want)
			}
		}
	})
	t.Run("minimax", func(t *testing.T) {
		b, _, err := minimaxH3Body("MiniMax-H3-Image", drawing{Prompt: "p", N: 1, Size: "16:9", Tier: "2K"})
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		json.Unmarshal(b, &m)
		if m["area"] != "2K" || m["aspect_ratio"] != "16:9" || m["size"] != nil {
			t.Fatalf("sent %v", m)
		}
	})
	t.Run("images API", func(t *testing.T) {
		p := provider.Provider{ID: "relay", Chat: "http://relay.test/v1"}
		for _, c := range []struct{ model, size, tier, want string }{
			{"gpt-image-2", "16:9", "4K", "3840x2160"},
			{"gpt-image-2", "", "4K", "2880x2880"}, // within 8,294,400 pixels
			{"gpt-image-2.5", "9:16", "2K", "1152x2048"},
			{"gpt-image-2", "21:9", "1K", "1248x544"}, // at least 655,360 pixels
			{"gpt-image-1", "16:9", "4K", "16:9"},     // its own sizes: the ratio as asked
			{"gpt-image-1.5", "4K", "4K", ""},
			{"dall-e-3", "", "2K", ""},
			{"painter", "3:2", "2K", "2048x1360"},
			{"painter", "1024x1024", "", "1024x1024"},
			{"doubao-seedream-4-5-251128", "", "4K", "4K"},
		} {
			if got := imagesAPISize(p, c.model, drawing{Size: c.size, Tier: c.tier}); got != c.want {
				t.Errorf("%s %q at %s: size %q, want %q", c.model, c.size, c.tier, got, c.want)
			}
		}
	})
}

// A tier is read from resolution, or from a tier given as size; a
// WIDTHxHEIGHT size is the size, and an unknown resolution is refused.
func TestSettleTier(t *testing.T) {
	for _, c := range []struct{ size, resolution, want string }{
		{"", "4k", "4K"},
		{"16:9", "2K", "2K"},
		{"4K", "", "4K"},
		{"4K", "auto", ""},
		{"1024x1024", "4K", ""},
		{"", "", ""},
	} {
		d := drawing{Size: c.size}
		if err := d.settleTier(c.resolution); err != nil || d.Tier != c.want {
			t.Errorf("size %q resolution %q: tier %q (%v), want %q", c.size, c.resolution, d.Tier, err, c.want)
		}
	}
	d := drawing{}
	if err := d.settleTier("8K"); err == nil {
		t.Fatal("8K taken")
	}
}

func TestImageTierPrecedence(t *testing.T) {
	s, e := tierEaseled(t, 0)
	for i, c := range []struct {
		fields string
		want   any
	}{
		{`"resolution":"auto"`, nil},
		{`"size":"auto"`, "auto"},
		{`"size":"4K"`, "2880x2880"},
		{`"size":"16:9","resolution":"2K"`, "2048x1152"},
		{`"size":"1024x1024","resolution":"4K"`, "1024x1024"},
	} {
		body := `{"model":"relay/gpt-image-2","prompt":"a MegaPie",` + c.fields + `}`
		code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", body)
		sent := e.sent()
		if code != 200 || len(sent) != i+1 {
			t.Fatalf("%s: %d %s, provider received %v", c.fields, code, raw, sent)
		}
		if sent[i]["size"] != c.want || sent[i]["resolution"] != nil {
			t.Errorf("%s: provider received %v, want size %v", c.fields, sent[i], c.want)
		}
	}
}

// pngOf is a real PNG of w by h.
func pngOf(w, h int) []byte {
	var b bytes.Buffer
	png.Encode(&b, image.NewGray(image.Rect(0, 0, w, h)))
	return b.Bytes()
}

type tierEasel struct {
	mu         sync.Mutex
	bodies     []map[string]any
	rejectSize int
}

func (e *tierEasel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var m map[string]any
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	e.mu.Lock()
	e.bodies = append(e.bodies, m)
	e.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if e.rejectSize != 0 && m["size"] != nil {
		w.WriteHeader(e.rejectSize)
		io.WriteString(w, `{"error":{"message":"Invalid size"}}`)
		return
	}
	io.WriteString(w, `{"created":1,"data":[{"b64_json":"`+base64.StdEncoding.EncodeToString(pngBytes)+`"}]}`)
}

func (e *tierEasel) sent() []map[string]any {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]map[string]any(nil), e.bodies...)
}

func tierEaseled(t *testing.T, rejectSize int) (*Server, *tierEasel) {
	t.Helper()
	fresh(t)
	e := &tierEasel{rejectSize: rejectSize}
	up := httptest.NewServer(e)
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Chat: up.URL + "/v1", Key: "key", Models: []string{"gpt-image-2", "gpt-image-1"}}); err != nil {
		t.Fatal(err)
	}
	return New(), e
}

func TestImagesAPIResolution(t *testing.T) {
	s, e := tierEaseled(t, 0)
	if code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"relay/gpt-image-2","prompt":"a MegaPie","size":"16:9","resolution":"4K"}`); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if m := e.sent()[0]; m["size"] != "3840x2160" || m["resolution"] != nil {
		t.Fatalf("gpt-image-2 was sent %v", m)
	}
	if code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"relay/gpt-image-1","prompt":"a MegaPie","size":"4K"}`); code != 200 {
		t.Fatalf("%d %s", code, raw)
	}
	if m := e.sent()[1]; m["size"] != nil {
		t.Fatalf("gpt-image-1 was sent %v", m)
	}

	if code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", `{"model":"relay/gpt-image-2","prompt":"a MegaPie","resolution":"8K"}`); code != 400 || !strings.Contains(raw, "1K, 2K or 4K") || len(e.sent()) != 2 {
		t.Fatalf("8K: %d %s", code, raw)
	}
}

func TestImageResolutionRefusal(t *testing.T) {
	for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			s, e := tierEaseled(t, status)
			for i, c := range []struct{ fields, size string }{
				{`"resolution":"4K"`, "2880x2880"},
				{`"size":"4K"`, "2880x2880"},
				{`"size":"1536x1024"`, "1536x1024"},
			} {
				body := `{"model":"relay/gpt-image-2","prompt":"a MegaPie",` + c.fields + `}`
				code, _, raw := postImages(t, s, "/v1/images/generations", "application/json", body)
				sent := e.sent()
				if code != status || !strings.Contains(raw, "Invalid size") || len(sent) != i+1 || sent[i]["size"] != c.size {
					t.Fatalf("%s: %d %s, provider received %v", c.fields, code, raw, sent)
				}
			}
		})
	}
}
