package gateway

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

// Codex, switched off a model magpie no longer serves, compacts the thread
// on the old model first (model_downshift): that compaction is magpie's own
// local summary, never the turn's 404, so the thread goes on on the model
// it was switched to.
func TestCodexLeavingGoneGroupCompactsLocally(t *testing.T) {
	fresh(t)
	serveOn(t, "a", "ka", []string{"gpt-5.6-sol"}, &keyed{})
	meta := `{"session_id":"th1","thread_id":"th1","turn_id":"tu1","request_kind":"compaction","compaction":{"trigger":"auto","reason":"model_downshift","implementation":"responses_compaction_v2","phase":"pre_turn","strategy":"memento"}}`
	cm, _ := json.Marshal(map[string]string{"x-codex-turn-metadata": meta})
	body := `{"model":"group/auto-gpt-6-1-sol","stream":true,"prompt_cache_key":"th1","client_metadata":` + string(cm) + `,"input":[` +
		`{"type":"message","role":"user","content":[{"type":"input_text","text":"build the parser"}]},` +
		`{"type":"message","role":"assistant","content":[{"type":"output_text","text":"the parser is built"}]},` +
		`{"type":"compaction_trigger"}]}`
	rec := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/v1/responses", strings.NewReader(body))
	req.Header.Set(turnMetadataHeader, meta)
	New().Handler().ServeHTTP(rec, req)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), "response.completed") {
		t.Fatalf("compaction on a gone group: %d %s", rec.Code, rec.Body.String())
	}
}
