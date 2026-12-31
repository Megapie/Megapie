package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

// magpies is a bundle as magpie writes one.
const magpies = `{"version":1,"keys":true,
	"providers":[
		{"id":"shop","name":"Shop","chat":"https://shop.example/v1","key":"shop-key","models":["big"]},
		{"id":"relay","name":"AiHubMix","preset":"aihubmix","chat":"https://relay.example/v1","key":"relay-key"}],
	"groups":[
		{"id":"ruled","name":"Ruled","members":["shop/big"],"ruleOnly":["shop/big"],"rules":[{"images":true}]},
		{"id":"plain","members":["shop/big"],"routing":"rotate"}],
	"searches":[],
	"settings":{"lang":"ja","currency":"provider","totalCurrency":"cny","theme":"dark",
		"redact":true,"mtls":true,"disabledModels":["shop/small"]},
	"profiles":{"work":{}},
	"library":{"mcp":[{"name":"files"}],"skills":[],"texts":{}}}`

// A backup made in magpie is read as magpie's own files are: a group with
// rules isn't put in without them (it sent plain requests to the member kept
// for images), a language MegaPie doesn't have doesn't stop the settings half
// way, and what wasn't put in is said.
func TestRestoreOfMagpiesBackup(t *testing.T) {
	restore := map[string]func(*testing.T) (Result, error){
		"a file": func(t *testing.T) (Result, error) {
			e := envelope{Format: format, Version: 1, KDF: "pbkdf2-sha256", Iterations: iterations, Salt: make([]byte, 16), Nonce: make([]byte, 12)}
			gcm, err := aead("pass", e)
			if err != nil {
				t.Fatal(err)
			}
			e.Data = gcm.Seal(nil, e.Nonce, []byte(magpies), header(e))
			data, err := json.Marshal(e)
			if err != nil {
				t.Fatal(err)
			}
			b, err := Open(data, "pass")
			if err != nil {
				t.Fatal(err)
			}
			return Restore(b, All)
		},
		"an automatic one": func(t *testing.T) (Result, error) {
			var compact json.RawMessage
			if err := json.Unmarshal([]byte(magpies), &compact); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(compact)
			sum := sha256.Sum256(raw)
			data, err := json.Marshal(autoFile{Format: autoFormat, Version: 1, Reason: ReasonAuto, Made: t0, Sum: hex.EncodeToString(sum[:]), Bundle: raw})
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(AutoDefaultDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			name := "magpie-20261102-093000-auto.json"
			if err := os.WriteFile(filepath.Join(AutoDefaultDir(), name), data, 0o600); err != nil {
				t.Fatal(err)
			}
			r, _, err := AutoRestore(name, "test")
			return r, err
		},
	}
	for name, put := range restore {
		t.Run(name, func(t *testing.T) {
			home(t)
			r, err := put(t)
			if err != nil {
				t.Fatal(err)
			}
			if want := []LeftOut{{What: "library"}, {What: "profiles"}, {What: "masking"}, {What: "client certificates"}, {What: "disabled models"},
				{What: "groups with rules", Names: []string{"Ruled"}}, {What: "providers from relay presets", Names: []string{"AiHubMix"}}}; !reflect.DeepEqual(r.LeftOut, want) {
				t.Errorf("said to be left out: %+v", r.LeftOut)
			}
			gs, err := provider.StoredGroups()
			if err != nil || len(gs) != 1 || gs[0].ID != "plain" {
				t.Errorf("groups %+v, %v; want plain alone", gs, err)
			}
			if s := settings.Load(); s.Theme != "dark" || s.Lang != "en" || s.Currency != "cny" {
				t.Errorf("settings: theme %q, language %q, currency %q", s.Theme, s.Lang, s.Currency)
			}
			if ps, err := provider.Stored(); err != nil || len(ps) != 1 || ps[0].ID != "shop" {
				t.Errorf("providers %+v, %v; want shop alone", ps, err)
			}
		})
	}
}
