package provider

import "testing"

func TestCodexMaySeal(t *testing.T) {
	relay := Provider{ID: "relay", Chat: "https://relay.example/v1", Responses: "https://relay.example/v1"}
	chat := Provider{ID: "ds", Chat: "https://api.deepseek.example/v1"}
	copilot := Provider{ID: "copilot", Responses: "https://api.githubcopilot.example", Account: &Account{Agent: "copilot"}}
	opencodeGo := Provider{ID: "opencode-go", Preset: "opencode-go", Chat: OpenCodeGoChat, Responses: OpenCodeGoChat}
	opencodeGoCustom := Provider{ID: "custom-go", Chat: OpenCodeGoChat, Responses: OpenCodeGoChat}
	for _, p := range []Provider{relay, chat, copilot, opencodeGo, opencodeGoCustom} {
		if got := CodexMaySeal(p); got != (p.ID == relay.ID) {
			t.Errorf("%s: seals %v", p.ID, got)
		}
	}
}
