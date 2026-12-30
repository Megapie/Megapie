package usage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestReadImportHistory(t *testing.T) {
	dir := t.TempDir()
	r := Record{Time: time.Unix(0, 36), Session: "s", RequestID: "req", Input: 3, Output: 7}
	if h := readImportHistory(dir); h.held.holds(&r) || len(h.served) > 0 {
		t.Fatal("empty history suppressed calls")
	}
	for name, contents := range map[string]string{
		"cc-switch-usage.json": `{"held":["10\u0000s\u0000req\u00003\u00007"]}`,
		"plugin-served.json":   `{"plugin-call":1234567890}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	h := readImportHistory(dir)
	if !h.held.holds(&r) || h.served["plugin-call"] != 1234567890 {
		t.Fatal("missing duplicate records")
	}
	r.Output++
	if h.held.holds(&r) {
		t.Fatal("unrelated call suppressed")
	}
}
