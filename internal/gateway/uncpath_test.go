package gateway

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/uncpath"
)

// onWindows has the tools judge a path as they do on Windows.
func onWindows(t *testing.T) {
	was := uncpath.GOOS
	uncpath.GOOS = "windows"
	t.Cleanup(func() { uncpath.GOOS = was })
}

// Windows sends the user's sign-in to the computer a path is on, and the
// path is a model's: every tool of magpie's that opens one refuses a
// stranger's computer before it opens anything.
func TestToolsOpenNothingOnAStrangersComputer(t *testing.T) {
	fresh(t)
	h := lanGuard(New().Handler())
	onWindows(t)
	const far = "//evil.example/share/x"
	for _, path := range []string{"/mcp/magpie/vision", "/mcp/magpie/memory"} {
		r := httptest.NewRequest(http.MethodPost, path, strings.NewReader("{\"path\":\""+far+"\"}"))
		r.RemoteAddr = "127.0.0.1:50000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != http.StatusNotFound {
			t.Fatalf("removed endpoint %s: %d", path, w.Code)
		}
	}

}
