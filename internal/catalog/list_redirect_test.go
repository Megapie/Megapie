package catalog

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestModelListRedirectKeepsCredentials(t *testing.T) {
	var reached atomic.Int32
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { reached.Add(1); w.WriteHeader(http.StatusForbidden) }))
	defer other.Close()
	first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Location", other.URL+"/secret-path?token=private")
		w.WriteHeader(http.StatusFound)
	}))
	defer first.Close()
	headers := map[string]string{"X-Team-Key": "only-for-first"}
	for name, fetch := range map[string]func() error{
		"anthropic": func() error { _, err := FetchURL(t.Context(), first.URL+"/models", "fake", true, headers); return err },
		"gemini":    func() error { _, _, err := FetchGemini(t.Context(), first.URL, "fake", headers); return err },
		"dashscope": func() error { _, err := DashScopeEmbedders(t.Context(), first.URL, "fake", headers); return err },
	} {
		t.Run(name, func(t *testing.T) {
			before := reached.Load()
			err := fetch()
			if reached.Load() != before {
				t.Error("model list request reached another origin")
			}
			if err == nil || !strings.Contains(err.Error(), other.URL) || strings.Contains(err.Error(), "private") || strings.Contains(err.Error(), "secret-path") {
				t.Errorf("expected only redirect origin in error, got %v", err)
			}
		})
	}
}
