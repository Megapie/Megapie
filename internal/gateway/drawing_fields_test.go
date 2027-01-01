package gateway

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/tidwall/gjson"

	"github.com/yetone/magpie/internal/provider"
)

// askedUp is a vendor that counts what it is asked.
type askedUp struct{ n atomic.Int32 }

func (a *askedUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	a.n.Add(1)
	w.Header().Set("Content-Type", "application/json")
	io.WriteString(w, `{}`)
}

// An edit says where to draw with a mask, or how with a markup layer. A
// vendor with no field for one would draw the whole picture anew, and be
// paid for it: the edit is refused in words that say why, and it isn't asked.
func TestEditLayerWithNoFieldForItIsRefused(t *testing.T) {
	keyed := func(p provider.Provider) func(t *testing.T) (*Server, func() int) {
		return func(t *testing.T) (*Server, func() int) {
			fresh(t)
			a := &askedUp{}
			up := httptest.NewServer(a)
			t.Cleanup(up.Close)
			if p.Chat == "" {
				p.Chat = up.URL + "/v1"
			} else {
				t.Setenv("ALL_PROXY", up.URL) // the vendor's own host, reached at the fake
			}
			p.ID, p.Name, p.Key = "art", "Art", "k"
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			return New(), func() int { return int(a.n.Load()) }
		}
	}
	plugged := func(id string) func(t *testing.T) (*Server, func() int) {
		return func(t *testing.T) (*Server, func() int) {
			a := &askedUp{}
			if id == "grok" {
				grokSignedIn(t, a)
			} else if pid := besideFake(t, id, a); pid != id {
				t.Fatalf("the plugin is %q, not %q", pid, id)
			}
			return New(), func() int { return int(a.n.Load()) }
		}
	}
	workBuddy := func(models string) func(t *testing.T) (*Server, func() int) {
		return func(t *testing.T) (*Server, func() int) {
			st := &wbStudio{models: models, answer: func(string, map[string]any) string { return `{}` }}
			wbSignedIn(t, "workbuddy", st)
			return New(), func() int { return st.count("POST /v1/images/edits") }
		}
	}
	both := []string{"mask", "markup"}
	for _, c := range []struct {
		name, model string
		at          func(t *testing.T) (*Server, func() int)
		layers      []string
	}{
		{"on chat completions", "art/gemini-3-pro-image", keyed(provider.Provider{Models: []string{"gemini-3-pro-image"}}), both},
		{"Gemini at Google", "art/gemini-3-pro-image", keyed(provider.Provider{Models: []string{"gemini-3-pro-image"}, Chat: "http://generativelanguage.googleapis.com/v1beta/openai"}), both},
		{"Gemini on Code Assist", "google-ai-studio/gemini-3-pro-image-preview", plugged("google-ai-studio"), both},
		{"Grok", "grok/grok-imagine-image", plugged("grok"), both},
		{"Muse", "muse/muse-image-1.0", plugged("muse"), both},
		{"ModelScope", "ms/Qwen/Qwen-Image-2.1", func(t *testing.T) (*Server, func() int) {
			s, m := modelScoped(t)
			return s, func() int { m.mu.Lock(); defer m.mu.Unlock(); return len(m.bodies) }
		}, both},
		{"WorkBuddy's Hunyuan", "workbuddy/hunyuan-image-alpha", workBuddy(wbHunyuanModels), both},
		{"WorkBuddy's GPT Image", "workbuddy/gpt-image-2.5-sunburst", workBuddy(wbGPTImageModels), []string{"markup"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("FAKE_GEMINI_DRAWS", "1")
			s, asked := c.at(t)
			for _, layer := range c.layers {
				code, _, raw := postImages(t, s, "/v1/images/edits", "application/json",
					fmt.Sprintf(`{"model":%q,"prompt":"make the sky red","image":%q,%q:{"image_url":%q}}`, c.model, sourceURL(), layer, markupURL()))
				if said := gjson.Get(raw, "error.message").String(); code != 400 || !strings.Contains(said, "takes no "+layer) || asked() != 0 {
					t.Errorf("an edit with a %s: %d after %d requests to the vendor: %.300s", layer, code, asked(), raw)
				}
			}
		})
	}
}

// OpenAI's own options of a picture reach an API key's images API as the
// caller gave them, for a drawing and for an edit, from JSON or from a form.
func TestOpenAIImageOptionsReachTheVendor(t *testing.T) {
	options := map[string]string{"moderation": `"low"`, "output_compression": `50`, "style": `"natural"`, "input_fidelity": `"high"`, "frame_count": `4`, "frame_duration_ms": `120`}
	s, e := easeled(t)
	for _, path := range []string{"/v1/images/generations", "/v1/images/edits"} {
		edit := strings.HasSuffix(path, "edits")
		body := map[string]json.RawMessage{"model": json.RawMessage(`"art/gpt-image-1"`), "prompt": json.RawMessage(`"a bird"`)}
		var buf bytes.Buffer
		form := multipart.NewWriter(&buf)
		form.WriteField("model", "art/gpt-image-1")
		form.WriteField("prompt", "a bird")
		for k, v := range options {
			body[k] = json.RawMessage(v)
			form.WriteField(k, strings.Trim(v, `"`))
		}
		if edit {
			body["image"] = json.RawMessage(`"` + sourceURL() + `"`)
			f, err := form.CreateFormFile("image", "a.png")
			if err != nil {
				t.Fatal(err)
			}
			f.Write(pngBytes)
		}
		form.Close()
		asJSON, err := json.Marshal(body)
		if err != nil {
			t.Fatal(err)
		}
		for ct, body := range map[string]string{"application/json": string(asJSON), form.FormDataContentType(): buf.String()} {
			if code, _, raw := postImages(t, s, path, ct, body); code != 200 {
				t.Fatalf("%s, %.20s: %d %s", path, ct, code, raw)
			}
			sent := e.got(path)
			last := sent[len(sent)-1]
			for k, want := range options {
				got := gjson.Get(last, k).Raw
				if edit {
					part, _ := partNamed(t, e.ctOf(path), last, k)
					got, want = part, strings.Trim(want, `"`)
				}
				if got != want {
					t.Errorf("%s, %.20s: %s went as %q, want %q", path, ct, k, got, want)
				}
			}
		}
	}
}
