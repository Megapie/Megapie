package gateway

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yetone/magpie/internal/update"
)

// fakeAnchors stands a temp folder in for the system's anchors and
// bundle, and a script runner for pkexec that does what the script's
// install or rm would, then rebuilds the bundle; the trust read back is
// the real one, from the bundle's file.
func fakeAnchors(t *testing.T, pkexec bool, answer error) *[]string {
	t.Helper()
	d := t.TempDir()
	anchors := filepath.Join(d, "anchors")
	os.MkdirAll(anchors, 0o755)
	bundle := filepath.Join(d, "ca-certificates.crt")
	os.WriteFile(bundle, []byte{}, 0o644)
	var scripts []string
	wasA, wasB, wasP, wasR := linuxAnchors, linuxBundles, hasPkexec, trustAsAdmin
	linuxAnchors = func() (string, string) { return anchors, "update-ca-certificates" }
	linuxBundles = []string{bundle}
	hasPkexec = func() bool { return pkexec }
	trustAsAdmin = func(script string) error {
		scripts = append(scripts, script)
		if answer != nil {
			return answer
		}
		dst := filepath.Join(anchors, linuxAnchorName)
		if strings.HasPrefix(script, "install ") {
			b, err := os.ReadFile(CertStore().LocalCAFile())
			if err != nil {
				return err
			}
			os.WriteFile(dst, b, 0o644)
		} else {
			os.Remove(dst)
		}
		b, _ := os.ReadFile(dst)
		return os.WriteFile(bundle, b, 0o644)
	}
	t.Cleanup(func() { linuxAnchors, linuxBundles, hasPkexec, trustAsAdmin = wasA, wasB, wasP, wasR })
	return &scripts
}

// On Linux, Trust on this computer installs the local CA among the
// system's anchors as root through pkexec, and the trust read back is
// the bundle's; untrust removes it and deletes the CA.
func TestTrustLocalLinux(t *testing.T) {
	httpsHome(t)
	scripts := fakeAnchors(t, true, nil)
	got, err := TrustLocal()
	if err != nil || !got.Trusted {
		t.Fatalf("TrustLocal: %+v %v", got, err)
	}
	if len(*scripts) != 1 || !strings.HasPrefix((*scripts)[0], "install -m 0644 ") || !strings.HasSuffix((*scripts)[0], linuxAnchorName+" && update-ca-certificates") {
		t.Fatalf("ran %q", *scripts)
	}
	got, err = UntrustLocal()
	if err != nil || got != (LocalTrust{}) || CertStore().HasLocalCA() {
		t.Fatalf("UntrustLocal: %+v %v", got, err)
	}
	if len(*scripts) != 2 || !strings.HasPrefix((*scripts)[1], "rm -f ") {
		t.Fatalf("ran %q", *scripts)
	}
}

func TestTrustLocalLinuxCanceledOrNoPrompt(t *testing.T) {
	httpsHome(t)
	fakeAnchors(t, true, update.ErrCanceled)
	if _, err := TrustLocal(); !errors.Is(err, ErrTrustCanceled) || CertStore().HasLocalCA() {
		t.Fatalf("canceled: %v, CA left %v", err, CertStore().HasLocalCA())
	}
	scripts := fakeAnchors(t, false, nil)
	got, err := TrustLocal()
	if !errors.Is(err, errNoPrompt) || got.Trusted || CertStore().HasLocalCA() || len(*scripts) != 0 {
		t.Fatalf("no pkexec: %+v %v, ran %q", got, err, *scripts)
	}
	if _, _, err := CertStore().LocalCA(); err != nil {
		t.Fatal(err)
	}
	if _, err := UntrustLocal(); !errors.Is(err, errNoPrompt) || !CertStore().HasLocalCA() {
		t.Fatalf("untrust without pkexec: %v", err)
	}
}
