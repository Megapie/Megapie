package provider

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/agentenv"
	"github.com/yetone/magpie/internal/netproxy"
)

type viaTrip struct {
	mu     sync.Mutex
	got    map[string][]string
	answer func(*http.Request) (int, string)
}

func (v *viaTrip) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		io.Copy(io.Discard, r.Body)
		r.Body.Close()
	}
	code, body := http.StatusNotFound, `{}`
	if v.answer != nil {
		code, body = v.answer(r)
	}
	at := r.URL.Host + r.URL.Path + " " + r.Header.Get("Authorization")
	via, err := netproxy.Func(r)
	if err != nil {
		return nil, err
	}
	v.mu.Lock()
	v.got[at] = append(v.got[at], fmt.Sprint(via))
	v.mu.Unlock()
	return &http.Response{StatusCode: code, Status: http.StatusText(code), Proto: "HTTP/1.1", ProtoMajor: 1, ProtoMinor: 1,
		Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
}

// recordVia puts a viaTrip in front of http.DefaultClient for the test.
func recordVia(t *testing.T, answer func(*http.Request) (int, string)) *viaTrip {
	t.Helper()
	useSystemProxy(t, systemProxyAddress)
	v := &viaTrip{got: map[string][]string{}, answer: answer}
	old := http.DefaultClient.Transport
	http.DefaultClient.Transport = v
	t.Cleanup(func() { http.DefaultClient.Transport = old })
	return v
}

// sent says through which proxies the requests to at (as viaTrip notes
// them) went, each once; it fails when none was sent.
func (v *viaTrip) sent(t *testing.T, at string) []string {
	t.Helper()
	v.mu.Lock()
	defer v.mu.Unlock()
	got, ok := v.got[at]
	if !ok {
		var asked []string
		for k := range v.got {
			asked = append(asked, k)
		}
		slices.Sort(asked)
		t.Fatalf("nothing asked of %q; asked %q", at, asked)
	}
	out := slices.Clone(got)
	slices.Sort(out)
	return slices.Compact(out)
}

func (v *viaTrip) reset() {
	v.mu.Lock()
	v.got = map[string][]string{}
	v.mu.Unlock()
}

const systemProxyAddress = "http://127.0.0.1:3100"

func TestEachKeysListUsesSystemProxy(t *testing.T) {
	prefillHome(t)
	v := recordVia(t, func(r *http.Request) (int, string) {
		if strings.HasSuffix(r.URL.Path, "/models") {
			if r.Header.Get("Authorization") == "Bearer sk-b" {
				return 200, `{"data":[{"id":"gpt-5.5"}]}`
			}
			return 200, `{"data":[{"id":"gpt-5.5"},{"id":"deepseek-v4"}]}`
		}
		return 404, `{}`
	})
	if err := Save(Provider{ID: "relay", Name: "Relay", Chat: "https://relay.example/v1", Key: "sk-a",
		Keys: []KeyAccount{{Key: "sk-b"}},
	}); err != nil {
		t.Fatal(err)
	}
	// added: each new key asked for its own list
	if n := PrefillNewKeys(context.Background(), map[string]map[string]bool{"relay": {}}, "relay"); n != 1 {
		t.Fatalf("%d keys given a list, want sk-b's", n)
	}
	if got := v.sent(t, "relay.example/v1/models Bearer sk-b"); !slices.Equal(got, []string{systemProxyAddress}) {
		t.Errorf("a new key: sk-b's list went through %q, want %q", got, systemProxyAddress)
	}

	v.reset()
	p, _ := Find("relay")
	if _, err := p.Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := v.sent(t, "relay.example/v1/models Bearer sk-a"); !slices.Equal(got, []string{systemProxyAddress}) {
		t.Errorf("Fetch: sk-a's list went through %q, want %q", got, systemProxyAddress)
	}
	if got := v.sent(t, "relay.example/v1/models Bearer sk-b"); !slices.Equal(got, []string{systemProxyAddress}) {
		t.Errorf("Fetch: sk-b's list went through %q, want %q", got, systemProxyAddress)
	}
}

func TestStepPlanCardUsesSystemProxy(t *testing.T) {
	p := stepfunOn("stepfun", "StepFun", "ai")
	p.Key, p.Keys = "sf-a", []KeyAccount{{Key: "sf-b"}}
	stepfunHome(t, p)
	v := recordVia(t, nil) // 404: StepFun didn't tell the key its plan
	stepPlanQuotas(context.Background())
	if got := v.sent(t, "api.stepfun.ai/step_plan/v1/usage Bearer sf-a"); !slices.Equal(got, []string{systemProxyAddress}) {
		t.Errorf("sf-a's plan went through %q, want %q", got, systemProxyAddress)
	}
	if got := v.sent(t, "api.stepfun.ai/step_plan/v1/usage Bearer sf-b"); !slices.Equal(got, []string{systemProxyAddress}) {
		t.Errorf("sf-b's plan went through %q, want %q", got, systemProxyAddress)
	}
}

func TestGLMPlanTermUsesSystemProxy(t *testing.T) {
	isolate(t)
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("USERPROFILE", h)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(h, ".config"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(h, ".cache"))
	t.Setenv("PATH", h)
	for _, e := range agentenv.Vars {
		t.Setenv(e, "")
	}
	forgetZhipuFound(t)
	forgetPlanQuotas()
	t.Cleanup(forgetPlanQuotas)
	v := recordVia(t, func(r *http.Request) (int, string) {
		switch r.URL.Path {
		case "/api/monitor/usage/quota/limit":
			if r.URL.Query().Get("type") == "2" {
				return 200, `{"code":500,"msg":"no team","success":false}`
			}
			return 200, `{"success":true,"data":{"level":"pro","limits":[{"type":"TOKENS_LIMIT","unit":3,"number":5,"percentage":20,"nextResetTime":4102444800000}]}}`
		case "/api/biz/subscription/list":
			return 200, `{"code":200,"success":true,"data":[{"productName":"GLM Coding Pro","status":"VALID","autoRenew":1,"nextRenewTime":"2026-10-18 10:00:00"}]}`
		}
		return 404, `{}`
	})
	if err := Save(Provider{ID: "glm", Name: "GLM", Chat: "https://open.bigmodel.cn/api/coding/paas/v4", Key: "glm-a", KeyName: "work",
		Keys: []KeyAccount{{Key: "glm-b", Name: "home"}},
	}); err != nil {
		t.Fatal(err)
	}
	PlanQuotas(context.Background())
	for key, want := range map[string]string{"glm-a": systemProxyAddress, "glm-b": systemProxyAddress} {
		for _, path := range []string{"/api/monitor/usage/quota/limit", "/api/biz/subscription/list", "/api/biz/customer-package-reset/list"} {
			if got := v.sent(t, "open.bigmodel.cn"+path+" "+key); !slices.Equal(got, []string{want}) {
				t.Errorf("%s's %s went through %q, want %q", key, path, got, want)
			}
		}
	}
}

// codexTokenAt answers ChatGPT's token endpoint, at a name no request
// reaches, with a fresh access token.
func codexTokenAt(t *testing.T) *viaTrip {
	t.Helper()
	t.Cleanup(CodexTokenURLForTest("https://auth.openai.example/oauth/token"))
	return recordVia(t, func(r *http.Request) (int, string) {
		if r.URL.Host == "auth.openai.example" {
			return 200, `{"access_token":"` + fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix())}) + `","refresh_token":"r-next"}`
		}
		return 404, `{}`
	})
}

func TestKeepAliveRefreshUsesSystemProxy(t *testing.T) {
	home := signIn(t)
	rememberLogins(true) // me@ saved…
	codexSignIn(t, home, "work@example.com", "r-work")
	rememberLogins(true) // …and codex is on work@ now
	v := codexTokenAt(t)
	if rs := RenewLogins(context.Background(), 0); len(rs) != 1 || !rs[0].Renewed {
		t.Fatalf("renew: %+v", rs)
	}
	if got := v.sent(t, "auth.openai.example/oauth/token "); !slices.Equal(got, []string{systemProxyAddress}) {
		t.Errorf("me@'s refresh went through %q, want %q", got, systemProxyAddress)
	}
}

func TestSignedInCodexTokenUsesSystemProxy(t *testing.T) {
	home := signIn(t)
	writeFile(t, filepath.Join(home, ".codex", "auth.json"), map[string]any{
		"auth_mode": "chatgpt",
		"tokens": map[string]any{
			"id_token":      fakeJWT(map[string]any{"email": "me@example.com", "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "pro", "chatgpt_account_id": "acct-1"}}),
			"access_token":  fakeJWT(map[string]any{"exp": float64(time.Now().Add(-time.Minute).Unix())}),
			"refresh_token": "r", "account_id": "acct-1",
		},
	})
	rememberLogins(true)
	v := codexTokenAt(t)
	who, tok, _, err := codexUserToken(context.Background(), "")
	if err != nil || who != "me@example.com" || tok == "" {
		t.Fatalf("signed in as %q (%q): %v", who, tok, err)
	}
	if got := v.sent(t, "auth.openai.example/oauth/token "); !slices.Equal(got, []string{systemProxyAddress}) {
		t.Errorf("the signed-in account's refresh went through %q, want %q", got, systemProxyAddress)
	}
}
