package gateway

import (
	"slices"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/catalog"
	"github.com/yetone/magpie/internal/provider"
)

// xaiKeys is xAI's own API, which v plays, on two keys.
func xaiKeys(t *testing.T, v *ownedVideos) string {
	t.Helper()
	fresh(t)
	p, err := provider.FromPreset("xai")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ALL_PROXY", v.URL)
	p.ID, p.Key, p.Keys = "xai", "k1", []provider.KeyAccount{{Name: "second", Key: "k2"}}
	p.Chat, p.Responses, p.Anthropic = "http://api.x.ai/v1", "http://api.x.ai/v1", "http://api.x.ai"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	if err := catalog.SaveLive(p.ID, p.Chat, []catalog.Model{{ID: "grok-imagine-video", Films: true}}); err != nil {
		t.Fatal(err)
	}
	return "xai/grok-imagine-video"
}

func (v *ownedVideos) start(t *testing.T, s *Server, model string) (int, string) {
	t.Helper()
	code, _, raw, _ := request(t, s, "POST", "/v1/videos", "application/json", `{"model":"`+model+`","prompt":"a kite","seconds":"5"}`)
	return code, string(raw)
}

func (v *ownedVideos) keysTried() []string {
	v.mu.Lock()
	defer v.mu.Unlock()
	got := v.tried
	v.tried = nil
	return got
}

func TestVideoPassesTheFirstKeysRefusal(t *testing.T) {
	for _, c := range []struct {
		name    string
		status  int
		refusal string
	}{
		{"no credit left", 429, `{"code":"Some resource has been exhausted","error":"Your team has either used all available credits or reached its monthly spending limit."}`},
		{"no balance", 402, `{"error":"insufficient balance"}`},
		{"a key turned off", 401, `{"code":"unauthenticated","error":"The API key is disabled"}`},
		{"a key without permission", 403, `{"code":"permission-denied","error":"The API key doesn't have access to this endpoint"}`},
		{"the vendor down", 500, `{"error":"upstream exploded"}`},
		{"the request's own fault", 400, `{"code":"invalid-argument","error":"Duration must be between 1 and 15 seconds"}`},
		{"moderation", 400, `{"error":{"code":"content_policy_violation","message":"rejected by the safety system"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newOwnedVideos(t, grokMade, "k1")
			v.status, v.refusal = c.status, c.refusal
			code, raw := v.start(t, New(), xaiKeys(t, v))
			tried := v.keysTried()
			if code != c.status || raw != c.refusal || !slices.Equal(tried, []string{"k1"}) {
				t.Errorf("%d %s, asked on %v; want the first key's %d alone", code, raw, tried, c.status)
			}
		})
	}
}

// minimaxKeys is MiniMax, which v plays, on two keys.
func minimaxKeys(t *testing.T, v *ownedVideos) string {
	t.Helper()
	fresh(t)
	was := isMiniMaxHost
	t.Cleanup(func() { isMiniMaxHost = was })
	isMiniMaxHost = func(h string) bool { return h == strings.TrimPrefix(v.URL, "http://") }
	p, err := provider.FromPreset("minimax")
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Key, p.Keys = "minimax", "k1", []provider.KeyAccount{{Name: "second", Key: "k2"}}
	p.Chat, p.Anthropic = v.URL+"/v1", v.URL+"/anthropic"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return "minimax/MiniMax-H3"
}

// qwenKeys is Qwen Cloud's Token Plan, which v plays, on two keys.
func qwenKeys(t *testing.T, v *ownedVideos) string {
	t.Helper()
	fresh(t)
	p, err := provider.FromPreset("qwencloud-token-plan")
	if err != nil {
		t.Fatal(err)
	}
	p.ID, p.Key, p.Keys = "qwen", "k1", []provider.KeyAccount{{Name: "second", Key: "k2"}}
	p.Chat, p.Anthropic = v.URL+"/compatible-mode/v1", v.URL+"/apps/anthropic"
	if err := provider.Save(p); err != nil {
		t.Fatal(err)
	}
	return "qwen/wan3.0-video"
}

// MiniMax and DashScope can refuse a key in an answer of 200: it stands for
// what it says, as a drawing's does.
func TestVideoPassesAKeyRefusedInA200(t *testing.T) {
	for _, c := range []struct {
		name         string
		add          func(*testing.T, *ownedVideos) string
		refusal, why string
		status       int
	}{
		{"MiniMax, no balance", minimaxKeys, `{"base_resp":{"status_code":1008,"status_msg":"insufficient balance"}}`, "insufficient balance", 402},
		{"MiniMax, a plan without H3", minimaxKeys, `{"base_resp":{"status_code":2061,"status_msg":"token plan not support model"}}`, "token plan not support model", 502},
		{"DashScope, no quota", qwenKeys, `{"code":"Throttling.AllocationQuota","message":"Allocated quota exceeded, please increase your quota limit."}`, "Allocated quota exceeded", 429},
	} {
		t.Run(c.name, func(t *testing.T) {
			v := newOwnedVideos(t, wanMade, "k1")
			v.status, v.refusal = 200, c.refusal
			code, raw := v.start(t, New(), c.add(t, v))
			if tried := v.keysTried(); code != c.status || !strings.Contains(raw, c.why) || !slices.Equal(tried, []string{"k1"}) {
				t.Fatalf("%d %s, asked on %v; want translated refusal on the first key", code, raw, tried)
			}
		})
	}
}

func TestVideoPassesTheDirectAccountsLimit(t *testing.T) {
	v := newOwnedVideos(t, grokMade, "k1")
	v.status, v.refusal = 429, `{"code":"resource-exhausted","error":"You have reached your video generation limit for this period."}`
	model := grokAccounts(t, v)
	s := New()
	for i, want := range [][]string{{"k1"}, {"k1"}} {
		code, raw := v.start(t, s, model)
		if tried := v.keysTried(); code != 429 || raw != v.refusal || !slices.Equal(tried, want) {
			t.Errorf("video %d: %d %s, asked on %v, want %v", i+1, code, raw, tried, want)
		}
	}
}
