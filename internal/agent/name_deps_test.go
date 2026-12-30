package agent

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/legacy"
)

// A package variable made of MegaPie's id is made once, so useID has to
// make it again: one that isn't in names.go keeps the wrong id while the
// agents have the old one.
func TestEveryNameFollowsTheID(t *testing.T) {
	src, err := os.ReadFile("names.go")
	if err != nil {
		t.Fatal(err)
	}
	files, _ := filepath.Glob("*.go")
	known := map[string]bool{"magpieID": true}
	vars := map[string]ast.Expr{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		a, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range a.Decls {
			if g, ok := d.(*ast.GenDecl); ok && g.Tok == token.VAR {
				for _, s := range g.Specs {
					v := s.(*ast.ValueSpec)
					for i, n := range v.Names {
						if i < len(v.Values) {
							vars[n.Name] = v.Values[i]
						}
					}
				}
			}
		}
	}
	for again := true; again; {
		again = false
		for name, e := range vars {
			if known[name] {
				continue
			}
			ast.Inspect(e, func(n ast.Node) bool {
				if _, ok := n.(*ast.FuncLit); ok {
					return false
				}
				if id, ok := n.(*ast.Ident); ok && known[id.Name] {
					known[name], again = true, true
				}
				return true
			})
		}
	}
	for name := range known {
		if !regexp.MustCompile(`\b` + name + `\b`).Match(src) {
			t.Errorf("%s is made of magpieID and isn't in names.go", name)
		}
	}
	if len(known) < 20 {
		t.Fatalf("found only %d", len(known))
	}

	now := *derived()[0]
	back := useID(legacy.Agents)
	for _, p := range derived() {
		if strings.Contains(strings.ToLower(*p), "megapie") {
			t.Errorf("%q under the old id", *p)
		}
	}
	back()
	if got := *derived()[0]; got != now {
		t.Errorf("%q after, %q before", got, now)
	}
}
