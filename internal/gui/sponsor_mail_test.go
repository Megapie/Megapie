package gui

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRejectMailLinks(t *testing.T) {
	const sponsorMail = "mailto:yetoneful@gmail.com?subject=Sponsoring%20magpie"
	sandboxHome(t)
	w := &importWindows{}
	mux := http.NewServeMux()
	providerRoutes(mux, w)
	for _, link := range []string{
		sponsorMail,
		"mailto:someone@example.com",
		"mailto:yetoneful@gmail.com",
		sponsorMail + "&body=hello",
		"MAILTO:yetoneful@gmail.com?subject=Sponsoring%20magpie",
	} {
		w.opened = ""
		body, _ := json.Marshal(map[string]string{"url": link})
		mux.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/open", strings.NewReader(string(body))))
		if w.opened != "" {
			t.Errorf("%s: opened %q", link, w.opened)
		}
	}
}
