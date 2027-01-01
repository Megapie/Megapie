package gui

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/provider"
)

func TestOwnAskOmitsTemperatureOnReasoningModel(t *testing.T) {
	sandboxHome(t)
	catalog.Reset()
	t.Cleanup(catalog.Reset)
	var mu sync.Mutex
	var bodies []map[string]any
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		bodies = append(bodies, body)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if _, ok := body["temperature"]; ok {
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"Unsupported value: 'temperature' does not support 0 with this model. Only the default (1) value is supported.","type":"invalid_request_error","param":"temperature","code":"unsupported_value"}}`)
			return
		}
		io.WriteString(w, chatReply(`{"merge":[]}`, "stop"))
	}))
	t.Cleanup(up.Close)
	p := provider.Provider{ID: "rl", Name: "Relay", Chat: up.URL + "/v1", Models: []string{"gpt-6.2-sol"}, Key: "k"}
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(p.ID, p.Chat, []catalog.Model{{ID: "gpt-6.2-sol", Reasoning: true, Efforts: []string{"low", "medium", "high", "xhigh", "max"}}}); err != nil {
		t.Fatal(err)
	}
	prev := served.Swap(gateway.New())
	t.Cleanup(func() { served.Store(prev) })

	got := ownRequest(gateway.OwnSampling(t.Context()), served.Load(), "/v1/chat/completions", `{"model":"rl/gpt-6.2-sol","messages":[{"role":"user","content":"u"}],"temperature":0,"reasoning_effort":"high"}`)
	mu.Lock()
	defer mu.Unlock()
	if got.Code != 200 || !strings.Contains(got.Body.String(), "merge") || len(bodies) != 1 || bodies[0]["reasoning_effort"] != "high" {
		t.Fatalf("reply %d %s, requests %v", got.Code, got.Body, bodies)
	}
	if _, ok := bodies[0]["temperature"]; ok {
		t.Fatalf("sent own temperature: %v", bodies[0])
	}
}
