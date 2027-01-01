package gateway

import (
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

func TestAzureImageUnauthorizedDoesNotSwitchOrProbe(t *testing.T) {
	fresh(t)
	var down atomic.Bool
	var lists, azDraws, bkDraws atomic.Int32
	img := `{"created":1,"data":[{"b64_json":"` + base64.StdEncoding.EncodeToString(pngBytes) + `"}]}`
	az := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.Header.Get("api-key") != "az-key" {
			t.Errorf("%s asked with api-key %q", r.URL.Path, r.Header.Get("api-key"))
		}
		draws := strings.HasSuffix(r.URL.Path, "/images/generations")
		if draws {
			azDraws.Add(1)
		} else {
			lists.Add(1)
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case down.Load():
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, azureDenied)
		case draws:
			io.WriteString(w, img)
		default:
			io.WriteString(w, `{"data":[{"id":"gpt-image-1","object":"model"}]}`)
		}
	}))
	t.Cleanup(az.Close)
	bk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		if !strings.HasSuffix(r.URL.Path, "/images/generations") {
			w.WriteHeader(404)
			return
		}
		bkDraws.Add(1)
		io.WriteString(w, img)
	}))
	t.Cleanup(bk.Close)
	for _, p := range []provider.Provider{
		{ID: "az", Name: "Azure", Preset: provider.AzurePreset, Key: "az-key", Chat: az.URL + "/openai/v1", Models: []string{"gpt-image-1"}},
		{ID: "bk", Name: "Backup", Key: "bk-key", Chat: bk.URL + "/v1", Models: []string{"gpt-image-1"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "gpt-image-1", "az/gpt-image-1", "bk/gpt-image-1")
	s := New()
	for i, status := range []int{200, 401, 401, 200} {
		down.Store(status == 401)
		code, body := postJSON(t, s, "/v1/images/generations", `{"model":"auto/gpt-image-1","prompt":"a MegaPie","n":1}`)
		if code != status || azDraws.Load() != int32(i+1) || bkDraws.Load() != 0 || lists.Load() != 0 || len(restsUnder("az")) != 0 {
			t.Fatalf("request %d: %d %s, az %d, backup %d, lists %d, rests %+v", i, code, body, azDraws.Load(), bkDraws.Load(), lists.Load(), restsUnder("az"))
		}
	}
}
