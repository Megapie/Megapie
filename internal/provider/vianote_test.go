package provider

import "testing"

// #8645 (imty42): Muse's and Gemini CLI's lists described each model by
// its name again, "codex/gpt-5.5 via magpie". A description says what the
// label doesn't: the provider, or "routing group", then "via magpie".
func TestViaNote(t *testing.T) {
	relay := &Provider{ID: "relay", Name: "Relay"}
	m := Entry{ID: "relay/glm-5", Name: "GLM-5", Provider: relay}
	g := Entry{ID: "group/mix", Name: "Mix", Group: "mix", Provider: &Provider{ID: "group", Name: "Mix"}}
	noted := g
	noted.Note = "fast, cheap"
	for _, c := range []struct {
		e     Entry
		label string
		want  string
	}{
		{m, "GLM-5", "Relay · via MegaPie"},
		{m, "GLM-5 · Relay", "via MegaPie"},
		{m, "relay/glm-5", "via MegaPie"},
		{m, "Relay", "via MegaPie"},
		{g, "Mix", "routing group · via MegaPie"},
		{g, "Mix · routing group", "via MegaPie"},
		{g, "group/mix", "routing group · via MegaPie"},
		// the user's note on the group says it in place of "routing
		// group" (asterwyx on X)
		{noted, "Mix", "fast, cheap · via MegaPie"},
		{noted, "Mix · fast, cheap", "via MegaPie"},
		// a subscription's display name is for the label; a description
		// may go to a model's vendor (VIDDsys39 on X)
		{Entry{ID: "codex/m", Name: "M", Provider: &Provider{ID: "codex", Name: "Codex", ShownAs: "CX"}}, "M · CX", "Codex · via MegaPie"},
		{Entry{ID: "x"}, "x", "via MegaPie"},
	} {
		if got := ViaNote(c.e, c.label); got != c.want {
			t.Errorf("%s as %q: %q, want %q", c.e.ID, c.label, got, c.want)
		}
	}
}
