// Package rootstest makes certificate authorities and server certificates
// for tests, so that a test can run a server with TLS the way a managed
// service does: with an authority that no system knows.
package rootstest

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"testing"
	"time"
)

// Authority is a certificate authority made for one test.
type Authority struct {
	// PEM is the authority's certificate, which is what a client trusts.
	PEM string

	certificate *x509.Certificate
	key         *ecdsa.PrivateKey
}

// NewAuthority returns an authority that is valid for an hour.
func NewAuthority(t *testing.T, name string) Authority {
	t.Helper()

	key := newKey(t)
	from, until := validity()
	template := &x509.Certificate{
		SerialNumber: serial(t), Subject: pkix.Name{CommonName: name},
		NotBefore: from, NotAfter: until,
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}

	encoded, createErr := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if createErr != nil {
		t.Fatal(createErr)
	}

	certificate, parseErr := x509.ParseCertificate(encoded)
	if parseErr != nil {
		t.Fatal(parseErr)
	}

	return Authority{certificate: certificate, key: key, PEM: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: encoded}))}
}

// Issue signs a server certificate for the names and addresses, and returns
// it and its key as PEM.
func (authority Authority) Issue(t *testing.T, names []string, addresses ...net.IP) (certificate, key string) {
	t.Helper()

	private := newKey(t)
	from, until := validity()
	template := &x509.Certificate{
		SerialNumber: serial(t), Subject: pkix.Name{CommonName: "server"},
		NotBefore: from, NotAfter: until,
		KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames: names, IPAddresses: addresses,
	}

	encoded, createErr := x509.CreateCertificate(rand.Reader, template, authority.certificate, &private.PublicKey, authority.key)
	if createErr != nil {
		t.Fatal(createErr)
	}

	encodedKey, marshalErr := x509.MarshalPKCS8PrivateKey(private)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: encoded})), string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encodedKey}))
}

// validity is an hour to both sides of now. A TLS handshake checks the dates
// against the real clock, so no other clock would do.
func validity() (from, until time.Time) {
	now := time.Now() //nolint:golint-sl,nolintlint // A handshake checks the dates against the real clock.

	return now.Add(-time.Hour), now.Add(time.Hour)
}

func newKey(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()

	key, keyErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if keyErr != nil {
		t.Fatal(keyErr)
	}

	return key
}

func serial(t *testing.T) *big.Int {
	t.Helper()

	number, numberErr := rand.Int(rand.Reader, big.NewInt(1<<62))
	if numberErr != nil {
		t.Fatal(numberErr)
	}

	return number
}
