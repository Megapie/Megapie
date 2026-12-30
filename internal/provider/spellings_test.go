package provider

import (
	"slices"
	"testing"
)

func TestOtherSpellings(t *testing.T) {
	vertex := Provider{ID: "gv", Preset: VertexPreset}
	relay := Provider{ID: "relay"}
	for _, c := range []struct {
		p     Provider
		model string
		want  []string
	}{
		{relay, "x", []string{"models/x", "x:latest"}},
		{relay, "models/x", []string{"x", "x:latest"}},
		{relay, "x:latest", []string{"x", "models/x"}},
		{relay, "/Models//x/:LATEST", []string{"x/:LATEST", "x", "models/x", "x:latest"}},
		{relay, "models/x:latest", []string{"x:latest", "x", "models/x"}},
		{relay, "google/x", []string{"models/google/x", "google/x:latest"}},
		{relay, "org/x:free", []string{"models/org/x:free"}},
		{relay, "org/x:7b:latest", []string{"org/x:7b", "models/org/x:7b"}},
		{relay, "", nil},
		{relay, " / ", nil},
		{relay, ":latest", nil},
		{vertex, "google/x", []string{"x", "models/x", "x:latest"}},
		{vertex, "x", []string{"models/x", "x:latest", "google/x"}},
		{vertex, "Google/models/x", []string{"x", "models/x", "x:latest", "google/x"}},
	} {
		if got := c.p.otherSpellings(c.model); !slices.Equal(got, c.want) {
			t.Errorf("%s of %s: %q, want %q", c.model, c.p.ID, got, c.want)
		}
	}
}
