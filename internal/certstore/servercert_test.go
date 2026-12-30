package certstore

import (
	"crypto/x509"
	"net"
	"os"
	"runtime"
	"testing"
)

// TestCAHalfMissing: a CA with its key or its certificate gone is an
// error, never made over (which would orphan every certificate issued).
func TestCAHalfMissing(t *testing.T) {
	st := Store{Dir: t.TempDir()}
	if _, _, err := st.CA(); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if fi, _ := os.Stat(st.caKeyFile()); fi.Mode().Perm() != 0o600 {
			t.Errorf("ca-key.pem mode %v", fi.Mode().Perm())
		}
	}
	os.Remove(st.caFile())
	if _, _, err := st.CA(); err == nil {
		t.Fatal("a CA without its certificate was made over")
	}
	if _, err := os.Stat(st.caFile()); err == nil {
		t.Fatal("ca.pem written again")
	}
}

// TestServerCert: signed by the CA for the names and addresses given.
func TestServerCert(t *testing.T) {
	st := Store{Dir: t.TempDir()}
	c, err := st.ServerCert([]string{"localhost", "box.local"}, []net.IP{net.IPv4(192, 168, 1, 5)})
	if err != nil {
		t.Fatal(err)
	}
	ca, _, err := st.CA()
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca)
	for _, name := range []string{"box.local", "192.168.1.5"} {
		if _, err := c.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := c.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "evil.example"}); err == nil {
		t.Error("signed for a name not given")
	}
}
