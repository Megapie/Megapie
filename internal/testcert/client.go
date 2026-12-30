package testcert

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yetone/magpie/internal/certstore"
)

func Pool(t *testing.T, st certstore.Store) *x509.CertPool {
	t.Helper()
	ca, _, err := st.CA()
	if err != nil {
		t.Fatal(err)
	}
	p := x509.NewCertPool()
	p.AddCert(ca)
	return p
}

func Client(t *testing.T, st certstore.Store, root, name string) string {
	t.Helper()
	ca, signer, err := st.CA()
	if err != nil {
		t.Fatal(err)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{Subject: pkix.Name{CommonName: name}, SerialNumber: big.NewInt(1), NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, signer)
	if err != nil {
		t.Fatal(err)
	}
	priv, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	d, err := os.MkdirTemp(root, "client-")
	if err != nil {
		t.Fatal(err)
	}
	for file, b := range map[string]pem.Block{"ca.pem": {Type: "CERTIFICATE", Bytes: ca.Raw}, "client.pem": {Type: "CERTIFICATE", Bytes: der}, "client-key.pem": {Type: "PRIVATE KEY", Bytes: priv}} {
		if err := os.WriteFile(filepath.Join(d, file), pem.EncodeToMemory(&b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	return d
}
