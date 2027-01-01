package gateway

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

func TestPluginModelListsUseSystemProxy(t *testing.T) {
	bun := testenv.Bun(t)
	fresh(t)
	for _, k := range []string{"HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(k, "")
	}
	t.Setenv("MAGPIE_BUN", bun)
	t.Cleanup(plugin.Settle)
	px := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Host != "models.invalid" {
			http.Error(w, "not the list: "+r.URL.String(), 400)
			return
		}
		fmt.Fprint(w, "via-system")
	}))
	t.Cleanup(px.Close)
	t.Setenv("ALL_PROXY", px.URL)
	t.Setenv("FAKE_BASE", "http://vendor.invalid/v1")
	t.Setenv("FAKE_MODELS", "http://models.invalid/list")

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	for _, team := range []string{"a", "b"} {
		st, err := provider.StartPluginSignIn("fakeco", 1, map[string]string{"where": "work", "team": team})
		if err != nil {
			t.Fatal(err)
		}
		if err := provider.SubmitSignInCallback(st.ID, "good"); err != nil {
			t.Fatal(err)
		}
	}
	ps, err := plugin.Providers(ctx)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]string{}
	for _, pp := range ps {
		if pp.ID == "fakeco" {
			for _, a := range pp.Accounts {
				got[a.AccountID] = a.Models
			}
		}
	}
	for _, who := range []string{"a@fake", "b@fake"} {
		if !slices.Contains(got[who], "fake-via-system") {
			t.Fatalf("%s's models %v, want fake-via-system", who, got[who])
		}
	}
}
