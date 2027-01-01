package provider

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/settings"
	"github.com/yetone/magpie/internal/testenv"
)

func useSystemProxy(t *testing.T, addr string) {
	t.Helper()
	s := settings.Load()
	s.Proxy = ""
	if addr == "direct" {
		s.Proxy = "direct"
		addr = ""
	}
	if err := settings.Save(s); err != nil {
		t.Fatal(err)
	}
	// net/http caches HTTP_PROXY and HTTPS_PROXY on its first call (internal/testenv.ClearProxy).
	if _, err := http.ProxyFromEnvironment(httptest.NewRequest("GET", "http://example.invalid", nil)); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"ALL_PROXY", "all_proxy", "HTTPS_PROXY", "https_proxy", "HTTP_PROXY", "http_proxy"} {
		t.Setenv(k, addr)
	}
	t.Setenv("NO_PROXY", "127.0.0.1,localhost")
	t.Setenv("no_proxy", "127.0.0.1,localhost")
}

// codexVendorProxy is a proxy that answers Codex's token exchange itself,
// as OpenAI would, the code naming the account; it tells what it was
// asked.
func codexVendorProxy(t *testing.T) (*httptest.Server, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.String())
		mu.Unlock()
		r.ParseForm()
		user := r.Form.Get("code") + "@example.com"
		json.NewEncoder(w).Encode(map[string]any{
			"id_token": fakeJWT(map[string]any{"email": user,
				"https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "plus", "chatgpt_account_id": "acct-" + user}}),
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}),
			"refresh_token": "r-" + user,
		})
	}))
	t.Cleanup(srv.Close)
	return srv, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(seen)
	}
}

func TestSignInUsesSystemProxy(t *testing.T) {
	claudeHome(t)
	dialed := dialsOut(t)
	sub, subSaw := codexVendorProxy(t)
	oldTok, oldAddr := codexTokenURL, codexCallbackAddr
	t.Cleanup(func() { codexTokenURL, codexCallbackAddr = oldTok, oldAddr })
	codexTokenURL = "http://auth.openai.invalid/oauth/token"
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	codexCallbackAddr = ln.Addr().String()
	ln.Close()
	const token = "http://auth.openai.invalid/oauth/token"

	signIn := func(code string) {
		t.Helper()
		st, err := StartSignIn("codex")
		if err != nil {
			t.Fatal(err)
		}
		finishInBrowser(t, st, code)
		if st = waitDone(t, st.ID); st.State != "done" || st.User != code+"@example.com" || st.Error != "" {
			t.Fatalf("state %+v", st)
		}
		time.Sleep(1200 * time.Millisecond) // the callback port is let go
	}
	useSystemProxy(t, sub.URL)
	signIn("a")
	signIn("b")
	if got := subSaw(); !slices.Equal(got, []string{token, token}) {
		t.Fatalf("system proxy saw %q", got)
	}
	if d := dialed(); len(d) != 0 {
		t.Fatalf("dialed %v past the proxy", d)
	}

}

func TestDeviceSignInUsesSystemProxy(t *testing.T) {
	signIn(t)
	dialed := dialsOut(t)
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path)
		mu.Unlock()
		switch r.URL.Path {
		case "/login/device/code":
			json.NewEncoder(w).Encode(map[string]any{"device_code": "dc", "user_code": "ABCD-1234", "verification_uri": "https://github.com/login/device", "interval": 0})
		case "/login/oauth/access_token":
			json.NewEncoder(w).Encode(map[string]any{"access_token": "gho_p"})
		case "/user":
			json.NewEncoder(w).Encode(map[string]any{"login": "proxied"})
		case "/copilot_internal/user":
			json.NewEncoder(w).Encode(map[string]any{"copilot_plan": "individual"})
		default:
			w.WriteHeader(404)
		}
	}))
	t.Cleanup(proxy.Close)
	const gh = "http://github.invalid"
	oldDev, oldTok, oldCU, oldGU := gitHubDeviceURL, gitHubTokenURL, CopilotUserURL, GitHubUserURL
	gitHubDeviceURL, gitHubTokenURL = gh+"/login/device/code", gh+"/login/oauth/access_token"
	CopilotUserURL, GitHubUserURL = gh+"/copilot_internal/user", gh+"/user"
	t.Cleanup(func() { gitHubDeviceURL, gitHubTokenURL, CopilotUserURL, GitHubUserURL = oldDev, oldTok, oldCU, oldGU })
	useSystemProxy(t, proxy.URL)

	st, err := StartSignIn("copilot")
	if err != nil {
		t.Fatal(err)
	}
	if st = waitDone(t, st.ID); st.State != "done" || st.User != "proxied" {
		t.Fatalf("state %+v", st)
	}
	mu.Lock()
	got := slices.Clone(seen)
	mu.Unlock()
	if len(got) < 3 || got[0] != "/login/device/code" || !slices.Contains(got, "/login/oauth/access_token") || !slices.Contains(got, "/user") {
		t.Fatalf("the system proxy saw %q", got)
	}
	if d := dialed(); len(d) != 0 {
		t.Fatalf("dialed %v past the proxy", d)
	}
}

func TestPluginSignInUsesSystemProxy(t *testing.T) {
	bun := testenv.Bun(t)
	claudeHome(t)
	t.Setenv("MAGPIE_BUN", bun)
	t.Setenv("FAKE_SIGNIN", "http://vendor.invalid/signin")
	t.Cleanup(plugin.Settle)
	var mu sync.Mutex
	var seen []string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.String())
		mu.Unlock()
	}))
	t.Cleanup(proxy.Close)
	useSystemProxy(t, proxy.URL)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	abs, _ := filepath.Abs("../plugin/testdata/fake/index.js")
	if _, err := plugin.Add(ctx, abs); err != nil {
		t.Fatal(err)
	}
	if _, err := plugin.Providers(ctx); err != nil {
		t.Fatal(err)
	}
	st, err := StartPluginSignIn("fakeco", 1, map[string]string{"where": "home"})
	if err != nil {
		t.Fatalf("StartPluginSignIn = %+v, %v", st, err)
	}
	if err := SubmitSignInCallback(st.ID, "good"); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(seen, []string{"http://vendor.invalid/signin/device", "http://vendor.invalid/signin/token"}) {
		t.Fatalf("the system proxy saw %q", seen)
	}
}

func TestClaudeSignInUsesSystemProxy(t *testing.T) {
	claudeHome(t)
	noAnthropic(t)
	exe := fakeClaudeLogin(t, fakeClaudeAccount{email: "p@example.com", name: "P", plan: "max", refresh: "sk-ant-ort01-p"}, "", true)
	useSystemProxy(t, "http://127.0.0.1:9")
	st, err := StartSignIn("claude")
	if err != nil {
		t.Fatal(err)
	}
	finishInBrowser(t, st, "the-code")
	if st = waitDone(t, st.ID); st.State != "done" {
		t.Fatalf("state %+v", st)
	}
	b, _ := os.ReadFile(filepath.Join(filepath.Dir(exe), "login-proxy"))
	if strings.TrimRight(string(b), "/") != "http://127.0.0.1:9" {
		t.Fatalf("claude auth login ran with HTTPS_PROXY=%q", b)
	}
}

// A Claude subscription behind a socks5:// proxy (#2651): Claude Code is
// built with Bun, which takes only http:// and https:// proxies and failed
// as UnsupportedProxyProtocol, so its sign-in, and the auth status read
// after it, are given magpie's HTTP bridge to the SOCKS proxy.
func TestClaudeSignInBridgesASOCKSProxy(t *testing.T) {
	claudeHome(t)
	noAnthropic(t)
	exe := fakeClaudeLogin(t, fakeClaudeAccount{email: "s@example.com", name: "S", plan: "max", refresh: "sk-ant-ort01-s"}, "", true)
	useSystemProxy(t, "socks5://127.0.0.1:1")
	st, err := StartSignIn("claude")
	if err != nil {
		t.Fatal(err)
	}
	finishInBrowser(t, st, "the-code")
	if st = waitDone(t, st.ID); st.State != "done" {
		t.Fatalf("state %+v", st)
	}
	for _, f := range []string{"login-proxy", "status-proxy"} {
		b, _ := os.ReadFile(filepath.Join(filepath.Dir(exe), f))
		if !strings.HasPrefix(string(b), "http://127.0.0.1:") {
			t.Fatalf("%s: Claude Code ran with HTTPS_PROXY=%q", f, b)
		}
	}
}

func TestChatGPTSignOutUsesSystemProxy(t *testing.T) {
	claudeHome(t)
	f := newFakeOpenAI(t)
	if done := signInVia(t, f, "oaiapp_123", same); done.State != "done" || done.User != "me@example.com" {
		t.Fatalf("sign-in ended %+v", done)
	}
	dialed := dialsOut(t)
	var mu sync.Mutex
	var seen []string
	record := func(who string) *httptest.Server {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			mu.Lock()
			seen = append(seen, who+" "+r.URL.String())
			mu.Unlock()
			if r.URL.Path == "/.well-known/openid-configuration" {
				json.NewEncoder(w).Encode(map[string]any{"revocation_endpoint": "http://openai.invalid/oauth/revoke"})
			}
		}))
		t.Cleanup(srv.Close)
		return srv
	}
	own := record("own")
	useSystemProxy(t, own.URL)
	oldI := siwcIssuer
	siwcIssuer = "http://openai.invalid"
	t.Cleanup(func() { siwcIssuer = oldI })

	if err := ForgetLogin(ChatGPTAPIID, "me@example.com"); err != nil {
		t.Fatal(err)
	}
	want := []string{"own http://openai.invalid/.well-known/openid-configuration", "own http://openai.invalid/oauth/revoke"}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		mu.Lock()
		got := slices.Clone(seen)
		mu.Unlock()
		if slices.Equal(got, want) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the sign-out went through %q, dialed %v", got, dialed())
		}
	}
	if d := dialed(); len(d) != 0 {
		t.Fatalf("dialed %v past the proxy", d)
	}
}

func TestDevinCLIUsesSystemProxy(t *testing.T) {
	shellFakes(t)
	home := claudeHome(t)
	data := filepath.Join(home, "data")
	t.Setenv("XDG_DATA_HOME", data)
	os.MkdirAll(filepath.Join(data, "devin"), 0o700)
	own := string(devinCredentials("devin-session-token$own", "", "", ""))
	os.WriteFile(filepath.Join(data, "devin", "credentials.toml"), []byte(own), 0o600)
	// a CLI that notes the proxy it was run with, and says whose key is in
	// the credentials.toml of its data folder
	exe := filepath.Join(home, "devin")
	runs := filepath.Join(home, "runs")
	testenv.Program(t, exe, `#!/bin/sh
f="$XDG_DATA_HOME/devin/credentials.toml"
if grep -q own "$f" 2>/dev/null; then who=dev@example.com; else who=two@example.com; fi
echo "$who $1 $HTTPS_PROXY" >> `+runs+`
case "$1" in
models) echo '[]'; exit 0;;
esac
printf 'Logged in (via Devin).

User:
  Email:             %s

Account:
  Tier:              Devin Pro
' "$who"
`)
	fakeDevin(t, exe)
	const mine = "http://127.0.0.1:7002"
	useSystemProxy(t, mine)
	// the CLI's own account, and a second one in a home of magpie's
	two, _ := newDevinHome()
	os.WriteFile(devinCredentialsAt(two), devinCredentials("devin-session-token$two", "", "", ""), 0o600)
	writeLogins([]savedLogin{
		{Agent: "devin", User: "dev@example.com", On: true, First: true},
		{Agent: "devin", User: "two@example.com", Home: two, On: true},
	})
	ran := func() []string {
		b, _ := os.ReadFile(runs)
		os.Remove(runs)
		var out []string
		for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
			if l != "" {
				out = append(out, strings.TrimRight(l, "/"))
			}
		}
		return out
	}
	devinStatus.forget()
	ran()

	if _, err := askDevinFamiliesAt(context.Background(), two); err != nil && !strings.Contains(err.Error(), "no models") {
		t.Logf("models: %v", err)
	}
	askDevinStatusAt(context.Background(), two)
	askDevinStatusAt(context.Background(), "")
	got := ran()
	for _, want := range []string{"two@example.com models " + mine, "two@example.com auth " + mine, "dev@example.com auth " + mine} {
		if !slices.Contains(got, want) {
			t.Fatalf("ran %q, no %q", got, want)
		}
	}
}
