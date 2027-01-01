package gateway

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/yetone/magpie/internal/access"
	"github.com/yetone/magpie/internal/budget"
	"github.com/yetone/magpie/internal/provider"
	"github.com/yetone/magpie/internal/settings"
)

type realtimeKeyCheckWriter struct {
	http.ResponseWriter
}

func (w realtimeKeyCheckWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	// Change the next session's interval during this session's upgrade,
	// before its key-check goroutine can start
	realtimeKeyCheck = time.Hour
	return w.ResponseWriter.(http.Hijacker).Hijack()
}

func TestRealtimeKeyCheckCapturedBeforeUpgrade(t *testing.T) {
	was := realtimeKeyCheck
	realtimeKeyCheck = 20 * time.Millisecond
	t.Cleanup(func() { realtimeKeyCheck = was })
	u, _, ts := rtServe(t)
	t.Setenv("MAGPIE_ADDR", "")
	t.Setenv("MAGPIE_PUBLIC_URL", "")
	keys, secrets := newCaller(t, "Revoked")
	front := ts.Config.Handler
	upgrade := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		front.ServeHTTP(realtimeKeyCheckWriter{w}, r)
	}))
	t.Cleanup(upgrade.Close)
	h := http.Header{"X-Test-Remote": {"192.168.1.9:5000"}, "Authorization": {"Bearer " + secrets[0]}}
	c, resp, err := rtDial(t, upgrade, "/v1/realtime?model=plan/qwen-audio-3.0-realtime-plus", h)
	if err != nil {
		t.Fatalf("open session: %v %v", err, resp)
	}
	if _, err := access.Update("off-key", access.Change{Key: keys[0].ID}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err = c.Read(ctx)
	if st := websocket.CloseStatus(err); st != websocket.StatusPolicyViolation {
		t.Fatalf("revoked key's session used the interval changed during its upgrade: %v (%d)", err, st)
	}
	rtClosed(t, u)
}

func TestRealtimeRechecksAccess(t *testing.T) {
	was := realtimeKeyCheck
	realtimeKeyCheck = 20 * time.Millisecond
	t.Cleanup(func() { realtimeKeyCheck = was })
	for _, tc := range []struct {
		name   string
		action string
		change access.Change
		status int
	}{
		{"sharing off", "", access.Change{}, 403},
		{"address removed", "", access.Change{}, 403},
		{"read only", "access-key", access.Change{ReadOnly: true}, 403},
		{"models off", "models-key", access.Change{Models: []string{access.NoModels}}, 403},
		{"other model only", "models-key", access.Change{Models: []string{"plan/*"}}, 403},
		{"account excluded", "accounts-key", access.Change{Accounts: []string{"oa/!" + provider.KeyID("sk-sp-k")}}, 403},
		{"new budget spent", "limit-key", access.Change{Limit: &access.Limit{Period: "day", Tokens: 50}}, 429},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pinLimitClock(t)
			budget.Forget()
			t.Setenv(AllowIPsEnv, "")
			t.Setenv("MAGPIE_ADDR", "")
			t.Setenv("MAGPIE_PUBLIC_URL", "")
			u, _, ts := rtServe(t)
			keys, secrets := newCaller(t, "Voice")
			const path = "/v1/realtime?model=oa/gpt-realtime"
			h := http.Header{"X-Test-Remote": {"203.0.113.9:5000"}, "Authorization": {"Bearer " + secrets[0]}}
			c, resp, err := rtDial(t, ts, path, h)
			if err != nil {
				t.Fatalf("open session: %v %v", err, resp)
			}
			rtSend(t, c, websocket.MessageText, `{"type":"response.create"}`)
			rtRead(t, c)
			if _, b := rtRead(t, c); !strings.Contains(b, "response.done") {
				t.Fatalf("before change: %s", b)
			}
			switch tc.name {
			case "sharing off":
				err = settings.Edit(func(s *settings.Settings) error { s.LAN = false; return nil })
			case "address removed":
				err = settings.Edit(func(s *settings.Settings) error { s.AllowIPs = []string{"192.0.2.0/24"}; return nil })
			default:
				tc.change.Key = keys[0].ID
				_, err = access.Update(tc.action, tc.change)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, resp, err := rtDial(t, ts, path, h); err == nil || resp == nil || resp.StatusCode != tc.status {
				t.Fatalf("new session after change: %v %v", resp, err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()
			_, _, err = c.Read(ctx)
			if websocket.CloseStatus(err) != websocket.StatusPolicyViolation {
				t.Fatalf("existing session outlived access: %v", err)
			}
			if code := rtClosed(t, u); code != websocket.StatusPolicyViolation {
				t.Errorf("upstream close = %v", code)
			}
		})
	}
}
