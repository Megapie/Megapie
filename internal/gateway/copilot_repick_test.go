package gateway

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

// copilotFake signs a Copilot account in (its GitHub token gh) to a fake
// Copilot API served by api.
func copilotFake(t *testing.T, gh string, api http.HandlerFunc) {
	t.Helper()
	fresh(t)
	cfg := os.Getenv("XDG_CONFIG_HOME")
	os.MkdirAll(filepath.Join(cfg, "github-copilot"), 0o755)
	os.WriteFile(filepath.Join(cfg, "github-copilot", "apps.json"), mustJSON(map[string]any{
		"github.com:Iv1.x": map[string]any{"user": "student", "oauth_token": gh},
	}), 0o600)
	up := httptest.NewServer(api)
	t.Cleanup(up.Close)
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/token") {
			json.NewEncoder(w).Encode(map[string]any{"token": "sess", "expires_at": time.Now().Add(time.Hour).Unix(), "endpoints": map[string]string{"api": up.URL}})
			return
		}
		io.WriteString(w, `{"copilot_plan":"individual","access_type_sku":"free_educational_quota"}`)
	}))
	t.Cleanup(hub.Close)
	oldTok, oldUser := provider.CopilotTokenURL, provider.CopilotUserURL
	provider.CopilotTokenURL, provider.CopilotUserURL = hub.URL+"/token", hub.URL+"/user"
	t.Cleanup(func() { provider.CopilotTokenURL, provider.CopilotUserURL = oldTok, oldUser })
}

const copilotStudentModels = `{"data":[
  {"id":"gpt-5.3-codex","name":"GPT-5.3-Codex","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/responses"],"capabilities":{"type":"chat"}},
  {"id":"gpt-4.1","name":"GPT-4.1","model_picker_enabled":true,"is_chat_default":true,"policy":{"state":"enabled"},"capabilities":{"type":"chat"}}]}`

const copilotNotSupported = `{"error":{"message":"The requested model is not supported.","code":"model_not_supported","param":"model","type":"invalid_request_error"}}`

func TestCopilotAutoRefusalStaysOnThePickedAPI(t *testing.T) {
	var mu sync.Mutex
	var asked []string // "<path> <model>"
	copilotFake(t, "gho_student256repick", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, copilotStudentModels)
		case "/auto":
			w.WriteHeader(404) // Auto v2 not offered: /models/session
		case "/models/session":
			io.WriteString(w, `{"session_token":"auto-tok","selected_model":"gpt-5.3-codex","available_models":["gpt-5.3-codex","gpt-4.1"],"expires_at":`+
				mustString(time.Now().Add(time.Hour).Unix())+`}`)
		default:
			m := modelOf(b)
			asked = append(asked, r.URL.Path+" "+m)
			switch {
			case m == "gpt-5.3-codex":
				w.WriteHeader(400)
				io.WriteString(w, copilotNotSupported)
			case r.URL.Path != "/chat/completions":
				w.WriteHeader(400)
				io.WriteString(w, `{"error":{"message":"model `+m+` is not supported via Responses API.","code":"unsupported_api_for_model"}}`)
			default:
				io.WriteString(w, `{"id":"c1","model":"gpt-4.1","choices":[{"index":0,"message":{"role":"assistant","content":"hello from gpt-4.1"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":3}}`)
			}
		}
	})
	s := New()
	code, body := postAs(t, s, "", `{"model":"copilot/auto","messages":[{"role":"user","content":"Reply with the single word: ok"}]}`)
	checkReply(t, code, body, 400, "requested model is not supported")
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(asked, "|") != "/responses gpt-5.3-codex" {
		t.Fatalf("Copilot was asked %q", asked)
	}
}

// Copilot Chat 0.69 asks POST /auto, at API version 2026-08-01, with the
// turn's prompt: the model it picks, on the APIs it names, signed with its
// session; /models/session isn't asked.
func TestCopilotAutoAsksAuto(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	var auto struct {
		version, prompt string
	}
	copilotFake(t, "gho_student256v2", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, copilotStudentModels)
		case "/auto":
			var q struct {
				Prompt string `json:"prompt"`
			}
			json.Unmarshal(b, &q)
			auto.version, auto.prompt = r.Header.Get("X-GitHub-Api-Version"), q.Prompt
			io.WriteString(w, `{"session_token":"v2-tok","selected_model":{"id":"gpt-4.1-mini","supported_endpoints":["/chat/completions"],"capabilities":{"type":"chat"}},"expires_at":`+
				mustString(time.Now().Add(24*time.Hour).Unix())+`}`)
		case "/models/session":
			asked = append(asked, "/models/session")
			w.WriteHeader(500)
		default:
			asked = append(asked, r.URL.Path+" "+modelOf(b)+" "+r.Header.Get("Copilot-Session-Token"))
			io.WriteString(w, `{"id":"c1","model":"gpt-4.1-mini","choices":[{"index":0,"message":{"role":"assistant","content":"hello from auto"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":3}}`)
		}
	})
	s := New()
	code, body := postAs(t, s, "", `{"model":"copilot/auto","messages":[{"role":"system","content":"be brief"},{"role":"user","content":"Refactor this function"}]}`)
	if code != 200 || !strings.Contains(body, "hello from auto") {
		t.Fatalf("copilot/auto: %d %s", code, body)
	}
	mu.Lock()
	defer mu.Unlock()
	if auto.version != "2026-08-01" || auto.prompt != "Refactor this function" {
		t.Errorf("/auto was asked at %q with %q", auto.version, auto.prompt)
	}
	if strings.Join(asked, "|") != "/chat/completions gpt-4.1-mini v2-tok" {
		t.Fatalf("Copilot was asked %q", asked)
	}
}

func TestCopilotAutoPicksInRoute(t *testing.T) {
	var mu sync.Mutex
	var asked, tiers []string
	copilotFake(t, "gho_student256picks", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, copilotStudentModels)
		case "/auto":
			var q struct {
				Tier string `json:"tier"`
			}
			json.Unmarshal(b, &q)
			tiers = append(tiers, q.Tier)
			io.WriteString(w, `{"session_token":"v2-tok","selected_model":{"id":"gpt-5.3-codex","supported_endpoints":["/responses"]},"expires_at":`+
				mustString(time.Now().Add(24*time.Hour).Unix())+`}`)
		case "/models/session":
			asked = append(asked, "/models/session")
			io.WriteString(w, `{"session_token":"s-tok","selected_model":"gpt-5.4-mini","available_models":["gpt-5.4-mini"],"expires_at":`+
				mustString(time.Now().Add(time.Hour).Unix())+`}`)
		default:
			m := modelOf(b)
			asked = append(asked, r.URL.Path+" "+m)
			if m != "gpt-4.1" {
				w.WriteHeader(400)
				io.WriteString(w, copilotNotSupported)
				return
			}
			io.WriteString(w, `{"id":"c1","model":"gpt-4.1","choices":[{"index":0,"message":{"role":"assistant","content":"hello from gpt-4.1"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":3}}`)
		}
	})
	s := New()
	code, body := postAs(t, s, "", `{"model":"copilot/auto","messages":[{"role":"user","content":"Reply with the single word: ok"}]}`)
	checkReply(t, code, body, 400, "requested model is not supported")
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(asked, "|") != "/responses gpt-5.3-codex" {
		t.Errorf("Copilot was asked %q", asked)
	}
	if len(tiers) != 1 || tiers[0] != "balance" {
		t.Errorf("/auto was asked at the tiers %q", tiers)
	}
	tries := lastRoute(s).Tries
	if len(tries) != 1 || tries[0].Status != 400 || len(tries[0].Auto) != 1 {
		t.Fatalf("tries: %+v", tries)
	}
	p := tries[0].Auto[0]
	if p.Model != "gpt-5.3-codex" || p.Via != "/auto" || p.API != "/responses" || !strings.Contains(p.Refused, "requested model is not supported") || p.Skipped != "" {
		t.Fatalf("pick: %+v", p)
	}
}

// copilotStudentList is a Student plan's /models as Copilot lists it now
// (#256, 22:07): nothing flagged as the chat default or fallback, nothing
// billed, gpt-4.1 last and out of the picker; the plan is served gpt-4.1
// alone.
const copilotStudentList = `{"data":[
  {"id":"gpt-5.4-mini","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions","/responses"],"capabilities":{"type":"chat"}},
  {"id":"gpt-6-luna","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/responses"],"capabilities":{"type":"chat"}},
  {"id":"kimi-k3","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions"],"capabilities":{"type":"chat"}},
  {"id":"mai-code-1.1-flash","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions"],"capabilities":{"type":"chat"}},
  {"id":"gpt-5-mini","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions","/responses"],"capabilities":{"type":"chat"}},
  {"id":"claude-haiku-4.5","model_picker_enabled":true,"policy":{"state":"enabled"},"supported_endpoints":["/chat/completions"],"capabilities":{"type":"chat"}},
  {"id":"gpt-4.1","model_picker_enabled":false,"model_picker_category":"versatile","policy":{"state":"enabled"},"capabilities":{"type":"chat"}}]}`

func TestCopilotAutoRefusalDoesNotChangeModel(t *testing.T) {
	var mu sync.Mutex
	var asked []string
	copilotFake(t, "gho_student256base", func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/models":
			io.WriteString(w, copilotStudentList)
		case "/auto":
			io.WriteString(w, `{"session_token":"v2-tok","selected_model":{"id":"gpt-5.6-luna","supported_endpoints":["/responses"]},"expires_at":`+
				mustString(time.Now().Add(24*time.Hour).Unix())+`}`)
		case "/models/session":
			http.NotFound(w, r)
		default:
			m := modelOf(b)
			asked = append(asked, r.URL.Path+" "+m)
			if m != "gpt-4.1" {
				w.WriteHeader(400)
				io.WriteString(w, copilotNotSupported)
				return
			}
			io.WriteString(w, `{"id":"c1","model":"gpt-4.1","choices":[{"index":0,"message":{"role":"assistant","content":"hello from gpt-4.1"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":3}}`)
		}
	})
	s := New()
	rec := httptest.NewRecorder()
	s.Handler().ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"copilot/auto","messages":[{"role":"user","content":"Reply with the single word: ok"}]}`)))
	checkReply(t, rec.Code, rec.Body.String(), 400, "requested model is not supported")
	if got := rec.Header().Get("X-Magpie-Model"); got != "copilot/gpt-5.6-luna" {
		t.Errorf("X-Magpie-Model %q, want copilot/gpt-5.6-luna", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if strings.Join(asked, "|") != "/responses gpt-5.6-luna" {
		t.Errorf("Copilot was asked %q", asked)
	}
	var picks []provider.AutoPick
	for _, tr := range lastRoute(s).Tries {
		picks = append(picks, tr.Auto...)
	}
	if len(picks) != 1 || picks[0].Model != "gpt-5.6-luna" || picks[0].Via != "/auto" || picks[0].API != "/responses" || !picks[0].Session ||
		!strings.Contains(picks[0].Refused, "requested model is not supported") {
		t.Fatalf("the route told the picks %+v", picks)
	}
}
