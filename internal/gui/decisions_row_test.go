package gui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestDecisionsRowSaved(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", os.Getenv("HOME"))
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	post := func(body string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	info := func() providerJSON {
		t.Helper()
		p, err := provider.Find("oai")
		if err != nil {
			t.Fatal(err)
		}
		return providerInfo(*p, nil)
	}
	base := `"id":"oai","name":"OpenAI Decisions API","key":"sk-o","chat":"https://api.openai.com/v1","models":["gpt-6-sol"]`
	post(`{` + base + `,"new":true}`)
	if got := info(); !slices.Equal(got.DecisionModels, []string{"gpt-6-luna"}) || !got.APIModels {
		t.Fatalf("a new key's row %v, shown %v", got.DecisionModels, got.APIModels)
	}
	post(`{` + base + `,"from":"oai","decisionIds":["gpt-6-luna-pro"],"hiddenApiModels":["gpt-6-luna"]}`)
	got := info()
	if !slices.Equal(got.DecisionModels, []string{"gpt-6-luna", "gpt-6-luna-pro"}) || !slices.Equal(got.DecisionIDs, []string{"gpt-6-luna-pro"}) || !slices.Equal(got.HiddenAPIModels, []string{"gpt-6-luna"}) {
		t.Fatalf("saved row %v, added %v, unticked %v", got.DecisionModels, got.DecisionIDs, got.HiddenAPIModels)
	}
	// a Save that leaves the row out keeps it
	post(`{` + base + `,"from":"oai"}`)
	if got := info(); !slices.Equal(got.DecisionIDs, []string{"gpt-6-luna-pro"}) {
		t.Fatalf("kept %v", got.DecisionIDs)
	}
}
