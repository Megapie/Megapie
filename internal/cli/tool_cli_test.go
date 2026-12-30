package cli

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/gateway"
	"github.com/yetone/magpie/internal/settings"
)

func TestSettingsToolsThroughGateway(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("XDG_CACHE_HOME", home)
	gw := httptest.NewServer(gateway.New().Handler())
	t.Cleanup(gw.Close)
	t.Setenv("MAGPIE_GATEWAY", gw.URL)
	out, err := runOut(t, "tools")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"get_config", "list_settings", "set_setting", "list_models", "set_agent_model"} {
		if !strings.Contains(out, name) {
			t.Errorf("missing %s in %s", name, out)
		}
	}
	for _, name := range []string{"generate_image", "generate_video", "analyze_image", "read_video", "memory_save", "list_channels"} {
		if strings.Contains(out, name) {
			t.Errorf("still listed %s", name)
		}
		if _, err := runOut(t, "tool", name); err == nil {
			t.Errorf("accepted %s", name)
		}
	}
	if _, err := runOut(t, "tool", "set_setting", "--key", "retryAfterCap", "--value", "30"); err != nil || retryAfterCap() != 30 {
		t.Fatalf("set_setting: %v, Retry-After cap %d", err, retryAfterCap())
	}
	for _, args := range [][]string{{"set_setting", "--key", "imageGen", "--value", "off"}, {"set_setting", "--wrong", "x"}, {"set_setting", "--key", "retryAfterCap"}} {
		if _, err := runOut(t, append([]string{"tool"}, args...)...); err == nil {
			t.Errorf("accepted %v", args)
		}
	}
	if retryAfterCap() != 30 {
		t.Fatal("rejected call changed settings")
	}
}

func TestToolHelpCallsNothing(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Errorf("help called %s", r.URL.Path) }))
	defer srv.Close()
	t.Setenv("MAGPIE_GATEWAY", srv.URL)
	for _, args := range [][]string{{"tool", "list_settings", "--help"}, {"tool", "-h"}, {"tools", "--help"}, {"tool", "help"}} {
		out, err := runOut(t, args...)
		if err != nil || !strings.Contains(out, "megapie tool <name>") || strings.Contains(out, "generate_image") {
			t.Fatalf("%v: %v %s", args, err, out)
		}
	}
}

func TestToolSaysMagpieIsntRunning(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	t.Setenv("MAGPIE_GATEWAY", "http://"+addr)
	for _, args := range [][]string{{"tools"}, {"tool", "list_models"}} {
		if _, err := runOut(t, args...); err == nil || !strings.Contains(err.Error(), "MegaPie isn't running at http://"+addr) {
			t.Fatalf("MegaPie %s: %v", strings.Join(args, " "), err)
		}
	}
}

func TestToolSendsTheSharingKeyBeyondLoopback(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	t.Setenv("MAGPIE_ADDR", "192.0.2.1:3425") // the gateway pinned to that address
	if err := access.ConfigureLAN(true, false); err != nil {
		t.Fatal(err)
	}
	key := access.LANSecret()
	if key == "" {
		t.Fatal("no sharing key made")
	}
	var got string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		io.WriteString(w, `{}`)
	}))
	defer up.Close()
	to := strings.TrimPrefix(up.URL, "http://")
	client := &http.Client{Transport: toolTrip(func(r *http.Request) (*http.Response, error) {
		r.URL.Host = to
		return http.DefaultTransport.RoundTrip(r)
	})}
	for base, want := range map[string]string{
		"http://192.0.2.1:3425": "Bearer " + key, "http://127.0.0.1:3425": "Bearer " + gateway.Token,
		// MAGPIE_GATEWAY naming another computer: never this magpie's key
		"http://198.51.100.7:3425": "Bearer " + gateway.Token, "http://friend.example:3425": "Bearer " + gateway.Token,
	} {
		got = ""
		res, err := (&toolGateway{base: base, client: client}).do(http.MethodPost, gateway.SettingsMCPPath, []byte(`{}`))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if got != want {
			t.Errorf("%s: sent %q, want %q", base, got, want)
		}
	}
}

type toolTrip func(*http.Request) (*http.Response, error)

func (f toolTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// retryAfterCap is the setting as saved, -1 when unset.
func retryAfterCap() int {
	if n := settings.Load().RetryAfterCap; n != nil {
		return *n
	}
	return -1
}
