package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestZenFreeOnGoReturnsBothRetryHeaders(t *testing.T) {
	refusal := `{"type":"error","error":{"type":"FreeUsageLimitError","message":"Free usage limit reached. Free models work in OpenCode."}}`
	for _, c := range []struct {
		name   string
		header http.Header
	}{
		{"retry-after", http.Header{"Retry-After": {"120"}}},
		{"retry-after-ms", http.Header{"Retry-After-Ms": {"90000"}}},
		{"both", http.Header{"Retry-After-Ms": {"45000"}, "Retry-After": {"600"}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			fresh(t)
			writeCatalog(t, zenFreeCatalog)
			keyWindows(t, nil)
			t.Cleanup(provider.OpenCodeGzipForTests(true))
			if err := provider.Save(provider.Provider{ID: "go", Name: "OpenCode Go", Preset: "opencode-go", Catalog: "opencode-go", Key: "sk-go-users-own",
				Chat: provider.OpenCodeGoChat, Responses: provider.OpenCodeGoChat, Anthropic: provider.OpenCodeGoAnthropic}); err != nil {
				t.Fatal(err)
			}
			var free, paid int
			s := New()
			s.client = &http.Client{Transport: countTransport(func(r *http.Request) (*http.Response, error) {
				raw, _ := io.ReadAll(r.Body)
				r.Body.Close()
				var m struct{ Model string }
				if err := json.Unmarshal(provider.OpenCodePlain(r.Header, raw), &m); err != nil || r.Header.Get("Content-Encoding") != "gzip" {
					t.Errorf("%s: Content-Encoding %q, body %.20q", r.URL.Path, r.Header.Get("Content-Encoding"), raw)
				}
				if strings.HasSuffix(m.Model, "-free") {
					free++
					if a := r.Header.Get("Authorization"); a != "Bearer sk-go-users-own" || r.URL.Path != "/inference/openai/v1/chat/completions" {
						t.Errorf("free model asked at %s with %q", r.URL.Path, a)
					}
					h := c.header.Clone()
					h.Set("Content-Type", "application/json")
					return &http.Response{StatusCode: 429, Header: h, Body: io.NopCloser(strings.NewReader(refusal))}, nil
				}
				paid++
				return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}},
					Body: io.NopCloser(strings.NewReader(streamFor(r.URL.Path, "from go")))}, nil
			})}
			for turn := 1; turn <= 2; turn++ {
				rec := askGo(s, "deepseek-v4.1-flash-free")
				if rec.Code != 429 || rec.Body.String() != refusal || free != turn {
					t.Fatalf("turn %d: %d %s, Zen asked %d times", turn, rec.Code, rec.Body, free)
				}
				for _, key := range []string{"Retry-After", "Retry-After-Ms"} {
					if got, want := rec.Header().Get(key), c.header.Get(key); got != want {
						t.Errorf("%s=%q, want %q", key, got, want)
					}
				}
				restsNobody(t, "go")
			}
			// the user's Go key still serves its paid model
			if rec := askGo(s, "glm-5.3"); rec.Code != 200 || paid != 1 {
				t.Errorf("glm-5.3: %d %s (Go asked %d times)", rec.Code, rec.Body, paid)
			}
		})
	}
}
