package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yetone/magpie/internal/provider"
)

// Azure's answer to every request while a subscription is disabled for its
// credit spent, and to a wrong key alike (canlee886 on X).
const azureDenied = `{"error":{"code":"401","message":"Access denied due to invalid subscription key or wrong API endpoint. Make sure to provide a valid key for an active subscription and use a correct regional API endpoint for your resource."}}`

// restsUnder is every rest whose key starts with id.
func restsUnder(id string) []Rest {
	restingUntil.Lock()
	var keys []string
	for k := range restingUntil.m {
		if k == id || strings.HasPrefix(k, id+"#") || strings.HasPrefix(k, id+"/") {
			keys = append(keys, k)
		}
	}
	restingUntil.Unlock()
	var out []Rest
	for _, k := range keys {
		if r, ok := restOf(k); ok {
			out = append(out, r)
		}
	}
	return out
}

// azureGroup saves group/sol: the Azure key az first, then a backup bk
// that always answers, and counts the requests each was sent.
func azureGroup(t *testing.T, az http.HandlerFunc) (azHits, bkHits *atomic.Int32) {
	t.Helper()
	azHits, bkHits = new(atomic.Int32), new(atomic.Int32)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/chat/completions") {
			azHits.Add(1)
		}
		az(w, r)
	}))
	t.Cleanup(up.Close)
	bk := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		bkHits.Add(1)
		servedBy(provider.Chat, "gpt-sol")(w, r)
	}))
	t.Cleanup(bk.Close)
	for _, p := range []provider.Provider{
		{ID: "az", Name: "Azure", Preset: provider.AzurePreset, Key: "az-key", Chat: up.URL + "/openai/v1", Models: []string{"gpt-sol"}},
		{ID: "bk", Name: "Backup", Key: "bk-key", Chat: bk.URL + "/v1", Models: []string{"gpt-sol"}},
	} {
		if err := provider.Save(p); err != nil {
			t.Fatal(err)
		}
	}
	orderedTestGroup(t, "gpt-sol", "az/gpt-sol", "bk/gpt-sol")
	return azHits, bkHits
}

func TestAzureUnauthorizedDoesNotSwitchOrProbe(t *testing.T) {
	fresh(t)
	var down atomic.Bool
	var lists atomic.Int32
	azHits, bkHits := azureGroup(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("api-key") != "az-key" {
			t.Errorf("%s asked with api-key %q", r.URL.Path, r.Header.Get("api-key"))
		}
		isList := !strings.HasSuffix(r.URL.Path, "/chat/completions")
		if isList {
			lists.Add(1)
		}
		if down.Load() {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			io.WriteString(w, azureDenied)
			return
		}
		if isList {
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"data":[{"id":"gpt-sol","object":"model"}]}`)
			return
		}
		servedBy(provider.Chat, "gpt-sol")(w, r)
	})
	s := New()
	for i, status := range []int{401, 200, 401, 401, 200} {
		down.Store(status == 401)
		code, body := postAs(t, s, "", `{"model":"auto/gpt-sol","messages":[{"role":"user","content":"hi"}]}`)
		if code != status || status == 401 && body != azureDenied || azHits.Load() != int32(i+1) || bkHits.Load() != 0 || lists.Load() != 0 || len(restsUnder("az")) != 0 {
			t.Fatalf("request %d: %d %s, az %d, backup %d, lists %d, rests %+v", i, code, body, azHits.Load(), bkHits.Load(), lists.Load(), restsUnder("az"))
		}
	}
}
