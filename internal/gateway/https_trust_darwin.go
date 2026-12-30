package gateway

import (
	"crypto/x509"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// On a Mac the local CA goes into the login keychain, trusted as a root
// for SSL alone in the user's own trust settings: changing them asks for
// the user's password in macOS's own dialog, with no administrator and
// no other user touched. Apple's TLS (Safari, apps on URLSession), Chrome,
// Go programs and curl read these settings.

func loginKeychain() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	k := filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	if _, err := os.Stat(k); err != nil {
		return ""
	}
	return k
}

func trustArgs(file string) []string {
	args := []string{"add-trusted-cert", "-r", "trustRoot", "-p", "ssl"}
	if k := loginKeychain(); k != "" {
		args = append(args, "-k", k)
	}
	return append(args, file)
}

func securityErr(out []byte, err error) error {
	if err == nil {
		return nil
	}
	msg := strings.TrimSpace(string(out))
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "canceled by the user") || strings.Contains(low, "cancelled by the user"):
		return ErrTrustCanceled
	case strings.Contains(low, "no user interaction was possible"):
		return errNoPrompt
	case msg != "":
		return errors.New(msg)
	}
	return err
}

func osTrust(file string, _ *x509.Certificate) error {
	out, err := trustRun("security", trustArgs(file)...)
	return securityErr(out, err)
}

// notFound: `security` found nothing to remove, which is what was wanted.
func notFound(out []byte) bool {
	return strings.Contains(strings.ToLower(string(out)), "could not be found")
}

func osUntrust(file string, ca *x509.Certificate) error {
	out, err := trustRun("security", "remove-trusted-cert", file)
	if err != nil && !notFound(out) {
		return securityErr(out, err)
	}
	args := []string{"delete-certificate", "-Z", sha1Hex(ca.Raw)}
	if k := loginKeychain(); k != "" {
		args = append(args, k)
	}
	if out, err := trustRun("security", args...); err != nil && !notFound(out) {
		return securityErr(out, err)
	}
	return nil
}

func osVerifies(leaf, _ *x509.Certificate) bool { return platformVerifies(leaf) }
