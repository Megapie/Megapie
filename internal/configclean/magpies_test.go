package configclean

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/appdir"
	"github.com/yetone/magpie/internal/library"
	"github.com/yetone/magpie/internal/pluginrt"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

// magpies are files as magpie has them: each with what MegaPie doesn't have.
var magpies = map[string]string{
	"settings.json": `{"theme":"dark","lang":"ja","redact":true,"redactWords":["Project X"],"disabledModels":["shop/big"],
		"mtls":[{"host":"shop.example","cert":"a.pem"}],"routerNote":"old"}`,
	"providers.json": `{"providers":[
			{"id":"shop","name":"Shop","chat":"https://shop.example/v1","key":"shop-key","models":["big","small"],"patience":90},
			{"id":"relay","name":"Relay","preset":"aihubmix","chat":"https://relay.example/v1","key":"relay-key"}],
		"groups":[
			{"id":"ruled","name":"Ruled","members":["shop/big"],"rules":[{"when":"long","to":"shop/big"}]},
			{"id":"cheap","name":"Cheap","members":["shop/small"],"routing":"cheap","affinity":"off"}],
		"noAutoGroups":true}`,
	"caller-keys.json": `[{"id":"phone","name":"Phone","secret":"mgp_0123456789abcdef0123456789abcdef","redact":"on","library":["files"]}]`,
	"library.json": `{"hooks":[{"name":"format","event":"PostToolUse","command":"gofmt"}],"env":[{"name":"REGION","value":"eu"}],
		"mcp":[{"name":"files","transport":"stdio","command":"npx","args":["files"],"agents":[],"local":true}]}`,
}

// missing are the fields of was that now doesn't have as they were.
func missing(at string, was, now any) (out []string) {
	switch w := was.(type) {
	case map[string]any:
		n, _ := now.(map[string]any)
		for k, v := range w {
			out = append(out, missing(at+"."+k, v, n[k])...)
		}
	case []any:
		n, _ := now.([]any)
		for i, v := range w {
			var row any
			if i < len(n) {
				row = n[i]
			}
			if m, ok := v.(map[string]any); ok {
				for _, r := range n {
					if r, ok := r.(map[string]any); ok && r["name"] == m["name"] {
						row = r
					}
				}
			}
			out = append(out, missing(fmt.Sprintf("%s[%d]", at, i), v, row)...)
		}
	default:
		if !reflect.DeepEqual(was, now) {
			out = append(out, fmt.Sprintf("%s: %v, was %v", at, now, was))
		}
	}
	return out
}

func parsed(t *testing.T, b []byte) (v any) {
	t.Helper()
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The user has MegaPie on magpie's folder and hasn't had it renamed: they
// may go on with magpie, whose masking, client certificates, hooks and rules
// a start or a save of MegaPie's must not take. Renamed, the folder is
// MegaPie's and loses them, each file kept as it was.
func TestMagpiesFolderKeepsItsOwn(t *testing.T) {
	home := t.TempDir()
	testenv.SetHome(t, home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	dir := filepath.Join(home, ".config", "magpie")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range magpies {
		write(name, body)
	}
	write("plugins.yml", "plugins:\n- id: library\n  enabled: true\n")
	if settings.Dir() != dir || filepath.Dir(pluginrt.Path()) != dir {
		t.Fatalf("not on magpie's folder: %s", settings.Dir())
	}

	if err := Run(); err != nil {
		t.Fatal(err)
	}
	// one change of each file, as the user makes it
	if err := settings.SetRouterNote("new"); err != nil {
		t.Fatal(err)
	}
	p, err := provider.Find("shop")
	if err != nil {
		t.Fatal(err)
	}
	p.Name = "Shop 2"
	if err := provider.Save(*p); err != nil {
		t.Fatal(err)
	}
	if _, err := access.Update("rename-key", access.Change{Key: "phone", Name: "Phone 2"}); err != nil {
		t.Fatal(err)
	}
	if _, err := library.SaveServer("", library.Server{Name: "clock", Transport: "stdio", Command: "clock"}); err != nil {
		t.Fatal(err)
	}

	changed := map[string]string{
		"settings.json":    ".routerNote: new, was old",
		"providers.json":   ".providers[0].name: Shop 2, was Shop",
		"caller-keys.json": "[0].name: Phone 2, was Phone",
	}
	saved := map[string][]byte{}
	for file, was := range magpies {
		b, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		saved[file] = b
		var want []string
		if c := changed[file]; c != "" {
			want = []string{c}
		}
		if got := missing("", parsed(t, []byte(was)), parsed(t, b)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s changed %q, want %q", file, got, want)
		}
	}

	if err := appdir.AskRename(); err != nil {
		t.Fatal(err)
	}
	if err := appdir.RenamePending(nil); err != nil {
		t.Fatal(err)
	}
	if err := Run(); err != nil {
		t.Fatal(err)
	}
	dir = filepath.Join(home, ".config", "megapie")
	for file, was := range saved {
		kept, err := os.ReadFile(filepath.Join(dir, file+".before-megapie"))
		if err != nil || string(kept) != string(was) {
			t.Errorf("%s isn't kept as it was: %v", file, err)
		}
	}
	b, err := os.ReadFile(filepath.Join(dir, "library.json"))
	if err != nil {
		t.Fatal(err)
	}
	if l := parsed(t, b).(map[string]any); l["hooks"] != nil || l["env"] != nil || len(l["mcp"].([]any)) != 2 {
		t.Errorf("MegaPie's library is %s", b)
	}
}
