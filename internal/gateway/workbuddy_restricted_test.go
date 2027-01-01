package gateway

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/plugin"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/testenv"
)

// wbRestrictedBody is WorkBuddy's 403 for an account it restricted, byte
// for byte as #1849 gives it.
const wbRestrictedBody = `{"code":11140,"msg":"request illegal",
 "displayMsg":{"en":"Your account has been restricted due to unusual activity",
               "zh":"账号存在异常行为，已被限制使用","zh-hant":"帳號存在異常行為，已被限制使用"},
 "displayTips":{"en":"We detected unusual activity on this account. Submit feedback to appeal this restriction",
                "zh":"系统检测到该账号存在异常使用行为，如需申诉请提交反馈"},
 "actions":["EDIT_INPUT","SUBMIT_FEEDBACK"]}`

// restedFor is how long r rests from when it was decided.
func restedFor(r Rest, from time.Time) time.Duration { return r.Until.Sub(from) }

// Another vendor's code 11140, and WorkBuddy's other refusals, aren't an
// account restricted: a key's 403 with code 11140 rests as any failure
// does, and WorkBuddy's 11128 "unapproved channel" (#182) still rests
// nobody, as the agent's prompt is at fault.
func TestOnlyWorkBuddyRestrictedRestsAsRestricted(t *testing.T) {
	fresh(t)
	other := candidate{p: provider.Provider{ID: "acme", Name: "Acme"}, model: "m", rest: "acme"}
	for _, body := range []string{
		`{"code":11140,"msg":"request illegal"}`,
		`{"error":{"code":11140,"message":"forbidden"}}`,
		`{"error":{"message":"Acme: request illegal","type":"permission_error"},"type":"error"}`,
	} {
		text := readError([]byte(body))
		if f := text.failureOf(&other, 403); f == failRestricted {
			t.Fatalf("another vendor's %s read as restricted", body)
		}
		checkErrorOutput(t, 403, []byte(body))
	}
	// another plugin's account (fakeco) with WorkBuddy's own body is that
	// vendor's answer too
	if (&provider.Provider{ID: "fakeco", Account: &provider.Account{Agent: "plugin"}}).AccountRestricted(403, wordsOf([]byte(wbRestrictedBody))) {
		t.Fatal("a non-WorkBuddy account's 11140 read as restricted")
	}

	wb := provider.Provider{ID: provider.WorkBuddyAIID, Account: &provider.Account{Agent: provider.WorkBuddyAIID, User: "u1"}}
	for _, body := range []string{
		`{"code":11128,"msg":"Illegal API invocation from an unapproved channel"}`,
		`{"code":14018,"msg":"Credits exhausted. Please visit the link to purchase."}`,
		`{"code":111400,"msg":"something else"}`,
	} {
		text := readError([]byte(body))
		if wb.AccountRestricted(403, text.words) || wb.AccountRestricted(400, text.words) {
			t.Fatalf("WorkBuddy's %s read as restricted", body)
		}
	}
	// 11128 is still the agent's prompt, which rests nobody
	if !promptRefused(400, []byte(`{"code":11128,"msg":"Illegal API invocation from an unapproved channel"}`)) {
		t.Fatal("11128 no longer read as the agent's prompt turned away")
	}
	// an answer that went through is nobody's refusal
	if wb.AccountRestricted(200, wordsOf([]byte(wbRestrictedBody))) {
		t.Fatal("a 200 read as restricted")
	}
}

func TestPluginRestrictedRefusalStaysOnSelectedAccount(t *testing.T) {
	bun := testenv.Bun(t)
	for _, tc := range []struct {
		name, body, why string
	}{
		{"WorkBuddy plugin's words", `{"error":{"message":"request illegal — ` + provider.WBRestrictedHint + `","type":"permission_error","code":11140}}`, failRestricted},
		{"another vendor's 11140", wbRestrictedBody, failOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fresh(t)
			t.Setenv("MAGPIE_BUN", bun)
			t.Cleanup(plugin.Settle)
			var mu sync.Mutex
			var tried []string
			up := testenv.FakeVendor(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.ReadAll(r.Body)
				who := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer fresh-r-")
				mu.Lock()
				tried = append(tried, who)
				mu.Unlock()
				if who == "a" {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(403)
					fmt.Fprint(w, tc.body)
					return
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{"role":"assistant","content":"from `+who+`"},"finish_reason":null}]}`+"\n\n")
				fmt.Fprint(w, `data: {"id":"c","object":"chat.completion.chunk","model":"fake-1","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
			}))
			defer up.Close()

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
			if _, err := plugin.Providers(ctx); err != nil {
				t.Fatal(err)
			}
			if err := provider.SwitchLogin("fakeco", "a@fake"); err != nil {
				t.Fatal(err)
			}
			s := New()
			for turn := 1; turn <= 2; turn++ {
				code, body := postAs(t, s, "", `{"model":"fakeco/fake-1","messages":[{"role":"user","content":"hi"}]}`)
				checkReply(t, code, body, 403, "11140")
				if tc.why == failRestricted && !strings.Contains(body, provider.WBRestrictedHint) {
					t.Errorf("hint missing: %s", body)
				}
				r := lastRoute(s)
				mu.Lock()
				first := strings.Join(tried, ",")
				tried = nil
				mu.Unlock()
				if first != "a" || len(r.Tries) != 1 || r.Tries[0].Fail != tc.why || r.Tries[0].Rest != nil {
					t.Fatalf("turn %d sent to %s: %+v", turn, first, r.Tries)
				}
				restsNobody(t, "fakeco")
			}
		})
	}
}
