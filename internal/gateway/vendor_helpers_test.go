package gateway

import (
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/usage"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func must(b []byte, _ error) []byte { return b }
func searchRows(t *testing.T) ([]usage.Record, string) {
	t.Helper()
	all, text := loggedRows(t)
	var out []usage.Record
	for _, r := range all {
		if r.Source == usage.SourceSearch {
			out = append(out, r)
		}
	}
	return out, text
}
func chatgptBase(t *testing.T, h http.Handler) {
	t.Helper()
	up := httptest.NewServer(h)
	t.Cleanup(up.Close)
	was := provider.CodexBase
	provider.CodexBase = up.URL + "/backend-api/codex"
	t.Cleanup(func() { provider.CodexBase = was })
}

func itoa(i int) string { return strconv.Itoa(i) }
