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

// deepseekImageRefusal is DeepSeek's own 400 for an image sent to a model
// that takes text only, as a relay serving DeepSeek-V4.1-Flash passes it on.
const deepseekImageRefusal = `{"error":{"message":"Failed to deserialize the JSON body into the target type: messages[0]: unknown variant ` + "`image_url`" + `, expected ` + "`text`" + ` at line 1 column 162","type":"invalid_request_error","param":null,"code":"invalid_request_error"}}`

// sightUp is an upstream serving one model: blind turns away every
// request carrying an image with DeepSeek's 400; otherwise it answers ok.
// What it is sent is kept.
type sightUp struct {
	mu     sync.Mutex
	blind  bool
	bodies []string
}

func (u *sightUp) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	u.mu.Lock()
	u.bodies = append(u.bodies, string(body))
	u.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	if u.blind && strings.Contains(string(body), "image_url") {
		w.WriteHeader(400)
		io.WriteString(w, deepseekImageRefusal)
		return
	}
	if strings.Contains(string(body), `"stream":true`) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `data: {"id":"x","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"}}]}`+"\n\n")
		io.WriteString(w, `data: {"id":"x","choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`+"\n\n")
		io.WriteString(w, "data: [DONE]\n\n")
		return
	}
	io.WriteString(w, `{"id":"x","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`)
}

func (u *sightUp) sent() []string {
	u.mu.Lock()
	defer u.mu.Unlock()
	return append([]string(nil), u.bodies...)
}

// PA refuses the image. Only PB is configured to take over the request.
func sameModelTwice(t *testing.T) (s *Server, pa, pb *sightUp, eye *eyeUp) {
	t.Helper()
	fresh(t)
	pa, pb, eye = &sightUp{blind: true}, &sightUp{}, &eyeUp{}
	sa, sb, se := httptest.NewServer(pa), httptest.NewServer(pb), httptest.NewServer(eye)
	t.Cleanup(sa.Close)
	t.Cleanup(sb.Close)
	t.Cleanup(se.Close)
	const m = "DeepSeek-V4.1-Flash"
	save := func(p provider.Provider, ms []catalog.Model) {
		t.Helper()
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
		if err := catalog.SaveLive(p.ID, p.Chat, ms); err != nil {
			t.Fatal(err)
		}
	}
	save(provider.Provider{ID: "pa", Name: "PA", Chat: sa.URL + "/v1", Key: "k", Models: []string{m}, Fallback: []string{"pb/" + m}},
		[]catalog.Model{{ID: m, Images: true}}) // models.dev's word, nothing of the relay's own
	save(provider.Provider{ID: "pb", Name: "PB", Chat: sb.URL + "/v1", Key: "k", Models: []string{m}},
		[]catalog.Model{{ID: m, Images: true, ImageInput: imageInputBool(true)}})
	save(provider.Provider{ID: "v", Name: "V", Chat: se.URL + "/v1", Key: "k", Models: []string{"eye"}},
		[]catalog.Model{{ID: "eye", Images: true, ImageInput: imageInputBool(true)}})
	return New(), pa, pb, eye
}

// imageTurns are a request with an image on each of the three APIs.
func imageTurns(model string) []struct{ path, body string } {
	return []struct{ path, body string }{
		{"/v1/chat/completions", `{"model":"` + model + `","messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image_url","image_url":{"url":"data:image/png;base64,aGVsbG8="}}]}]}`},
		{"/v1/responses", `{"model":"` + model + `","input":[{"role":"user","content":[{"type":"input_text","text":"read"},{"type":"input_image","image_url":"data:image/png;base64,aGVsbG8="}]}]}`},
		{"/v1/messages", `{"model":"` + model + `","max_tokens":16,"messages":[{"role":"user","content":[{"type":"text","text":"read"},{"type":"image","source":{"type":"base64","media_type":"image/png","data":"aGVsbG8="}}]}]}`},
	}
}

func TestRefusedImageGoesToOneThatSees(t *testing.T) {
	for _, asked := range []string{"pa/DeepSeek-V4.1-Flash", "group/g", "group/auto-deepseek-v4-1-flash"} {
		for _, tc := range imageTurns(asked) {
			t.Run(asked+tc.path, func(t *testing.T) {
				s, pa, pb, eye := sameModelTwice(t)
				if asked == "group/g" {
					if err := provider.SaveGroup(provider.Group{ID: "g", Name: "G", Members: []string{"pa/DeepSeek-V4.1-Flash", "pb/DeepSeek-V4.1-Flash"}, Routing: provider.Ordered}); err != nil {
						t.Fatal(err)
					}
				}
				for turn := range 2 {
					rec := httptest.NewRecorder()
					s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
					if rec.Code != 200 {
						t.Fatalf("turn %d: %d %s", turn, rec.Code, rec.Body.String())
					}
				}
				if got := pa.sent(); len(got) == 0 || !strings.Contains(got[0], "aGVsbG8=") {
					t.Fatalf("first provider got %q", got)
				}
				got := pb.sent()
				if len(got) != 2 {
					t.Fatalf("provider that sees got %d requests, want 2: %q", len(got), got)
				}
				for _, b := range got {
					if !strings.Contains(b, "aGVsbG8=") || strings.Contains(b, "HELLO") {
						t.Fatalf("original image lost: %s", b)
					}
				}
				if n := len(eye.sent("eye")); n != 0 {
					t.Fatalf("unselected provider got %d requests", n)
				}
			})
		}
	}
}

func TestImageRefused(t *testing.T) {
	yes := []string{
		deepseekImageRefusal,
		`{"error":{"message":"Failed to deserialize the JSON body into the target type: input[0].content[1]: unknown variant ` + "`input_image`" + `"}}`,
		`{"error":{"message":"Invalid content type. image_url is only supported by certain models.","type":"invalid_request_error"}}`,
		`{"error":{"message":"No endpoints found that support image input","code":404}}`,
		`{"object":"error","message":"Qwen3-32B is not a multimodal model","type":"BadRequestError"}`,
		`{"error":{"message":"This model does not support image input"}}`,
		`{"error":{"message":"Image input is not supported for this model"}}`,
		`{"error":{"message":"当前模型不支持图片输入"}}`,
		// SiliconFlow's 20041, as TeleAgent passed it on (Masiluna on Discord)
		`{"code":20041,"message":"The model is not a VLM (Vision Language Model). Please use text-only prompts.","data":null}`,
	}
	for _, b := range yes {
		if !imageRefused(400, wordsOf([]byte(b))) {
			t.Errorf("not read as an image refused: %s", b)
		}
	}
	no := []string{
		`{"error":{"message":"Failed to deserialize the JSON body into the target type: tools[0]: unknown variant ` + "`custom`" + `"}}`,
		`{"error":{"message":"You exceeded your current quota"}}`,
		`{"error":{"message":"prompt is too long"}}`,
		`{"error":{"message":"Insufficient balance"}}`,
	}
	for _, b := range no {
		if imageRefused(400, wordsOf([]byte(b))) {
			t.Errorf("read as an image refused: %s", b)
		}
	}
	if imageRefused(429, wordsOf([]byte(deepseekImageRefusal))) || imageRefused(500, wordsOf([]byte(deepseekImageRefusal))) {
		t.Error("a 429 or 500 read as an image refused")
	}
}
