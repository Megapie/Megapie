package gateway

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
)

func TestRetiredRestDoesNotReorderGroup(t *testing.T) {
	for _, kind := range []string{"credit", "suspended"} {
		t.Run(kind, func(t *testing.T) {
			fresh(t)
			ok := func() *scripted { return &scripted{replies: []reply{{200, "application/json", chatOK}}} }
			a, b, c := ok(), ok(), ok()
			threeGroup(t, a, b, c)
			file := filepath.Join(filepath.Dir(provider.Path()), "rests.json")
			saved := mustJSON(map[string]any{"a": map[string]any{"why": kind, "by": kind, "failures": 1, "until": time.Now().Add(time.Hour)}})
			if err := os.WriteFile(file, saved, 0600); err != nil {
				t.Fatal(err)
			}
			p, err := provider.Find("a")
			if err != nil {
				t.Fatal(err)
			}
			if provider.KeyHeld(*p, provider.KeyAccount{Key: p.Key}, time.Now()) {
				t.Fatal("old record held the key")
			}
			s := New()
			res := keysCall(s.Handler(), "POST", "/v1/chat/completions", fromHere, "", `{"model":"auto/m","messages":[{"role":"user","content":"hello"}]}`)
			if res.Code != 200 || a.n != 1 || b.n != 0 || c.n != 0 {
				t.Errorf("status %d, ordered requests %d/%d/%d", res.Code, a.n, b.n, c.n)
			}
		})
	}
}
