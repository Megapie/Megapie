package gateway

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/tidwall/gjson"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func TestCodexBackendKeepsMultiAgentVersions(t *testing.T) {
	setup(t, provider.Chat, &fake{t: t})
	chatgpt(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("ETag", `W/"up"`)
		w.Write([]byte(`{"models":[{"slug":"gpt-6","multi_agent_version":"v2","multi_agent_reasoning_effort":"high","priority":1},{"slug":"gpt-5.5","priority":2},{"slug":"gpt-5","multi_agent_version":"v1","priority":3}]}`))
	})
	writeAt(t, settings.Path(), `{"codexAgentsV1":true}`)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("GET", CodexPath+"/models?client_version=0.169.0", nil)
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != 200 {
		t.Fatalf("%d %.240s", rec.Code, rec.Body.String())
	}
	for slug, want := range map[string]string{"gpt-6": "v2", "gpt-5.5": "", "gpt-5": "v1"} {
		m := gjson.GetBytes(rec.Body.Bytes(), `models.#(slug=="`+slug+`")`)
		if got := m.Get("multi_agent_version"); !m.Exists() || got.String() != want || got.Exists() != (want != "") {
			t.Errorf("%s multi_agent_version = %s, want %q", slug, got.Raw, want)
		}
	}
	if got := gjson.GetBytes(rec.Body.Bytes(), `models.#(slug=="gpt-6").multi_agent_reasoning_effort`); got.String() != "high" {
		t.Errorf("upstream subagent effort changed: %s", got.Raw)
	}
	h := http.Header{"X-Models-Etag": {`W/"up"`}}
	var clients Agents
	clients.modelsEtag(t.Context(), h)
	if got, tag := h.Get("X-Models-Etag"), rec.Header().Get("ETag"); tag == "" || got != tag {
		t.Errorf("X-Models-Etag %q, list %q", got, tag)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(settings.Path()), "codex-agent-versions.json")); !os.IsNotExist(err) {
		t.Errorf("unexpected saved model versions: %v", err)
	}
}

func TestCodexNativeSubagentUsesRequestedModel(t *testing.T) {
	up := codexSubagentSetup(t)
	writeAt(t, settings.Path(), `{"codexSubagentModel":"codex/gpt-6-astra"}`)
	provider.Changed()
	server := New()
	if rec := codexAsks(server, "gpt-5.5", "collab_spawn", sealedTaskFernet); rec.Code != 200 || !strings.Contains(rec.Body.String(), "on it") {
		t.Fatalf("native subagent: %d %.240s", rec.Code, rec.Body.String())
	}
	if got := up.asked(); !slices.Equal(got, []string{"gpt-5.5"}) {
		t.Errorf("ChatGPT received %v", got)
	}
	if r := lastRoute(server); r.Model != "codex/gpt-5.5" || r.Subagent != nil || r.Kind != "collab_spawn" {
		t.Errorf("route %q %q %+v", r.Model, r.Kind, r.Subagent)
	}
}

func TestCodexRelaySubagentUsesRequestedModel(t *testing.T) {
	f := &fake{t: t, reply: responsesSSE("ok")}
	up := setup(t, provider.Responses, f)
	if err := provider.Save(provider.Provider{ID: "fake", Name: "Fake", Key: "k", Models: []string{"m1", "m2"}, CodexAsSent: true, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	writeAt(t, settings.Path(), `{"codexSubagentModel":"fake/m2"}`)
	provider.Changed()
	status, body := postWith(t, "/v1/responses", `{"model":"fake/m1","input":"go on","stream":true,"reasoning":{"effort":"high"}}`, map[string]string{"User-Agent": "codex_cli_rs/0.169.0", "x-openai-subagent": "collab_spawn", "x-codex-parent-thread-id": "lead"})
	if status != 200 || !strings.Contains(body, "response.completed") {
		t.Fatalf("relay subagent: %d %.240s", status, body)
	}
	if got := gjson.GetBytes(f.got, "reasoning.effort").String(); got != "high" {
		t.Errorf("relay got effort %q", got)
	}
	if got := modelOf(f.got); got != "m1" || f.calls != 1 {
		t.Errorf("relay got %d calls for %s", f.calls, got)
	}
}

func TestCodexResumedSubagentUsesRequestedModel(t *testing.T) {
	up := codexSubagentSetup(t)
	s := New()
	for i, model := range []string{"gpt-6-astra", "gpt-5.5", "gpt-5.5"} {
		if i == 2 {
			s = New()
		}
		if rec := codexWorkerAsks(s, model); rec.Code != 200 {
			t.Fatalf("%s: %d %.240s", model, rec.Code, rec.Body.String())
		}
	}
	if got := up.asked(); !slices.Equal(got, []string{"gpt-6-astra", "gpt-5.5", "gpt-5.5"}) {
		t.Errorf("models across resume and restart: %v", got)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(settings.Path()), "codex-subagents.json")); !os.IsNotExist(err) {
		t.Errorf("unexpected saved subagent history: %v", err)
	}
}

func codexWorkerAsks(s *Server, model string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	body := `{"model":"` + model + `","stream":true,"input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"go on"}]}]}`
	req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer chatgpt-token")
	req.Header.Set("chatgpt-account-id", "acct-1")
	req.Header.Set("User-Agent", "codex_cli_rs/0.162.1 (Mac OS 26.2.0; arm64)")
	req.Header.Set("session_id", "root-1")
	req.Header.Set("x-openai-subagent", "collab_spawn")
	req.Header.Set("x-codex-parent-thread-id", "root-1")
	req.Header.Set("x-codex-turn-metadata", `{"session_id":"root-1","thread_id":"worker","parent_thread_id":"root-1"}`)
	s.Handler().ServeHTTP(rec, req)
	return rec
}
