// Package certstore manages the gateway server and localhost certificate authorities.
package certstore

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/yetone/magpie/internal/appdir"
)

type Store struct{ Dir string }

const (
	caLife     = 10 * 365 * 24 * time.Hour
	serverLife = 365 * 24 * time.Hour
)

var mu sync.Mutex // one change to a store's files at a time, in this process

func (s Store) caFile() string    { return filepath.Join(s.Dir, "ca.pem") }
func (s Store) caKeyFile() string { return filepath.Join(s.Dir, "ca-key.pem") }

// CAFile is the CA's certificate, the file a device trusts the server by.
func (s Store) CAFile() string { return s.caFile() }

// CA is the store's CA, made on first use.
func (s Store) CA() (*x509.Certificate, crypto.Signer, error) {
	mu.Lock()
	defer mu.Unlock()
	return s.ca()
}

func (s Store) ca() (*x509.Certificate, crypto.Signer, error) {
	cb, cerr := os.ReadFile(s.caFile())
	kb, kerr := os.ReadFile(s.caKeyFile())
	if cerr == nil && kerr == nil {
		return parsePair(cb, kb)
	}
	if !errors.Is(cerr, os.ErrNotExist) && cerr != nil {
		return nil, nil, cerr
	}
	if !errors.Is(kerr, os.ErrNotExist) && kerr != nil {
		return nil, nil, kerr
	}
	if cerr == nil || kerr == nil {
		// one of the two alone: never made over, which would orphan every
		// certificate the CA issued
		return nil, nil, fmt.Errorf("MegaPie's HTTPS CA in %s is missing its certificate or its key", s.Dir)
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	host, _ := os.Hostname()
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: strings.TrimSpace("MegaPie CA " + host), Organization: []string{"MegaPie"}},
		NotBefore:             now.Add(-time.Hour),
		NotAfter:              now.Add(caLife),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, nil, err
	}
	kder, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return nil, nil, err
	}
	if err := writeFile(s.caKeyFile(), pemOf("PRIVATE KEY", kder), 0o600); err != nil {
		return nil, nil, err
	}
	if err := writeFile(s.caFile(), pemOf("CERTIFICATE", der), 0o644); err != nil {
		return nil, nil, err
	}
	cert, err := x509.ParseCertificate(der)
	return cert, key, err
}

func parsePair(cb, kb []byte) (*x509.Certificate, crypto.Signer, error) {
	p, _ := pem.Decode(cb)
	if p == nil {
		return nil, nil, errors.New("MegaPie's HTTPS CA certificate isn't PEM")
	}
	cert, err := x509.ParseCertificate(p.Bytes)
	if err != nil {
		return nil, nil, err
	}
	k, _ := pem.Decode(kb)
	if k == nil {
		return nil, nil, errors.New("MegaPie's HTTPS CA key isn't PEM")
	}
	key, err := x509.ParsePKCS8PrivateKey(k.Bytes)
	if err != nil {
		return nil, nil, err
	}
	signer, ok := key.(crypto.Signer)
	if !ok {
		return nil, nil, errors.New("MegaPie's HTTPS CA key can't sign")
	}
	return cert, signer, nil
}

// ServerCert is a server certificate the CA signs for names and ips, with
// its key: made in memory each time the gateway starts serving, never
// written.
func (s Store) ServerCert(names []string, ips []net.IP) (tls.Certificate, error) {
	ca, caKey, err := s.CA()
	if err != nil {
		return tls.Certificate{}, err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	now := time.Now()
	cn := "magpie"
	if len(names) > 0 {
		cn = names[0]
	}
	tmpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: cn, Organization: []string{"MegaPie"}},
		NotBefore:    now.Add(-time.Hour),
		NotAfter:     now.Add(serverLife),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     names,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, ca, &key.PublicKey, caKey)
	if err != nil {
		return tls.Certificate{}, err
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der, ca.Raw}, PrivateKey: key, Leaf: leaf}, nil
}

func serial() *big.Int {
	n, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	if err != nil {
		panic(err)
	}
	return n.Add(n, big.NewInt(1))
}

func pemOf(typ string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})
}

// WriteFile is writeFile, for the certificate Settings imports.
func WriteFile(path string, b []byte, mode os.FileMode) error { return writeFile(path, b, mode) }

// writeFile writes b to path through a temp file renamed over it, so a
// reader never sees half of one. A private one (a key) is its user's alone
// on Windows too, where the mode says nothing.
func writeFile(path string, b []byte, mode os.FileMode) error {
	tmp, err := appdir.CreateBeside(path, "."+filepath.Base(path)+".*", mode&0o077 == 0)
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
