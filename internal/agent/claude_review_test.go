package agent

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/provider/providertest"
)

// anthropicAPI is a provider on Anthropic's own API, whose review results
// come back (gateway.AutoModeAnswered).
const anthropicAPI = "https://api.anthropic.com"

// TestT3CodeAutoModeReview: T3 Code's magpie instance runs Claude Code on
// the gateway through its own environment, so it is told the same: the
// review off while a model it lists isn't reviewed with its results
// coming back, and on (not set) once each is.
func TestT3CodeAutoModeReview(t *testing.T) {
	home := syncHome(t)
	t.Setenv("T3CODE_HOME", "")
	path := filepath.Join(home, ".t3", "userdata", "settings.json")
	writeFile(t, path, `{}`)
	a := t3code(home)
	if err := a.Field("provider").Set(magpieID); err != nil {
		t.Fatal(err)
	}
	review := func() (string, bool) {
		t.Helper()
		var file map[string]map[string]json.RawMessage
		if err := json.Unmarshal([]byte(readFile(path)), &file); err != nil {
			t.Fatal(err)
		}
		for _, v := range t3Format(t, file["providerInstances"][codexID]).Environment {
			if v.Name == claudeReviewEnv {
				return v.Value, true
			}
		}
		return "", false
	}
	sync := func() {
		t.Helper()
		if err := a.Sync(); err != nil {
			t.Fatal(err)
		}
	}
	if v, ok := review(); v != "0" || !ok {
		t.Fatalf("relay/glm-4.6 alone: %q %v, want 0", v, ok)
	}
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Anthropic: anthropicAPI, Key: "k", Models: []string{"claude-sonnet-5"}}); err != nil {
		t.Fatal(err)
	}
	sync()
	if v, ok := review(); v != "0" || !ok {
		t.Fatalf("a/claude-sonnet-5 beside relay/glm-4.6: %q %v, want 0", v, ok)
	}
	if err := provider.SetHiddenModels("t3code", []string{"relay/glm-4.6"}); err != nil {
		t.Fatal(err)
	}
	sync()
	if v, ok := review(); ok {
		t.Fatalf("a/claude-sonnet-5 listed alone: %q, want none", v)
	}
}

// TestClaudeReviewedJudgesTheSetModelWhereItGoes: a model Claude Code is
// set to is judged on the provider it resolves to, as the gateway judges
// its requests, not by its name alone. A Claude model on Anthropic's API
// counts; one falling back to another vendor's model, or a group with
// such a member, doesn't; a name magpie doesn't know is judged by the name.
func TestClaudeReviewedJudgesTheSetModelWhereItGoes(t *testing.T) {
	syncHome(t)
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Anthropic: anthropicAPI, Key: "k", Models: []string{"claude-sonnet-5"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.Save(provider.Provider{ID: "v", Name: "V", Chat: "http://127.0.0.1:1/v1", Key: "k", Models: []string{"gpt-x"}}); err != nil {
		t.Fatal(err)
	}
	if claudeReviewed(nil, "v/gpt-x") {
		t.Fatal("v/gpt-x alone counted as reviewed")
	}
	if !claudeReviewed(nil, "a/claude-sonnet-5") || !claudeReviewed(nil, "claude-opus-4-8") {
		t.Fatal("a Claude model not reviewed")
	}
	if claudeReviewed(nil, "a/claude-sonnet-5", "v/gpt-x") {
		t.Fatal("a/claude-sonnet-5 beside v/gpt-x counted as reviewed")
	}
	// an empty slot (no small model set, say) is no model at all: Sync
	// passes one, and judged by its name it would turn the review off
	if !claudeReviewed(nil, "a/claude-sonnet-5", "") {
		t.Error("an empty slot beside a/claude-sonnet-5 turned the review off")
	}
	if claudeReviewed(nil, "") {
		t.Error("only an empty slot is reviewed")
	}
	if claudeReviewed(nil) {
		t.Fatal("no model at all counted as reviewed")
	}
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Anthropic: anthropicAPI, Key: "k", Models: []string{"claude-sonnet-5"}, Fallback: []string{"v/gpt-x"}}); err != nil {
		t.Fatal(err)
	}
	if claudeReviewed(nil, "a/claude-sonnet-5") {
		t.Fatal("a/claude-sonnet-5 falling back to v/gpt-x counted as reviewed")
	}
	if err := provider.Save(provider.Provider{ID: "a", Name: "A", Anthropic: anthropicAPI, Key: "k", Models: []string{"claude-sonnet-5"}}); err != nil {
		t.Fatal(err)
	}
	if err := provider.SaveGroup(provider.Group{Name: "mix", Members: []string{"v/gpt-x", "a/claude-sonnet-5"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := provider.FindGroup(provider.GroupPrefix + "mix"); !ok {
		t.Fatal("group mix not found")
	}
	if claudeReviewed(nil, provider.GroupPrefix+"mix") {
		t.Fatal("group mix with a v/gpt-x member counted as reviewed")
	}
	if err := provider.SaveGroup(provider.Group{Name: "claudes", Members: []string{"a/claude-sonnet-5"}}); err != nil {
		t.Fatal(err)
	}
	if !claudeReviewed(nil, provider.GroupPrefix+"claudes") {
		t.Fatal("group of a/claude-sonnet-5 alone not reviewed")
	}
}

// TestClaudeReviewedOnlyWhereResultsComeBack: a Claude model on a relay's
// Anthropic endpoint is sent the safeguards, but the relay may drop the
// results, and Claude Code 2.1.322 with its telemetry off then refuses
// every action ("Auto mode can't check actions in this session … your
// requests go through 127.0.0.1:3425, which doesn't pass it through",
// JoyYoung2Lucky on X, on a Claude model too). So a relay's Claude model
// leaves the review off, as one it serves only on Chat (nexnull on
// Discord, translated, with no safeguards at all) does; Anthropic's own
// API turns it on.
func TestClaudeReviewedOnlyWhereResultsComeBack(t *testing.T) {
	home := syncHome(t)
	path := filepath.Join(home, ".claude", "settings.json")
	writeFile(t, path, `{}`)
	review := func() string { v, _ := edit.GetJSON(path, "env."+claudeReviewEnv); return v }
	a := claude(home)
	if err := provider.SetHiddenModels("claude", []string{"relay/glm-4.6"}); err != nil {
		t.Fatal(err)
	}
	sync := func() {
		t.Helper()
		if err := a.Sync(); err != nil {
			t.Fatal(err)
		}
	}
	relay := provider.Provider{ID: "r", Name: "R", Chat: "http://127.0.0.1:1/v1", Key: "k", Models: []string{"claude-sonnet-5"}}
	if err := provider.Save(relay); err != nil {
		t.Fatal(err)
	}
	if err := a.Field("model").Set("r/claude-sonnet-5"); err != nil {
		t.Fatal(err)
	}
	if review() != "0" {
		t.Fatalf("a relay's Claude on chat: %q, want 0", review())
	}

	// the relay's Anthropic endpoint: sent the safeguards, its results
	// not sure to come back: off
	relay.Anthropic = "https://relay.example"
	if err := provider.Save(relay); err != nil {
		t.Fatal(err)
	}
	sync()
	if review() != "0" {
		t.Fatalf("Claude on a relay's Anthropic endpoint: %q, want 0", review())
	}

	// Anthropic's own API: on
	relay.Anthropic = anthropicAPI
	if err := provider.Save(relay); err != nil {
		t.Fatal(err)
	}
	sync()
	if review() != "" {
		t.Fatalf("Claude on Anthropic's API: %q, want unset", review())
	}

	// set to be asked on chat there: off again
	if err := providertest.SetModelAPI("r/claude-sonnet-5", "chat"); err != nil {
		t.Fatal(err)
	}
	sync()
	if review() != "0" {
		t.Fatalf("Claude set to be asked on chat: %q, want 0", review())
	}
	if err := providertest.SetModelAPI("r/claude-sonnet-5", ""); err != nil {
		t.Fatal(err)
	}
	sync()
	if review() != "" {
		t.Fatalf("back to the vendor's list: %q, want unset", review())
	}
}
