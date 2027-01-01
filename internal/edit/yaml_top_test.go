package edit

import (
	"fmt"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestYAMLTopQuotedKeys(t *testing.T) {
	for _, c := range []struct{ name, key string }{
		{"double quoted", `"GOOSE_MODEL"`},
		{"single quoted", `'GOOSE_MODEL'`},
		{"escaped", `"GOOSE_\u004dODEL"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			const rest = "# extensions\nextensions: {dev: {enabled: true}}\n"
			in := c.key + ": old\n" + rest
			p := tmpFile(t, "config.yaml", in)
			if v, ok := GetYAMLTop(p, "GOOSE_MODEL"); !ok || v != "old" {
				t.Errorf("GetYAMLTop = %q, %v", v, ok)
			}
			if err := SetYAMLTop(p, KV{"GOOSE_MODEL", "new"}); err != nil {
				t.Fatal(err)
			}
			var got map[string]any
			if err := yaml.Unmarshal([]byte(read(t, p)), &got); err != nil {
				t.Fatal(err)
			}
			if got["GOOSE_MODEL"] != "new" || len(got) != 2 {
				t.Fatalf("after set: %#v", got)
			}
			// Delete the original quoted key too, without first normalizing it.
			p = tmpFile(t, "original.yaml", in)
			if err := DelYAMLTop(p, "GOOSE_MODEL"); err != nil {
				t.Fatal(err)
			}
			if got := read(t, p); got != rest {
				t.Fatalf("after delete = %q, want %q", got, rest)
			}
		})
	}
}

func TestYAMLTopReplacesWholeValues(t *testing.T) {
	for _, c := range []struct{ name, entry string }{
		{"flow mapping", "GOOSE_MODEL: {\n  name: old\n}\n"},
		{"flow sequence", "GOOSE_MODEL: [\n  old\n]\n"},
		{"quoted scalar", "GOOSE_MODEL: \"first\n# last\"\n"},
		{"kept scalar", "GOOSE_MODEL: |+\n  old\n\n\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			const before = "# provider\nGOOSE_PROVIDER: p\n"
			const after = "# extensions\nextensions: {dev: {enabled: true}}\n"
			in := before + c.entry + after
			p := tmpFile(t, "config.yaml", in)
			if err := SetYAMLTop(p, KV{"GOOSE_MODEL", "new"}); err != nil {
				t.Fatal(err)
			}
			if got, want := read(t, p), before+"GOOSE_MODEL: new\n"+after; got != want {
				t.Fatalf("after set = %q, want %q", got, want)
			}
			p = tmpFile(t, "original.yaml", in)
			if err := DelYAMLTop(p, "GOOSE_MODEL"); err != nil {
				t.Fatal(err)
			}
			if got, want := read(t, p), before+after; got != want {
				t.Fatalf("after delete = %q, want %q", got, want)
			}
		})
	}
}

// The line a preserving edit leaves is the user's but for the value, so their
// own value set again gives the file back.
func TestYAMLTopPreservingKeepsTheLine(t *testing.T) {
	const model = "z-ai/glm-5.2:free"
	for _, c := range []struct{ name, line, want string }{
		{"comment", "GOOSE_MODEL: gpt-5  # pinned", "GOOSE_MODEL: z-ai/glm-5.2:free  # pinned"},
		{"columns", "GOOSE_MODEL:     gpt-5\t# a # b  ", "GOOSE_MODEL:     z-ai/glm-5.2:free\t# a # b  "},
		{"double quotes", `GOOSE_MODEL: "gpt # 5" # "pinned"`, `GOOSE_MODEL: "z-ai/glm-5.2:free" # "pinned"`},
		{"single quotes", `GOOSE_MODEL: 'owner''s # 5' # it's mine`, `GOOSE_MODEL: 'z-ai/glm-5.2:free' # it's mine`},
		{"quoted key", `"GOOSE_MODEL" : gpt-5 # pinned`, `"GOOSE_MODEL" : z-ai/glm-5.2:free # pinned`},
		{"wide characters", "GOOSE_MODEL: 模型 # 先用这个", "GOOSE_MODEL: z-ai/glm-5.2:free # 先用这个"},
		{"no comment", "GOOSE_MODEL: gpt#5", "GOOSE_MODEL: z-ai/glm-5.2:free"},
	} {
		for _, end := range []string{"\n", "\r\n"} {
			t.Run(c.name+fmt.Sprintf(" %q", end), func(t *testing.T) {
				file := func(line string) string {
					return strings.Join([]string{"# goose", "GOOSE_PROVIDER: p", line, "", "# mine", "extensions:", "    dev: {enabled: true}", ""}, end)
				}
				p := tmpFile(t, "config.yaml", file(c.line))
				own, _ := GetYAMLTop(p, "GOOSE_MODEL")
				if err := SetYAMLTopPreserving(p, KV{"GOOSE_MODEL", model}); err != nil {
					t.Fatal(err)
				}
				if got := read(t, p); got != file(c.want) {
					t.Fatalf("got %q, want %q", got, file(c.want))
				}
				if err := SetYAMLTopPreserving(p, KV{"GOOSE_MODEL", own}); err != nil {
					t.Fatal(err)
				}
				if got := read(t, p); got != file(c.line) {
					t.Fatalf("put back: got %q, want %q", got, file(c.line))
				}
			})
		}
	}
}

// Whatever the value, it reads back as that string beside the comment, in
// place of a plain or a quoted one.
func TestYAMLTopPreservingReadsBack(t *testing.T) {
	for _, old := range []string{"old", "'old'", `"old"`} {
		for _, v := range []string{"", "true", "123", "null", "a # b", "a: b", "- a", "it's", `say "x"`, `back\slash`, "a\nb", "a\tb", "*x", "@x", "{x}", " x ", "中文"} {
			t.Run(old+"/"+v, func(t *testing.T) {
				p := tmpFile(t, "config.yaml", "GOOSE_MODEL: "+old+" # mine\nother: 1\n")
				if err := SetYAMLTopPreserving(p, KV{"GOOSE_MODEL", v}); err != nil {
					t.Fatal(err)
				}
				var got map[string]any
				if err := yaml.Unmarshal([]byte(read(t, p)), &got); err != nil {
					t.Fatal(err)
				}
				if got["GOOSE_MODEL"] != v || got["other"] != 1 || len(got) != 2 || !strings.Contains(read(t, p), " # mine\nother: 1\n") {
					t.Fatalf("got %q", read(t, p))
				}
			})
		}
	}
}

// Where there is no plain or quoted value on the key's line to change, the
// entry is replaced as a whole, as SetYAMLTop does.
func TestYAMLTopPreservingReplacesOtherEntriesWhole(t *testing.T) {
	for _, entry := range []string{
		"", "GOOSE_MODEL:\n", "GOOSE_MODEL: # none yet\n", "GOOSE_MODEL: |\n", "GOOSE_MODEL: |+\n  old\n\n\n",
		"GOOSE_MODEL: first\n  last # c\n", "GOOSE_MODEL: \"first\n  last\" # c\n", "GOOSE_MODEL:\n  old # c\n",
		"GOOSE_MODEL: [old] # c\n", "GOOSE_MODEL: {\n  name: old\n}\n", "GOOSE_MODEL: !!str old # c\n", "GOOSE_MODEL: &m old # c\n",
	} {
		t.Run(entry, func(t *testing.T) {
			in := "GOOSE_PROVIDER: p\n" + entry + "other: 1\n"
			whole, keeping := tmpFile(t, "whole.yaml", in), tmpFile(t, "keeping.yaml", in)
			if err := SetYAMLTop(whole, KV{"GOOSE_MODEL", "new"}); err != nil {
				t.Fatal(err)
			}
			if err := SetYAMLTopPreserving(keeping, KV{"GOOSE_MODEL", "new"}); err != nil {
				t.Fatal(err)
			}
			if a, b := read(t, whole), read(t, keeping); a != b {
				t.Fatalf("SetYAMLTop left %q, SetYAMLTopPreserving %q", a, b)
			}
		})
	}
}

func TestYAMLTopQuotesNewKeys(t *testing.T) {
	p := tmpFile(t, "config.yaml", "existing: kept\n")
	const key = "model: name\n# comment"
	if err := SetYAMLTop(p, KV{key, "new"}); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := yaml.Unmarshal([]byte(read(t, p)), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[key] != "new" || got["existing"] != "kept" {
		t.Fatalf("after set: %#v", got)
	}
}

func TestYAMLTopRejectsUnsafeEdits(t *testing.T) {
	for _, c := range []struct{ name, in string }{
		{"malformed", "extensions: {\n"},
		{"duplicate key", "GOOSE_MODEL: old\n\"GOOSE_MODEL\": duplicate\n"},
		{"multiple documents", "GOOSE_MODEL: old\n---\nGOOSE_MODEL: other\n"},
		{"flow root", "{GOOSE_MODEL: old, extensions: {}}\n"},
		{"sequence root", "- GOOSE_MODEL: old\n"},
		{"explicit key", "? GOOSE_MODEL\n: old\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, edit := range []struct {
				name string
				fn   func(string) error
			}{
				{"set", func(p string) error { return SetYAMLTop(p, KV{"GOOSE_MODEL", "new"}) }},
				{"delete", func(p string) error { return DelYAMLTop(p, "GOOSE_MODEL") }},
			} {
				t.Run(edit.name, func(t *testing.T) {
					p := tmpFile(t, "config.yaml", c.in)
					err := edit.fn(p)
					if err == nil || !strings.Contains(err.Error(), p) {
						t.Fatalf("error = %v, want an error with the file path", err)
					}
					if got := read(t, p); got != c.in {
						t.Fatalf("failed edit changed file: %q", got)
					}
				})
			}
		})
	}
}

func TestYAMLTopValidatesBeforeWriting(t *testing.T) {
	const in = "GOOSE_MODEL: &model old\nother: *model\n"
	for _, c := range []struct {
		name string
		fn   func(string) error
	}{
		{"replace anchor", func(p string) error { return SetYAMLTop(p, KV{"GOOSE_MODEL", "new"}) }},
		{"delete anchor", func(p string) error { return DelYAMLTop(p, "GOOSE_MODEL") }},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := tmpFile(t, "config.yaml", in)
			if err := c.fn(p); err == nil || !strings.Contains(err.Error(), p) {
				t.Fatalf("error = %v, want an error with the file path", err)
			}
			if got := read(t, p); got != in {
				t.Fatalf("failed edit changed file: %q", got)
			}
		})
	}
}
