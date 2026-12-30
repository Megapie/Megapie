package agent

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

func TestClaudeGoneTierNeverBorrowsMain(t *testing.T) {
	home := syncHome(t)
	type call struct{ path, model string }
	var mu sync.Mutex
	var calls []call
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode upstream request: %v", err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		mu.Lock()
		calls = append(calls, call{r.URL.Path, body.Model})
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/count_tokens") {
			io.WriteString(w, `{"input_tokens":7}`)
			return
		}
		io.WriteString(w, `{"id":"msg","type":"message","role":"assistant","content":[{"type":"text","text":"OK"}],"stop_reason":"end_turn","usage":{"input_tokens":1,"output_tokens":1}}`)
	}))
	t.Cleanup(upstream.Close)
	mustSave(t, provider.Provider{ID: "relay", Name: "Relay", Key: "k", Anthropic: upstream.URL, Models: []string{"main"}})
	small := provider.Provider{ID: "tier", Name: "Tier", Key: "k", Anthropic: upstream.URL, Models: []string{"tiny"}}
	path := filepath.Join(home, ".claude", "settings.json")
	handler := agentGateway().Handler()
	for _, c := range []struct{ env, asked string }{
		{"ANTHROPIC_DEFAULT_HAIKU_MODEL", "claude-haiku-4-5-20251001"},
		{"ANTHROPIC_DEFAULT_OPUS_MODEL", "claude-opus-5-5"},
		{"ANTHROPIC_DEFAULT_SONNET_MODEL", "claude-sonnet-5-5"},
		{"ANTHROPIC_DEFAULT_FABLE_MODEL", "claude-fable-5-1"},
		{"ANTHROPIC_SMALL_FAST_MODEL", "claude-haiku-4-5-20251001"},
	} {
		t.Run(c.env, func(t *testing.T) {
			cfg := `{"env":{"ANTHROPIC_BASE_URL":"` + gateway.URL() + `","ANTHROPIC_MODEL":"relay/main","` + c.env + `":"tier/tiny:low[1m]"`
			if c.env == "ANTHROPIC_DEFAULT_HAIKU_MODEL" {
				cfg += `,"ANTHROPIC_SMALL_FAST_MODEL":"relay/main"`
			}
			cfg += "}}"
			writeFile(t, path, cfg)
			check := func(available bool) {
				t.Helper()
				for _, endpoint := range []string{"/v1/messages", "/v1/messages/count_tokens"} {
					mu.Lock()
					before := len(calls)
					mu.Unlock()
					rec := httptest.NewRecorder()
					req := httptest.NewRequest("POST", endpoint, strings.NewReader(`{"model":"`+c.asked+`","max_tokens":5,"messages":[{"role":"user","content":"hi"}]}`))
					req.Header.Set("User-Agent", "claude-cli/2.1.316 (external, cli)")
					req.Header.Set("x-api-key", gateway.TokenFor("claude"))
					handler.ServeHTTP(rec, req)
					mu.Lock()
					got := append([]call(nil), calls[before:]...)
					mu.Unlock()
					if available {
						if rec.Code != http.StatusOK || len(got) != 1 || got[0] != (call{endpoint, "tiny"}) {
							t.Errorf("%s: expected tier/tiny, got %d %s, upstream %+v", endpoint, rec.Code, rec.Body, got)
						}
					} else {
						if len(got) != 0 {
							t.Errorf("%s: unavailable tier reached upstream %+v", endpoint, got)
						}
						if endpoint == "/v1/messages" {
							if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), c.asked) {
								t.Errorf("missing tier: %d %s", rec.Code, rec.Body)
							}
							continue
						}
					}
					if endpoint == "/v1/messages/count_tokens" {
						want := 0
						if available {
							want = 7
						}
						var count struct {
							Input *int `json:"input_tokens"`
						}
						if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &count) != nil || count.Input == nil || *count.Input != want {
							t.Errorf("want %d input tokens, got %d %s", want, rec.Code, rec.Body)
						}
					}
				}
			}
			mustSave(t, small)
			check(true)
			if err := provider.Delete("tier"); err != nil {
				t.Fatal(err)
			}
			check(false)
			mustSave(t, small)
			check(true)
			off := small
			off.Off = true
			mustSave(t, off)
			check(false)
			mustSave(t, small)
			check(true)
			if got := readFile(path); got != cfg {
				t.Errorf("request changed settings: %s", got)
			}
		})
	}
}
