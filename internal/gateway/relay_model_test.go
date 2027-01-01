package gateway

import (
	"bytes"
	"crypto/sha256"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestRelayLongModelWithoutCopyingPrompt(t *testing.T) {
	for _, tc := range []struct {
		proto                             provider.Protocol
		path, alias, before, after, reply string
	}{
		{provider.Chat, "/v1/chat/completions", "fake/m1", `{"model" : "fake/m1", "messages":[{"role":"user","content":"`, `"}]}`,
			`{"id":"c","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}]}`},
		{provider.Responses, "/v1/responses", "group/auto-m1", `{"metadata":{"model":"keep"},"input":"`, `", "model":"group/auto-m1"}`,
			`{"id":"r","object":"response","status":"completed","output":[{"type":"message","role":"assistant","content":[{"type":"output_text","text":"ok"}]}]}`},
	} {
		t.Run(string(tc.proto), func(t *testing.T) {
			fresh(t)
			body := []byte(tc.before + strings.Repeat("a", 2<<20) + tc.after)
			original := sha256.Sum256(body)
			want := bytes.Replace(body, []byte(tc.alias), []byte(`vendor/m1\"beta`), 1)
			expected := sha256.Sum256(want)
			up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				h := sha256.New()
				n, err := io.Copy(h, r.Body)
				if err != nil || n != int64(len(want)) || r.ContentLength != n || !bytes.Equal(h.Sum(nil), expected[:]) {
					t.Errorf("upstream received %d bytes (Content-Length %d), want only the model replaced: %v", n, r.ContentLength, err)
				}
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, tc.reply)
			}))
			defer up.Close()
			p := provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1"}, Chat: up.URL + "/v1", Responses: up.URL + "/v1"}
			if err := provider.Save(p); err != nil {
				t.Fatal(err)
			}
			nameUpstream(t, "fake/m1", `vendor/m1"beta`)
			s := New()
			holdBody(t.Context(), body)
			relay := func() {
				req := httptest.NewRequestWithContext(t.Context(), "POST", tc.path, bytes.NewReader(body))
				rec := httptest.NewRecorder()
				status, msg := s.passthrough(rec, req, p, tc.proto, "m1", body, &Usage{})
				if rec.Code != http.StatusOK || status != http.StatusOK || !strings.Contains(rec.Body.String(), `"ok"`) {
					t.Fatalf("relay returned %d %q %s", status, msg, rec.Body)
				}
			}
			relay()
			if n := allocBytes(relay); n >= uint64(len(body)) {
				t.Errorf("substituting the model in %d bytes allocated %d bytes", len(body), n)
			}
			if sha256.Sum256(body) != original {
				t.Error("relay modified the client's request")
			}
		})
	}
}
