package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexPathCappedLeavingModelReturnsCap(t *testing.T) {
	codexSignedIn(t)
	b := newResetBackend(t)
	if err := provider.SetAccountCap("codex", "me@example.com", 80); err != nil {
		t.Fatal(err)
	}
	capUsage(t, map[string]float64{"me@example.com": 85})
	meta := `{"session_id":"th1","thread_id":"th1","turn_id":"tu1","request_kind":"compaction","compaction":{"trigger":"auto","reason":"model_downshift","implementation":"responses_compaction_v2","phase":"pre_turn","strategy":"memento"}}`
	cm, _ := json.Marshal(map[string]string{"x-codex-turn-metadata": meta})
	body := `{"model":"gpt-5.5","stream":true,"prompt_cache_key":"th1","client_metadata":` + string(cm) + `,"input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"build the parser"}]},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"the parser is built"}]},` +
		`{"type":"compaction_trigger"}]}`
	s := New()
	h := s.Handler()
	// the next turns ask it again: each is answered (no guard holds it)
	for i := range 4 {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest("POST", CodexPath+"/responses", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer chatgpt-token")
		req.Header.Set("chatgpt-account-id", "acct-1")
		req.Header.Set(turnMetadataHeader, meta)
		h.ServeHTTP(rec, req)
		if rec.Code != 429 || !strings.Contains(rec.Body.String(), "usage cap reached") || strings.Contains(rec.Body.String(), "encrypted_content") {
			t.Fatalf("try %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if tried, _ := b.seen(); tried != "" {
		t.Fatalf("the account held at its cap was asked: %v", tried)
	}
	// the held account's refusal is on the Routing page, with why
	s.trace.mu.Lock()
	defer s.trace.mu.Unlock()
	n := 0
	for _, r := range s.trace.routes {
		if r.Done && r.Status == 429 && r.Error != "" {
			n++
		}
	}
	if n != 4 {
		var got []string
		for _, r := range s.trace.routes {
			j, _ := json.Marshal(map[string]any{"model": r.Model, "kind": r.Kind, "done": r.Done, "status": r.Status, "error": r.Error})
			got = append(got, string(j))
		}
		t.Fatalf("%d refused rows on the Routing page, want 4: %v", n, got)
	}
}

// A request serve answers itself before routing it (an unknown model, a
// switched-off one, an account held at its cap...) has its row on the
// Routing page, as in the usage log, with the status and why. Before, it
// was in the usage log alone.
func TestTurnedAwayRequestHasARoute(t *testing.T) {
	s := New()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/chat/completions", strings.NewReader(`{"model":"nobody-serves-this","messages":[{"role":"user","content":"hi"}]}`))
	s.Handler().ServeHTTP(rec, req)
	if rec.Code < 400 {
		t.Fatalf("an unknown model answered %d %s", rec.Code, rec.Body.String())
	}
	s.trace.mu.Lock()
	defer s.trace.mu.Unlock()
	for _, r := range s.trace.routes {
		if r.Model == "nobody-serves-this" && r.Done && r.Status == rec.Code && r.Error != "" {
			return
		}
	}
	var got []string
	for _, r := range s.trace.routes {
		got = append(got, r.Model)
	}
	t.Fatalf("no finished row for the refused request (%d): %v", rec.Code, got)
}
