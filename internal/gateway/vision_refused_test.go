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

func TestRefusedImageReturnsTheErrorOnEachTurn(t *testing.T) {
	for _, asked := range []string{"pa/DeepSeek-V4.1-Flash", "auto/DeepSeek-V4.1-Flash"} {
		for _, tc := range imageTurns(asked) {
			t.Run(asked+tc.path, func(t *testing.T) {
				s, pa, pb, eye := sameModelTwice(t)
				if strings.HasPrefix(asked, "auto/") {
					orderedTestGroup(t, "DeepSeek-V4.1-Flash", "pa/DeepSeek-V4.1-Flash", "pb/DeepSeek-V4.1-Flash")
				}
				for turn := range 2 {
					rec := httptest.NewRecorder()
					s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", tc.path, strings.NewReader(tc.body)))
					if rec.Code != 400 || !strings.Contains(rec.Body.String(), "unknown variant") {
						t.Fatalf("turn %d: %d %s", turn, rec.Code, rec.Body.String())
					}
				}
				got := pa.sent()
				if len(got) != 2 || len(pb.sent()) != 0 {
					t.Fatalf("a=%d b=%d", len(got), len(pb.sent()))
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
