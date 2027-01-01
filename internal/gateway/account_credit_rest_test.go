package gateway

import (
	"cmp"
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/routes"
	"github.com/yetone/magpie/internal/testenv"
)

// wbPackageSpent is the WorkBuddy China build's refusal of an account
// whose credit package is used up, as the WorkBuddy plugin hands it on
// (its EXHAUSTED_TEXT rewrite of 14018), from FarSignalX's request detail
// on X: status 429, 错误类型 insufficient_quota, on deepseek-v4.1-flash, a
// model the build charges 0 credits for.
const wbPackageSpent = `{"error":{"message":"额度已用尽，请访问以下链接，购买加量包以获取更多额度： https://www.codebuddy.cn/profile/usage — WorkBuddy requires an active credit package even for 0-rate free models; check your account package balance","type":"insufficient_quota","code":14018}}`

func TestPluginAccountOutOfCreditReachesClient(t *testing.T) {
	bun := testenv.Bun(t)
	for _, routing := range []string{provider.Ordered, ""} {
		t.Run(cmp.Or(routing, "quota first"), func(t *testing.T) {
			fresh(t)
			t.Setenv("MAGPIE_BUN", bun)
			t.Setenv("FAKE_DEEPSEEK", "1")
			t.Cleanup(plugin.Settle)
			routes.Forget(provider.AutoGroupID("fake-1"))
			var spent, down atomic.Bool
			var wbAsked, otherAsked atomic.Int32
			up := testenv.FakeVendor(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				wbAsked.Add(1)
				if spent.Load() {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					io.WriteString(w, wbPackageSpent)
					return
				}
				streamed(w, r)
			}))
			defer up.Close()
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
			if _, err := plugin.Add(ctx, abs); err != nil {
				t.Fatal(err)
			}
			if _, err := plugin.Providers(ctx); err != nil {
				t.Fatal(err)
			}
			if _, err := plugin.APIKey(ctx, "fakeco", 0, nil, "k1", plugin.NewAccount); err != nil {
				t.Fatal(err)
			}

			serveOn(t, "other", "sk-other", []string{"fake-1"}, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				otherAsked.Add(1)
				if down.Load() {
					http.Error(w, `{"error":{"message":"upstream unavailable"}}`, http.StatusBadGateway)
					return
				}
				time.Sleep(20 * time.Millisecond)
				streamed(w, r)
			}))
			on := true
			if err := provider.ConfigureGroup(provider.AutoGroupID("fake-1"), []string{"fakeco/fake-1", "other/fake-1"}, &routing, &on); err != nil {
				t.Fatal(err)
			}
			s := New()
			n := 0
			ask := func(want int) {
				t.Helper()
				n++
				code, body := postAs(t, s, "", fmt.Sprintf(`{"model":"auto/fake-1","stream":true,"messages":[{"role":"user","content":"q %d"}]}`, n))
				if code != want || (want == 429 && (!strings.Contains(body, "insufficient_quota") || !strings.Contains(body, "14018"))) {
					t.Fatalf("request %d: got %d %s, want %d", n, code, body, want)
				}
				if a, b := wbAsked.Load(), otherAsked.Load(); int(a) != n || b != 0 {
					t.Fatalf("request %d: %d calls to original account and %d to other provider", n, a, b)
				}
				restsNobody(t, "fakeco")
			}
			for range 3 {
				ask(http.StatusOK)
			}
			spent.Store(true)
			ask(http.StatusTooManyRequests)
			down.Store(true)
			for range 5 {
				ask(http.StatusTooManyRequests)
			}
			spent.Store(false)
			ask(http.StatusOK)
		})
	}
}
