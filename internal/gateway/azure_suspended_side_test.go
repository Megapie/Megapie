package gateway

import (
	"bytes"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

func TestAzureMediaUnauthorizedDoesNotSwitchOrProbe(t *testing.T) {
	type pathCase struct {
		name      string
		model     string
		suffix    string
		videoKind bool
		okCT      string
		okBody    string
		call      func(t *testing.T, s *Server, model string, want int)
	}
	cases := []pathCase{
		{
			name:   "embeddings",
			model:  "text-embedding-3-small",
			suffix: "/embeddings",
			okCT:   "application/json",
			okBody: `{"object":"list","data":[{"object":"embedding","index":0,"embedding":[0.1,0.2]}],"usage":{"prompt_tokens":2,"total_tokens":2}}`,
			call: func(t *testing.T, s *Server, model string, want int) {
				t.Helper()
				if code, raw := postJSON(t, s, "/v1/embeddings", `{"model":"`+model+`","input":"hi"}`); code != want {
					t.Fatalf("embeddings: %d %s", code, raw)
				}
			},
		},
		{
			name:   "speech",
			model:  "tts-1",
			suffix: "/audio/speech",
			okCT:   "audio/mpeg",
			okBody: "ID3fake-mp3-bytes",
			call: func(t *testing.T, s *Server, model string, want int) {
				t.Helper()
				if code, raw := postJSON(t, s, "/v1/audio/speech", `{"model":"`+model+`","input":"hi","voice":"alloy"}`); code != want {
					t.Fatalf("speech: %d %s", code, raw)
				}
			},
		},
		{
			name:   "transcriptions",
			model:  "whisper-1",
			suffix: "/audio/transcriptions",
			okCT:   "application/json",
			okBody: `{"text":"hello"}`,
			call: func(t *testing.T, s *Server, model string, want int) {
				t.Helper()
				var buf bytes.Buffer
				mw := multipart.NewWriter(&buf)
				if err := mw.WriteField("model", model); err != nil {
					t.Fatal(err)
				}
				fw, err := mw.CreateFormFile("file", "clip.wav")
				if err != nil {
					t.Fatal(err)
				}
				fw.Write([]byte("RIFF0000WAVEfmt "))
				mw.Close()
				req := httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", &buf)
				req.Header.Set("Content-Type", mw.FormDataContentType())
				rec := httptest.NewRecorder()
				s.Handler().ServeHTTP(rec, req)
				if rec.Code != want {
					t.Fatalf("transcriptions: %d %s", rec.Code, rec.Body.String())
				}
			},
		},
		{
			name:      "videos",
			model:     "sora-2",
			suffix:    "/videos",
			videoKind: true,
			okCT:      "application/json",
			okBody:    `{"id":"vid_123","object":"video","status":"queued"}`,
			call: func(t *testing.T, s *Server, model string, want int) {
				t.Helper()
				if code, raw := postJSON(t, s, "/v1/videos", `{"model":"`+model+`","prompt":"a MegaPie flying"}`); code != want {
					t.Fatalf("videos: %d %s", code, raw)
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			var down atomic.Bool
			var lists, azHits, bkHits atomic.Int32
			az := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				isCall := strings.HasSuffix(r.URL.Path, tc.suffix)
				if isCall {
					azHits.Add(1)
				} else {
					lists.Add(1)
				}
				switch {
				case down.Load():
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusUnauthorized)
					io.WriteString(w, azureDenied)
				case isCall:
					w.Header().Set("Content-Type", tc.okCT)
					io.WriteString(w, tc.okBody)
				default:
					w.Header().Set("Content-Type", "application/json")
					io.WriteString(w, `{"data":[{"id":"`+tc.model+`","object":"model"}]}`)
				}
			}))
			t.Cleanup(az.Close)
			bk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				if !strings.HasSuffix(r.URL.Path, tc.suffix) {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				bkHits.Add(1)
				w.Header().Set("Content-Type", tc.okCT)
				io.WriteString(w, tc.okBody)
			}))
			t.Cleanup(bk.Close)

			azP := provider.Provider{ID: "az", Name: "Azure", Preset: provider.AzurePreset, Key: "az-key", Chat: az.URL + "/openai/v1", Models: []string{tc.model}}
			bkP := provider.Provider{ID: "bk", Name: "Backup", Key: "bk-key", Chat: bk.URL + "/v1", Models: []string{tc.model}}
			for _, p := range []provider.Provider{azP, bkP} {
				if err := provider.Save(p); err != nil {
					t.Fatal(err)
				}
			}
			if tc.videoKind {
				for _, ref := range []string{"az/" + tc.model, "bk/" + tc.model} {
					if err := providertest.SetModelKind(ref, provider.KindVideo); err != nil {
						t.Fatal(err)
					}
				}
			}
			orderedTestGroup(t, tc.model, "az/"+tc.model, "bk/"+tc.model)
			s := New()
			for i, status := range []int{200, 401, 401, 200} {
				down.Store(status == 401)
				tc.call(t, s, "auto/"+tc.model, status)
				if azHits.Load() != int32(i+1) || bkHits.Load() != 0 || lists.Load() != 0 || len(restsUnder("az")) != 0 {
					t.Fatalf("request %d: az %d, backup %d, lists %d, rests %+v", i, azHits.Load(), bkHits.Load(), lists.Load(), restsUnder("az"))
				}
			}
		})
	}
}
