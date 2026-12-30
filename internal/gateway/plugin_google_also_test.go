package gateway

import (
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/tidwall/gjson"
)

func TestPluginGeminiOnEitherDeclaredAPI(t *testing.T) {
	t.Setenv("FAKE_GOOGLE_ALSO", "1")
	t.Setenv("FAKE_RESPONSES", "1")
	var mu sync.Mutex
	var paths, bodies []string
	upstream := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return
		}
		mu.Lock()
		paths = append(paths, r.URL.Path)
		bodies = append(bodies, string(raw))
		mu.Unlock()
		if strings.HasSuffix(r.URL.Path, "/responses") {
			(&alsoUp{}).ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: "+`{"candidates":[{"content":{"role":"model","parts":[{"text":"ok"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":3,"candidatesTokenCount":1}}`+"\n\n")
	})
	pid := besideFake(t, "googlealso", upstream)
	s := New()
	ask := func(t *testing.T, model, method, level string) (string, string) {
		t.Helper()
		url := "/v1beta/models/" + pid + "/" + model + ":" + method
		body := `{"contents":[{"role":"user","parts":[{"text":"hello"}]}]`
		if level != "" {
			body += `,"generationConfig":{"thinkingConfig":{"thinkingLevel":"` + level + `"}}`
		}
		code, out := postTo(t, s, url, body+"}")
		if code != 200 || !strings.Contains(out, "ok") {
			t.Fatalf("%d %.200s", code, out)
		}
		mu.Lock()
		defer mu.Unlock()
		if len(paths) != 1 {
			t.Fatalf("asked %v, want one request", paths)
		}
		path, body := paths[0], bodies[0]
		paths, bodies = nil, nil
		return path, body
	}
	google := func(t *testing.T, model, method, level string) gjson.Result {
		t.Helper()
		path, body := ask(t, model, method, level)
		if !strings.HasSuffix(path, "/models/"+model+":streamGenerateContent") {
			t.Fatalf("Google API requested, got %s", path)
		}
		if got := gjson.Get(body, "contents.0.parts.0.text").String(); got != "hello" {
			t.Errorf("contents: %q", got)
		}
		return gjson.Get(body, "generationConfig.thinkingConfig")
	}
	for _, model := range []string{"vendor-first", "vendor-second"} {
		for _, level := range []string{"", "MINIMAL", "LOW", "MEDIUM", "HIGH", "XHIGH"} {
			t.Run(model+"/"+level, func(t *testing.T) {
				tc := google(t, model, "streamGenerateContent?alt=sse", level)
				if !strings.EqualFold(tc.Get("thinkingLevel").String(), level) || tc.Get("thinkingBudget").Exists() {
					t.Errorf("requested level %q, upstream got %s", level, tc.Raw)
				}
			})
		}
	}
	t.Run("unary", func(t *testing.T) {
		tc := google(t, "vendor-second", "generateContent", "LOW")
		if !strings.EqualFold(tc.Get("thinkingLevel").String(), "low") {
			t.Errorf("level lost: %s", tc.Raw)
		}
	})
	for _, model := range []string{"vendor-budget", "gemini-2.5-flash"} {
		t.Run(model, func(t *testing.T) {
			tc := google(t, model, "streamGenerateContent?alt=sse", "LOW")
			if tc.Get("thinkingBudget").Int() != 4096 || tc.Get("thinkingLevel").Exists() {
				t.Errorf("budget lost: %s", tc.Raw)
			}
		})
	}
	t.Run("undeclared", func(t *testing.T) {
		if path, _ := ask(t, "fake-resp", "streamGenerateContent?alt=sse", ""); !strings.HasSuffix(path, "/responses") {
			t.Errorf("Responses-only model reached %s", path)
		}
	})
}
