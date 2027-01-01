package gateway

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

func TestTranslatedEffortNoneRefused(t *testing.T) {
	var sent []any
	f := &fake{t: t, reply: sse(
		`data: {"id":"c1","model":"m1","choices":[{"delta":{"role":"assistant","content":"<block>no"}}]}`,
		`data: {"id":"c1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)}
	f.refuse = func(b []byte) (int, string) {
		var v map[string]any
		json.Unmarshal(b, &v)
		sent = append(sent, v["reasoning_effort"])
		if e, ok := v["reasoning_effort"].(string); ok && !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, e) {
			return 400, `{"error":{"message":"Invalid option: expected one of \"low\"|\"medium\"|\"high\"|\"xhigh\"|\"max\"","type":"invalid_request_error"}}`
		}
		return 0, ""
	}
	up := setup(t, provider.Chat, f)
	if err := catalog.SaveLive("fake", up.URL+"/v1", []catalog.Model{{ID: "m1", Context: 128000, Efforts: []string{"none", "low", "high", "max"}}}); err != nil {
		t.Fatal(err)
	}
	srv := New()
	for turn := range 2 {
		want := []any{"none"}
		sent = nil
		code, body := postTo(t, srv, "/v1/messages", autoModeAsk("m1"))
		if code != 400 || !strings.Contains(body, "Invalid option") {
			t.Fatalf("turn %d: %d %s", turn+1, code, body)
		}
		if !slices.Equal(sent, want) {
			t.Errorf("turn %d: efforts sent %v, want %v", turn+1, sent, want)
		}
	}
}

func TestTranslatedEffortMinimalRefused(t *testing.T) {
	for _, tt := range []struct {
		name          string
		levels        []string
		first         string
		rejectEnabled bool
	}{
		{"minimal-high", []string{"minimal", "high"}, "minimal", false},
		{"minimal-only", []string{"minimal"}, "minimal", false},
		{"none-minimal-high", []string{"none", "minimal", "high"}, "none", false},
		{"enabled-also-refused", []string{"minimal", "high"}, "minimal", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var sent []string
			f := &fake{t: t, reply: sse(
				`data: {"id":"c1","model":"m1","choices":[{"delta":{"role":"assistant","content":"<block>no"}}]}`,
				`data: {"id":"c1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
				`data: [DONE]`)}
			f.refuse = func(b []byte) (int, string) {
				var v struct {
					Effort string `json:"reasoning_effort"`
				}
				json.Unmarshal(b, &v)
				sent = append(sent, v.Effort)
				if v.Effort == "none" || v.Effort == "minimal" || tt.rejectEnabled {
					return 400, `{"error":{"message":"Invalid option: expected one of \"low\"|\"medium\"|\"high\"|\"max\"","type":"invalid_request_error"}}`
				}
				return 0, ""
			}
			up := setup(t, provider.Chat, f)
			if err := catalog.SaveLive("fake", up.URL+"/v1", []catalog.Model{{ID: "m1", Context: 128000, Efforts: tt.levels}}); err != nil {
				t.Fatal(err)
			}
			srv := New()
			for turn := range 2 {
				want := []string{tt.first}
				sent = nil
				code, body := postTo(t, srv, "/v1/messages", autoModeAsk("m1"))
				if code != 400 || !strings.Contains(body, "Invalid option") {
					t.Errorf("turn %d: %d %s", turn+1, code, body)
				}
				if !slices.Equal(sent, want) {
					t.Errorf("turn %d: efforts sent %v, want %v", turn+1, sent, want)
				}
			}
		})
	}
}

func TestTranslatedEffortMinimalAccepted(t *testing.T) {
	var sent []string
	f := &fake{t: t, reply: sse(
		`data: {"id":"c1","model":"m1","choices":[{"delta":{"role":"assistant","content":"<block>no"}}]}`,
		`data: {"id":"c1","choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`data: [DONE]`)}
	f.refuse = func(b []byte) (int, string) {
		var v struct {
			Effort string `json:"reasoning_effort"`
		}
		json.Unmarshal(b, &v)
		sent = append(sent, v.Effort)
		return 0, ""
	}
	up := setup(t, provider.Chat, f)
	if err := catalog.SaveLive("fake", up.URL+"/v1", []catalog.Model{{ID: "m1", Context: 128000, Efforts: []string{"minimal", "high"}}}); err != nil {
		t.Fatal(err)
	}
	srv := New()
	for turn := range 2 {
		code, body := postTo(t, srv, "/v1/messages", autoModeAsk("m1"))
		if code != 200 || !saidNo(body) {
			t.Fatalf("turn %d: %d %s", turn+1, code, body)
		}
	}
	if !slices.Equal(sent, []string{"minimal", "minimal"}) {
		t.Errorf("efforts sent %v, want minimal on each request", sent)
	}
}
