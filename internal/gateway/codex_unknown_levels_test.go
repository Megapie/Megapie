package gateway

import (
	"encoding/json"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestCodexPickedEffortReachesUnknownModel(t *testing.T) {
	f := &fake{t: t, reply: sse(
		`data: {"id":"c1","model":"model-test","choices":[{"delta":{"role":"assistant","content":"hi"}}]}`,
		`data: {"id":"c1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)}
	up := setup(t, provider.Chat, f)
	if err := provider.Save(provider.Provider{ID: "xjai", Name: "XJAI", Key: "k", Chat: up.URL + "/v1", Models: []string{"model-test"}}); err != nil {
		t.Fatal(err)
	}
	e, ok := provider.EntryOf("xjai/model-test")
	if !ok {
		t.Fatal("xjai/model-test not listed")
	}
	if len(e.Efforts) != 0 {
		t.Fatalf("advertised %v for an unknown model", e.Efforts)
	}
	levels := []string{"low", "medium", "high"}
	for _, effort := range levels {
		code, body := post(t, "/v1/responses", `{"model":"xjai/model-test","stream":true,"input":"hi","reasoning":{"effort":"`+effort+`","summary":"auto"}}`)
		if code != 200 {
			t.Fatalf("%s: status %d: %s", effort, code, body)
		}
		var got struct {
			Effort string `json:"reasoning_effort"`
		}
		json.Unmarshal(f.got, &got)
		if got.Effort != effort {
			t.Errorf("Codex picked %s; the vendor was sent %s", effort, f.got)
		}
	}
}
