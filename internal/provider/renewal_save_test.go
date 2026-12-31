package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"
	"testing"
	"time"
)

// takesOnce is a token endpoint that takes each refresh token once, r1
// first, as OpenAI's and OpenCode's do. spent, when set, is called once the
// first is spent, before it is answered.
func takesOnce(t *testing.T, spent func()) (at string, sent func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	next := 1
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var in struct {
			Refresh string `json:"refresh_token"`
		}
		if json.Unmarshal(b, &in) != nil {
			form, _ := url.ParseQuery(string(b))
			in.Refresh = form.Get("refresh_token")
		}
		mu.Lock()
		got = append(got, in.Refresh)
		first, ok := len(got) == 1, in.Refresh == fmt.Sprintf("r%d", next)
		if ok {
			next++
		}
		n := next
		mu.Unlock()
		if first && spent != nil {
			spent()
		}
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			io.WriteString(w, `{"error":"invalid_grant","error_description":"Your refresh token has already been used"}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"refresh_token": fmt.Sprintf("r%d", n), "expires_in": 3600,
			"access_token": fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Hour).Unix()), "n": n}),
			"scope":        "openid " + siwcDirectScope})
	}))
	t.Cleanup(srv.Close)
	return srv.URL, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(got)
	}
}

// dueLogin is a Codex sign-in, r1 its refresh token, whose access token is
// about to run out.
func dueLogin(email string) map[string]any {
	return map[string]any{"auth_mode": "chatgpt", "tokens": map[string]any{
		"id_token":     fakeJWT(map[string]any{"email": email, "https://api.openai.com/auth": map[string]any{"chatgpt_plan_type": "plus", "chatgpt_account_id": "acct-1"}}),
		"access_token": fakeJWT(map[string]any{"exp": float64(time.Now().Add(time.Minute).Unix())}), "refresh_token": "r1", "account_id": "acct-1"}}
}

func saveDue(t *testing.T, agent, user string, auth any) {
	t.Helper()
	b, err := json.Marshal(auth)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, loginsPath(), []savedLogin{{Agent: agent, User: user, On: true, Seen: time.Now(), Auth: b}})
}

// A renewed sign-in the disk didn't take is saved at the next ask, not
// renewed again with the refresh token the vendor has spent.
func TestRenewalTheDiskRefusedIsSavedNext(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder can't be made read-only")
	}
	const user = "me@example.com"
	ctx := context.Background()
	for _, tt := range []struct {
		name string
		// start signs in at the token endpoint at, and is the file the
		// sign-in is kept in and what asks for its token.
		start func(t *testing.T, at string) (file string, ask func() error)
	}{
		{"Codex's own", func(t *testing.T, at string) (string, func() error) {
			dir := filepath.Join(signIn(t), ".codex")
			t.Cleanup(CodexTokenURLForTest(at))
			writeFile(t, filepath.Join(dir, "auth.json"), dueLogin(user))
			return filepath.Join(dir, "auth.json"), func() error { _, _, err := codexToken(ctx, dir); return err }
		}},
		{"a saved ChatGPT account", func(t *testing.T, at string) (string, func() error) {
			signIn(t)
			t.Cleanup(CodexTokenURLForTest(at))
			saveDue(t, "codex", "two@example.com", dueLogin("two@example.com"))
			return loginsPath(), func() error { _, _, err := savedLoginToken(ctx, "codex", "two@example.com"); return err }
		}},
		{"the ChatGPT API", func(t *testing.T, at string) (string, func() error) {
			signIn(t)
			t.Cleanup(SIWCForTest(at, at))
			saveDue(t, ChatGPTAPIID, user, siwcCreds{ClientID: "c", Email: user, Access: "a1", Refresh: "r1", Expires: time.Now().Add(time.Minute)})
			return loginsPath(), func() error { _, err := siwcFresh(ctx, user, false); return err }
		}},
		{"OpenCode", func(t *testing.T, at string) (string, func() error) {
			signIn(t)
			t.Cleanup(OpenCodeConsoleForTests(at))
			openCodeRefreshFailed = time.Time{}
			saveTestOpenCodeAccount(t, openCodeAccount{Access: "a1", Refresh: "r1", Expires: time.Now().Add(time.Minute).UnixMilli()})
			return openCodeAccountPath(), func() error { _, err := openCodeRefresh(ctx, "a1"); return err }
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			at, sent := takesOnce(t, nil)
			file, ask := tt.start(t, at)
			dir := filepath.Dir(file)
			if err := os.Chmod(dir, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(dir, 0o700) })
			_ = ask()
			if !slices.Equal(sent(), []string{"r1"}) || slices.Contains(refreshTokensIn(t, file), "r2") {
				t.Fatalf("not a renewal the disk refused: sent %v, kept %v", sent(), refreshTokensIn(t, file))
			}
			if err := os.Chmod(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := ask(); err != nil {
				t.Errorf("the disk takes writes again, and the account is signed out: %v", err)
			}
			if !slices.Equal(sent(), []string{"r1"}) || !slices.Contains(refreshTokensIn(t, file), "r2") {
				t.Errorf("sent %v, kept %v; want r1 sent once and r2 kept", sent(), refreshTokensIn(t, file))
			}
		})
	}
}

// refreshTokensIn is every refresh token in the JSON file.
func refreshTokensIn(t *testing.T, file string) (all []string) {
	t.Helper()
	var v any
	if err := json.Unmarshal(mustRead(t, file), &v); err != nil {
		t.Fatal(err)
	}
	var walk func(v any)
	walk = func(v any) {
		switch v := v.(type) {
		case []any:
			for _, e := range v {
				walk(e)
			}
		case map[string]any:
			for k, e := range v {
				if s, ok := e.(string); ok && (k == "refresh_token" || k == "refresh") {
					all = append(all, s)
				}
				walk(e)
			}
		}
	}
	walk(v)
	return all
}

// A request given up on while its OpenCode sign-in is renewed leaves the
// account signed in: the Console has spent the refresh token by then.
func TestOpenCodeRenewalOutlivesItsRequest(t *testing.T) {
	signIn(t)
	ctx, giveUp := context.WithCancel(context.Background())
	at, sent := takesOnce(t, giveUp)
	t.Cleanup(OpenCodeConsoleForTests(at))
	openCodeRefreshFailed = time.Time{}
	saveTestOpenCodeAccount(t, openCodeAccount{Access: "a1", Refresh: "r1", Expires: 1})
	openCodeAccountToken(ctx)
	openCodeRefreshFailed = time.Time{}
	if _, _, ok := openCodeAccountToken(context.Background()); !ok || OpenCodeAccountNow().Ended {
		t.Errorf("signed out by a request given up on; sent %v", sent())
	}
}
