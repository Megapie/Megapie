package mcpauth_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/mcpauth"
	"github.com/yetone/magpie/internal/mcpauth/mcpauthtest"
	"github.com/yetone/magpie/internal/settings"
)

type disconnectAfterRotation struct {
	base   *http.Client
	cancel context.CancelFunc
}

func (d disconnectAfterRotation) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := d.base.Do(req)
	if err != nil {
		return nil, err
	}
	d.cancel()
	if err := req.Context().Err(); err != nil {
		resp.Body.Close()
		return nil, err
	}
	return resp, nil
}

func TestRenewSurvivesCallerDisconnect(t *testing.T) {
	home(t)
	srv := mcpauthtest.New(t)
	srv.SignIn(t, "demo")
	old, ok := mcpauth.Get("demo")
	if !ok || old.Refresh == "" {
		t.Fatal("expected a renewable sign-in")
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	client := mcpauth.Client
	defer func() { mcpauth.Client = client }()
	mcpauth.Client = &http.Client{Transport: disconnectAfterRotation{client, cancel}, Timeout: client.Timeout}
	_, first := mcpauth.Renew(ctx, "demo", old.Access)
	mcpauth.Client = client
	got, err := mcpauth.Renew(t.Context(), "demo", old.Access)
	if err != nil || got == old.Access || srv.RefreshAsked() != 1 {
		t.Fatalf("after disconnect: first error %v, next error %v, exchanges %d, want one successful exchange", first, err, srv.RefreshAsked())
	}
	if next, err := mcpauth.Renew(t.Context(), "demo", got); err != nil || next == got {
		t.Fatalf("rotated sign-in can't renew: %v", err)
	}
}

func TestCanceledRenewDoesNotExchange(t *testing.T) {
	home(t)
	srv := mcpauthtest.New(t)
	srv.SignIn(t, "demo")
	old, _ := mcpauth.Get("demo")
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := mcpauth.Renew(ctx, "demo", old.Access); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled: %v", err)
	}
	if n := srv.RefreshAsked(); n != 0 {
		t.Fatalf("sent %d renewals, want none", n)
	}
}

// Without the lock nothing is sent: a token that still lasts is used, and
// one the server refused has to wait.
func TestRenewRequiresLock(t *testing.T) {
	home(t)
	srv := mcpauthtest.New(t)
	srv.ExpiresIn = 100 // due for a renewal, not run out
	srv.SignIn(t, "demo")
	old, _ := mcpauth.Get("demo")
	path := filepath.Join(settings.Dir(), "mcp-signins.json.renew-demo.lock")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if tok, err := mcpauth.Token(t.Context(), "demo"); err != nil || tok != old.Access {
		t.Errorf("a token that lasts, unavailable lock: %q, %v", tok, err)
	}
	if _, err := mcpauth.Renew(t.Context(), "demo", old.Access); !errors.Is(err, mcpauth.ErrRenewalUnavailable) {
		t.Errorf("a refused token, unavailable lock: %v", err)
	}
	if n := srv.RefreshAsked(); n != 0 {
		t.Fatalf("sent %d renewals, want none", n)
	}
}

// A server whose token endpoint doesn't answer holds up its own renewal,
// no other server's.
func TestHangingRenewalHoldsNoOtherServer(t *testing.T) {
	home(t)
	slow, good := mcpauthtest.New(t), mcpauthtest.New(t)
	slow.ExpiresIn, good.ExpiresIn = 100, 100
	slow.SignIn(t, "slow")
	good.SignIn(t, "good")
	old, _ := mcpauth.Get("good")
	h := &heldTokenResponse{
		base:    http.DefaultTransport,
		host:    slow.Listener.Addr().String(),
		entered: make(chan struct{}),
		release: make(chan struct{}),
	}
	client := mcpauth.Client
	mcpauth.Client = &http.Client{Transport: h}
	done := make(chan struct{})
	go func() {
		defer close(done)
		mcpauth.Token(t.Context(), "slow")
	}()
	defer func() {
		close(h.release)
		<-done
		mcpauth.Client = client
	}()
	<-h.entered
	start := time.Now()
	tok, err := mcpauth.Token(t.Context(), "good")
	if err != nil || tok == old.Access {
		t.Fatalf("the other server's token: %q (was %q), %v, after %v", tok, old.Access, err, time.Since(start))
	}
}

// The disk refuses what a renewal got: the server has spent the refresh
// token it was sent by then, so the next one saves the same and sends
// nothing.
func TestRenewalTheDiskRefusedIsSavedNext(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a folder can't be made read-only")
	}
	home(t)
	now := time.Now().Truncate(time.Second)
	t.Cleanup(mcpauth.SetClockForTest(func() time.Time { return now }))
	srv := mcpauthtest.New(t)
	srv.SignIn(t, "demo")
	old, _ := mcpauth.Get("demo")
	was, err := mcpauth.Renew(t.Context(), "demo", old.Access) // makes its lock file
	if err != nil {
		t.Fatal(err)
	}
	dir := settings.Dir()
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	if _, err := mcpauth.Renew(t.Context(), "demo", was); err == nil || srv.RefreshAsked() != 2 {
		t.Fatalf("not a renewal the disk refused: %v, %d sent", err, srv.RefreshAsked())
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	runsOut := now.Add(time.Duration(srv.ExpiresIn) * time.Second)
	now = now.Add(10 * time.Minute)
	tok, err := mcpauth.Renew(t.Context(), "demo", was)
	if err != nil || tok == was || srv.RefreshAsked() != 2 {
		t.Fatalf("the disk takes writes again: %v, %d sent, want the token already given", err, srv.RefreshAsked())
	}
	if r, _ := mcpauth.Get("demo"); r.Access != tok || r.Expires != runsOut.UnixMilli() {
		t.Errorf("kept %q until %v, want %q until %v", r.Access, time.UnixMilli(r.Expires), tok, runsOut)
	}
	if next, err := mcpauth.Renew(t.Context(), "demo", tok); err != nil || next == tok {
		t.Errorf("it doesn't renew after that: %v", err)
	}
}
