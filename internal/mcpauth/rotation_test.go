package mcpauth_test

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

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

func TestRenewRequiresLock(t *testing.T) {
	home(t)
	srv := mcpauthtest.New(t)
	srv.SignIn(t, "demo")
	old, _ := mcpauth.Get("demo")
	path := filepath.Join(settings.Dir(), "mcp-signins.json.renew.lock")
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := mcpauth.Renew(t.Context(), "demo", old.Access); !errors.Is(err, mcpauth.ErrRenewalUnavailable) {
		t.Errorf("unavailable lock: %v", err)
	}
	if n := srv.RefreshAsked(); n != 0 {
		t.Fatalf("sent %d renewals, want none", n)
	}
}
