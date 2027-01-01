package provider

import (
	"net/http"
	"net/http/httptest"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/testenv"
)

// ccProxyEnded is Claude Code 2.1.337's last line of `auth login` when the
// proxy it was given closed the CONNECT to platform.claude.com with no
// answer, as YaCo's card said it (and as a sandboxed run of the real CLI
// through such a proxy said it).
const ccProxyEnded = "Couldn't log in: Proxy connection ended before receiving CONNECT response"

// claudeExchange puts an exchange beside the fake claude: after the
// browser is done it trades the code at platform.claude.com through
// $HTTPS_PROXY, as Claude Code does, and ends the sign-in with Claude
// Code's own line when the proxy hangs up on it.
func claudeExchange(t *testing.T, exe string) {
	t.Helper()
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("no curl to make the exchange with")
	}
	testenv.Program(t, filepath.Join(filepath.Dir(exe), "exchange"), `#!/bin/sh
unset NO_PROXY no_proxy ALL_PROXY all_proxy
curl -sS -k -o /dev/null --max-time 10 --proxytunnel -x "$HTTPS_PROXY" https://platform.claude.com/v1/oauth/token 2>/dev/null && exit 0
echo "`+ccProxyEnded+`" >&2
exit 1
`)
}

func TestClaudeSignInSaysWhichProxyHungUp(t *testing.T) {
	vendor := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	t.Cleanup(vendor.Close)
	carries := map[string]string{"platform.claude.com:443": vendor.Listener.Addr().String()}
	for _, c := range []struct {
		name  string
		socks bool
		to    map[string]string
		done  bool
	}{
		{"HTTP proxy carrying it", false, carries, true},
		{"SOCKS5 proxy carrying it", true, carries, true},
		{"HTTP proxy hanging up", false, nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			claudeHome(t)
			noAnthropic(t)
			dialed := dialsOut(t)
			exe := fakeClaudeLogin(t, fakeClaudeAccount{email: "y@example.com", name: "Y", plan: "max", refresh: "sk-ant-ort01-y"}, "", true)
			claudeExchange(t, exe)
			proxy, asked := testenv.VendorProxy(t, c.socks, c.to)
			shown := proxy
			useSystemProxy(t, proxy)
			st, err := StartSignIn("claude")
			if err != nil {
				t.Fatal(err)
			}
			finishInBrowser(t, st, "the-code")
			st = waitDone(t, st.ID)
			if got := strings.Join(asked(), " "); !strings.Contains(got, "platform.claude.com:443") {
				t.Fatalf("the exchange never asked the proxy: %q (state %+v)", got, st)
			}
			if d := dialed(); len(d) != 0 {
				t.Fatalf("dialed %v past the proxy", d)
			}
			if c.done {
				if st.State != "done" {
					t.Fatalf("state %+v", st)
				}
				return
			}
			want := ccProxyEnded + " — the proxy " + shown + " hung up when asked for platform.claude.com: it may block that site, need a login, or not be an HTTP proxy. Check your system proxy settings before signing in again"
			if st.State != "failed" || st.Error != want {
				t.Fatalf("failed with %q (%s), want %q", st.Error, st.State, want)
			}
		})
	}
}

// Claude Code's other proxy failures get their hint too, and a line about
// anything else, or one with no proxy in force, is left as said.
func TestClaudeProxySaid(t *testing.T) {
	claudeHome(t)
	const p = "http://u:secret@10.0.0.1:7890"
	for _, c := range []struct{ line, choice, want string }{
		{ccProxyEnded, p, ccProxyEnded + " — the proxy http://10.0.0.1:7890 hung up when asked for platform.claude.com: it may block that site, need a login, or not be an HTTP proxy. Check your system proxy settings before signing in again"},
		{"Couldn't log in: read ECONNRESET", p, "Couldn't log in: read ECONNRESET — the proxy http://10.0.0.1:7890 hung up when asked for platform.claude.com: it may block that site, need a login, or not be an HTTP proxy. Check your system proxy settings before signing in again"},
		{"Login failed: Socket is closed", p, "Login failed: Socket is closed — the proxy http://10.0.0.1:7890 hung up when asked for platform.claude.com: it may block that site, need a login, or not be an HTTP proxy. Check your system proxy settings before signing in again"},
		{"Couldn't log in: The socket connection was closed unexpectedly", p, "Couldn't log in: The socket connection was closed unexpectedly — the proxy http://10.0.0.1:7890 hung up when asked for platform.claude.com: it may block that site, need a login, or not be an HTTP proxy. Check your system proxy settings before signing in again"},
		{"Couldn't log in: proxy refused the connection", p, "Couldn't log in: proxy refused the connection — the proxy http://10.0.0.1:7890 refused to connect to platform.claude.com: it may block that site or need a login. Check your system proxy settings before signing in again"},
		{"Couldn't log in: Request failed with status code 400", p, "Couldn't log in: Request failed with status code 400"},
		{ccProxyEnded, "direct", ccProxyEnded},
	} {
		useSystemProxy(t, c.choice)
		if got := claudeProxySaid(c.line); got != c.want {
			t.Errorf("%q via %q:\n got %q\nwant %q", c.line, c.choice, got, c.want)
		}
		if strings.Contains(claudeProxySaid(c.line), "secret") {
			t.Errorf("%q: the proxy's password is shown", c.line)
		}
	}
}
