package agent

import (
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/edit"
	"github.com/yetone/magpie/internal/gateway"
)

// Until 2026-12-27 magpie pointed dsh's web search at the gateway, by two
// rows of each profile's patch list. A dsh off magpie kept them, and asked
// the gateway for each search with a key it no longer had. They go with
// magpie, written under either of its names, and not before: a model that
// searches by itself still answers them. A row without magpie's mark is the
// user's, and so is a web row they picked another provider in, which dsh's
// settings page leaves the mark on.
func TestDshOldSearchLeavesWithMagpie(t *testing.T) {
	const template = "# Your patch layer for this dsh profile.\n"
	plugin := func(mark string) string {
		return "- id: web-search-deepseek" + mark + "\n  name: \"@deepseek-ai/dsh-web-search-deepseek\"\n  config:\n" +
			"    apiKeyEnv: MAGPIE_GATEWAY_KEY\n    baseURL: \"" + gateway.URL() + "/v1\"\n    model: \"deepseek/pro\"\n"
	}
	picks := func(mark, provider string) string {
		return "- id: web" + mark + "\n  name: \"@deepseek-ai/dsh-web\"\n  config:\n    fetchProvider: http\n    searchProvider: " + provider + "\n"
	}
	for _, rows := range []struct{ name, ours, theirs string }{
		{"MegaPie's", plugin(" # megapie") + picks(" # megapie", "deepseek-official"), ""},
		{"Magpie's", plugin(" # magpie") + picks(" # magpie", "deepseek-official"), ""},
		{"another provider picked in dsh", plugin(" # megapie"), picks(" # megapie", "exa")},
		{"the user's own", "", plugin("") + picks("", "deepseek-official")},
	} {
		for how, leave := range map[string]func(a *Agent, web string) error{
			"disconnected":     func(a *Agent, _ string) error { return a.Disconnect() },
			"on its own model": func(a *Agent, _ string) error { return a.Pick("model", "deepseek-v4-pro") },
			"its model gone":   func(a *Agent, _ string) error { return a.Field("model").Unpick() },
			"disconnected after /model": func(a *Agent, web string) error {
				writeFile(t, web, strings.Replace(readFile(web), "    provider: megapie\n    model: \"deepseek/flash\"\n", "    provider: deepseek-official\n    model: deepseek-v4-pro\n", 1))
				if on := a.Field("model").Get(); on != "deepseek-v4-pro" {
					t.Fatalf("dsh starts on %q", on)
				}
				return a.Disconnect()
			},
		} {
			t.Run(rows.name+"/"+how, func(t *testing.T) {
				home, _, web := dshRouteHome(t)
				read := func() string {
					var b strings.Builder
					for l := range strings.Lines(readFile(web)) {
						if !edit.IsNote(l) {
							b.WriteString(l)
						}
					}
					return b.String()
				}
				writeFile(t, web, template+"[]\n")
				a := dsh(home)
				if err := a.Pick("model", "megapie/deepseek/pro"); err != nil {
					t.Fatal(err)
				}
				// as the older version left it
				writeFile(t, web, readFile(web)+rows.ours+rows.theirs)
				note := dshStashKey(web, "web-pinned")
				stash(map[string]string{note: "1"})

				if err := a.Pick("model", "megapie/deepseek/flash"); err != nil {
					t.Fatal(err)
				}
				if err := a.Sync(); err != nil {
					t.Fatal(err)
				}
				dshWiredOnce()
				if s := read(); !strings.Contains(s, rows.ours+rows.theirs) {
					t.Fatalf("on MegaPie still, its search changed:\n%s", s)
				}

				if err := leave(a, web); err != nil {
					t.Fatal(err)
				}
				s := read()
				if !strings.Contains(s, rows.theirs) {
					t.Fatalf("the user's row went:\n%s", s)
				}
				if s := strings.Replace(s, rows.theirs, "", 1); strings.Contains(s, "web-search-deepseek") || strings.Contains(s, "searchProvider") {
					t.Fatalf("MegaPie's search is left:\n%s", s)
				}
				if how == "disconnected" {
					want := template + rows.theirs
					if rows.theirs == "" {
						want += "[]\n"
					}
					if s != want {
						t.Fatalf("the list is\n%s\nnot\n%s", s, want)
					}
				}
				if left := peek(note)[note]; (left == "") != strings.Contains(rows.ours, "- id: web #") {
					t.Fatalf("the note of its web row is %q", left)
				}
			})
		}
	}
}
