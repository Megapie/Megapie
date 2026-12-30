package agent

import (
	"testing"
)

// What follows, to desktopReads, is Claude Desktop 19.39161.7's own way
// from its profile and the gateway's /v1/models to its model menu and the
// ids its Code tab hands Claude Code, step by step as its app.asar has
// them, each under the name it has there (index.chunk-gi3tjcrw.js,
// managedConfigSchemas.js).

// DesktopListApplied is about the profile Desktop applies, whoever made
// it: not magpie's own while another is applied, and no for an empty list
// or a file that can't be read.
func TestDesktopListApplied(t *testing.T) {
	_, p := desktopSandbox(t)
	is := func(when string, want bool) {
		t.Helper()
		if got := DesktopListApplied(); got != want {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	is("no Desktop", false)
	writeFile(t, p.prof, `{"inferenceModels":[{"name":"a"}]}`)
	is("no profile applied", false)
	writeFile(t, p.meta, `{"appliedId":"`+desktopProfileID+`","entries":[]}`)
	is("MegaPie's, with a list", true)
	writeFile(t, p.prof, `{"inferenceModels":[]}`)
	is("an empty list", false)
	writeFile(t, p.prof, `{"inferenceModels":[{"name"`)
	is("half a file", false)
	writeFile(t, p.prof, `{}`)
	writeFile(t, p.library+"/mine.json", `{"inferenceModels":["a"]}`)
	is("MegaPie's, with none", false)
	writeFile(t, p.meta, `{"appliedId":"mine","entries":[]}`)
	is("the user's, with a list", true)
	writeFile(t, p.meta, `{"appliedId":"../configLibrary/mine","entries":[]}`)
	is("not an id", false)
}
