package gui

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/certstore"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testcert"
)

func TestProviderSaveClientCert(t *testing.T) {
	h := sandboxHome(t)
	os.MkdirAll(filepath.Join(h, "Downloads"), 0o755)
	dir := testcert.Client(t, certstore.Store{Dir: t.TempDir()}, filepath.Join(h, "Downloads"), "laptop")
	name := filepath.Base(dir)
	mux := http.NewServeMux()
	providerRoutes(mux, nil)
	post := func(body string) (int, string) {
		t.Helper()
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("POST", "/api/provider/save", strings.NewReader(body)))
		return w.Code, w.Body.String()
	}
	base := `{"id":"home","name":"Home","key":"k","chat":"https://home.example:3425/v1","icon":"generic"`
	certs := `"clientCert":"~/Downloads/` + name + `/client.pem","clientKey":"~/Downloads/` + name + `/client-key.pem","serverCA":"~/Downloads/` + name + `/ca.pem"`
	if code, out := post(base + `,"new":true,` + certs + `}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	p, _ := provider.Find("home")
	if p.ClientCert != filepath.Join(h, "Downloads", name, "client.pem") || p.ServerCA == "" {
		t.Fatalf("saved %q %q", p.ClientCert, p.ServerCA)
	}
	info := providerInfo(*p, nil)
	// shown with the system's separator: "~\Downloads\…" on Windows,
	// which CertPath reads back the same (#5928)
	if want := "~" + string(filepath.Separator) + filepath.Join("Downloads", name, "client.pem"); !info.TakesClientCert || info.ClientCert != want {
		t.Fatalf("shown %v %q", info.TakesClientCert, info.ClientCert)
	}
	if back, err := provider.CertPath(info.ClientCert); err != nil || back != p.ClientCert {
		t.Fatalf("shown %q reads back as %q (%v), saved %q", info.ClientCert, back, err, p.ClientCert)
	}
	if code, out := post(base + `,"from":"home","models":[],"headers":{}}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if p, _ = provider.Find("home"); p.ClientCert == "" || p.ClientKey == "" {
		t.Fatal("a Save that left them out cleared them")
	}
	if code, out := post(base + `,"from":"home","models":[],"headers":{},"clientCert":"","clientKey":"","serverCA":""}`); code != 200 {
		t.Fatalf("%d %s", code, out)
	}
	if p, _ = provider.Find("home"); p.ClientCert != "" || p.ServerCA != "" {
		t.Fatal("sent empty, still kept")
	}
	if code, _ := post(base + `,"from":"home","models":[],"headers":{},"clientCert":"~/Downloads/` + name + `/client.pem"}`); code == 200 {
		t.Fatal("a certificate without its key saved")
	}
}
