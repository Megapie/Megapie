package gateway

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// codexToolAsk is Codex's image tool's call as codex-rs writes it
// (ext/image-generation's tool.rs, codex-api's ImageGenerationRequest):
// size "auto" for both generation and edits.
const codexToolAsk = `{"prompt":"a MegaPie","background":"opaque","model":"gpt-image-2","quality":"auto","size":"auto"}`

// codexToolEdit is its edit, of a 16:9 image of the conversation's, whose
// shape its size "auto" keeps.
func codexToolEdit() string {
	return `{"images":[{"image_url":"data:image/png;base64,` + base64.StdEncoding.EncodeToString(pngOf(1600, 900)) + `"}],"prompt":"a hat","background":"opaque","model":"gpt-image-2","quality":"auto","size":"auto"}`
}

func codexImageEndpoints(t *testing.T, spares ...string) (*Server, *tierEasel, *tierEasel) {
	t.Helper()
	codexSignedIn(t, spares...)
	generate, edit := &tierEasel{}, &tierEasel{}
	mux := http.NewServeMux()
	mux.Handle("POST /backend-api/codex/images/generations", generate)
	mux.Handle("POST /backend-api/codex/images/edits", edit)
	up := httptest.NewServer(mux)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
	return New(), generate, edit
}

func TestCodexImageToolKeepsRequestedSize(t *testing.T) {
	for _, c := range []struct {
		name   string
		spares []string
	}{
		{"sign-in", nil},
		{"pool", []string{"spare@example.com"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, generate, edit := codexImageEndpoints(t, c.spares...)
			for _, r := range []struct{ path, body string }{
				{"/images/generations", codexToolAsk},
				{"/images/edits", codexToolEdit()},
				{"/images/generations", strings.Replace(codexToolAsk, `"size":"auto"`, `"size":"1536x1024"`, 1)},
			} {
				if w := codexBackendCall(t, s, r.path, r.body); w.Code != 200 || !strings.Contains(w.Body.String(), `"b64_json"`) {
					t.Fatalf("%s: %d %s", r.path, w.Code, w.Body)
				}
			}
			if got := generate.sent(); len(got) != 2 || got[0]["size"] != "auto" || got[1]["size"] != "1536x1024" || got[0]["resolution"] != nil || got[1]["resolution"] != nil {
				t.Fatalf("unexpected generation requests: %v", got)
			}
			got := edit.sent()
			if len(got) != 1 {
				t.Fatalf("got %d edits, want one", len(got))
			}
			m := got[0]
			if m["size"] != "auto" || m["resolution"] != nil || m["model"] != "gpt-image-2" || m["quality"] != "auto" || m["background"] != "opaque" || m["prompt"] != "a hat" || m["images"] == nil {
				t.Fatalf("edit sent as %v", m)
			}
		})
	}
}

func TestCodexImageToolPoolUsesExplicitResolution(t *testing.T) {
	s, generate, edit := codexImageEndpoints(t, "spare@example.com")
	wide := codexToolEdit()
	for i, c := range []struct{ tier, square, landscape string }{
		{"1K", "1024x1024", "1088x608"},
		{"2K", "2048x2048", "2048x1152"},
		{"4K", "2880x2880", "3840x2160"},
	} {
		for _, call := range []struct {
			path, body, want string
			up               *tierEasel
		}{
			{"/images/generations", codexToolAsk, c.square, generate},
			{"/images/edits", wide, c.landscape, edit},
		} {
			body := strings.TrimSuffix(call.body, "}") + `,"resolution":"` + c.tier + `"}`
			w := codexBackendCall(t, s, call.path, body)
			got := call.up.sent()
			if w.Code != 200 || len(got) != i+1 {
				t.Fatalf("%s %s: %d %s, got %d requests in total", c.tier, call.path, w.Code, w.Body, len(got))
			}
			if m := got[i]; m["size"] != call.want || m["resolution"] != nil {
				t.Errorf("%s %s: size %v, resolution %v, want size %s only", c.tier, call.path, m["size"], m["resolution"], call.want)
			}
		}
	}
}

func TestImageEditResolutionUsesFirstImage(t *testing.T) {
	wide := []picture{{Mime: "image/png", Data: pngOf(1600, 900)}, {Mime: "image/png", Data: pngOf(200, 400)}}
	for _, c := range []struct {
		model  string
		images []picture
		want   string
	}{
		{"gpt-image-1", wide, ""},
		{"gpt-image-1.5", wide, ""},
		{"gpt-image-2", wide, "2048x1152"},
		{"gpt-image-2", []picture{{Mime: "image/png", Data: pngBytes}}, "2048x2048"},
	} {
		if got := imagesAPISize(provider.Provider{}, c.model, drawing{Tier: "2K", Images: c.images}); got != c.want {
			t.Errorf("%s edit size %q, want %q", c.model, got, c.want)
		}
	}
}
