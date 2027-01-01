package gateway

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

func oldStreamSetting(t *testing.T) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(settings.Path()), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings.Path(), []byte(`{"keepHeldAfter":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	watchFast(t)
}

func watchFast(t *testing.T) {
	t.Helper()
	old := watchEvery
	watchEvery = 20 * time.Millisecond
	t.Cleanup(func() { watchEvery = old })
}

func TestSlowStreamKeepsHTTPError(t *testing.T) {
	fresh(t)
	oldStreamSetting(t)
	const raw = `{"error":{"code":"rate_limit_exceeded","message":"slow down"}}`
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		time.Sleep(1250 * time.Millisecond)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Retry-After", "37")
		w.Header().Set("X-Request-Id", "slow-429")
		w.WriteHeader(http.StatusTooManyRequests)
		io.WriteString(w, raw)
	}))
	t.Cleanup(up.Close)
	if err := provider.Save(provider.Provider{ID: "relay", Name: "Relay", Key: "k", Models: []string{"gpt-test"}, Responses: up.URL + "/v1"}); err != nil {
		t.Fatal(err)
	}
	gw := httptest.NewServer(New().Handler())
	t.Cleanup(gw.Close)
	resp, err := http.Post(gw.URL+"/v1/responses", "application/json", strings.NewReader(`{"model":"relay/gpt-test","stream":true,"input":"hi"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "37" || resp.Header.Get("X-Request-Id") != "slow-429" || string(body) != raw {
		t.Fatalf("got %d %v %q", resp.StatusCode, resp.Header, body)
	}
}

func TestSlowGroupQuotaCanStillSwitchOnce(t *testing.T) {
	b := quotaAccounts(t, func(account string, n int) reply {
		if account == "1" {
			time.Sleep(1250 * time.Millisecond)
			return reply{429, "application/json", backendOut}
		}
		return reply{503, "application/json", backend500}
	})
	oldStreamSetting(t)
	r := turnAs(New(), true, "auto/gpt-5.5")
	if got := b.got(); got != "1 2" || r.Code != 503 || !strings.Contains(r.Body.String(), "server_error") || strings.Contains(r.Body.String(), ": keepalive") {
		t.Errorf("accounts %q, got %d %s", got, r.Code, r.Body)
	}
}
