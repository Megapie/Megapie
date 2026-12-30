package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestAgentModelsExplainMissingProviders(t *testing.T) {
	sandboxHome(t)
	for _, p := range []provider.Provider{
		{ID: "off", Name: "Relay A", Off: true, Unlisted: true, Models: []string{"m1"}},
		{ID: "usage", Name: "Relay B", NoModels: true},
		{ID: "active", Name: "Relay C", Models: []string{"m1", "m2"}},
	} {
		p.Chat, p.Key = "http://127.0.0.1:1/v1", "test"
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	mux := http.NewServeMux()
	agentModelsAPI(mux)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, httptest.NewRequest("GET", "/api/agent-models/codex", nil))
	var got struct {
		DisabledRules *int
		Left          []struct {
			ID, Name, Reason string
			Models           []string
		}
		Models []agentModelJSON
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.DisabledRules != nil || len(got.Left) != 2 || got.Left[0].ID != "off" || got.Left[0].Reason != "off" ||
		got.Left[1].Name != "Relay B" || got.Left[1].Reason != "usage" || len(got.Left[0].Models)+len(got.Left[1].Models) != 0 {
		t.Fatalf("left out: %+v, disabled rules: %v", got.Left, got.DisabledRules)
	}
	var direct []string
	for _, m := range got.Models {
		if strings.HasPrefix(m.ID, "active/") || strings.HasPrefix(m.ID, "off/") || strings.HasPrefix(m.ID, "usage/") {
			direct = append(direct, m.ID)
		}
	}
	if !slices.Equal(direct, []string{"active/m1", "active/m2"}) {
		t.Fatalf("models offered by the three providers: %v", direct)
	}
}
