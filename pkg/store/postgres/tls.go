package postgres

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/roots"
)

// The ways to check the server that take certificate authorities.
const (
	// tlsVerifyCA checks that a known authority signed the certificate,
	// whatever name it is for. That proves the server where the authority
	// signs for one server only, as the one of a Cloud SQL instance does.
	tlsVerifyCA = "verify-ca"

	// tlsVerifyFull also checks that the certificate is for the server's
	// name.
	tlsVerifyFull = "verify-full"
)

// checked returns the TLS settings for one new connection, with the
// authorities as they are now. The name is what the certificate has to be
// for under `verify-full`.
func checked(ctx context.Context, authorities *roots.Bundle, mode, name string) (*tls.Config, humane.Error) {
	pool, poolErr := authorities.Pool(ctx)
	if poolErr != nil {
		return nil, poolErr
	}

	return &tls.Config{
		MinVersion: tls.VersionTLS12,
		ServerName: name,
		// The check below replaces the built-in one and is no weaker: it
		// builds the same chain to the same authorities. It exists because
		// `verify-ca` has to leave the name out, which the built-in check
		// can't, and because its errors say which setting is wrong.
		InsecureSkipVerify: true, //nolint:gosec // VerifyConnection checks the chain, and the name under verify-full.
		VerifyConnection: func(connection tls.ConnectionState) error {
			return verify(connection, pool, authorities.Setting(), mode, name)
		},
	}, nil
}

// verify checks the certificate a server showed.
func verify(connection tls.ConnectionState, pool *x509.CertPool, setting, mode, name string) error {
	if len(connection.PeerCertificates) == 0 {
		return humane.New("Postgres showed no certificate.", "Turn on TLS at the server.")
	}

	options := x509.VerifyOptions{Roots: pool, Intermediates: x509.NewCertPool(), KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	for _, intermediate := range connection.PeerCertificates[1:] {
		options.Intermediates.AddCert(intermediate)
	}

	if mode == tlsVerifyFull {
		options.DNSName = name
	}

	_, verifyErr := connection.PeerCertificates[0].Verify(options)
	if verifyErr == nil {
		return nil
	}

	var (
		wrongName x509.HostnameError
		invalid   x509.CertificateInvalidError
	)

	switch {
	case errors.As(verifyErr, &wrongName):
		// pgx reports the cause of a failed connection as text, so the
		// message names the setting itself.
		return humane.Wrap(verifyErr, fmt.Sprintf("The certificate of Postgres is not for %q, the name from `store.postgres.serverName` or the address.", name),
			"Set `store.postgres.serverName` to a name the certificate is for. The cause lists them.",
			"Or set `store.postgres.tls` to `verify-ca`, if the authorities in `"+setting+"` sign for this server alone.")
	case errors.As(verifyErr, &invalid) && invalid.Reason == x509.Expired:
		return humane.Wrap(verifyErr, "The certificate of Postgres is not valid today.", "Check the clock of this machine and the dates of the certificate.")
	default:
		return humane.Wrap(verifyErr, fmt.Sprintf("None of the certificate authorities in `%s` signed the certificate of Postgres.", setting),
			"Put the server's certificate authorities there, as PEM. A managed Postgres offers them as a file.",
			"After a rotation, put the old and the new authorities into the bundle.")
	}
}

// hostOf returns the host of an address, without its port.
func hostOf(address string) string {
	if host, _, splitErr := net.SplitHostPort(address); splitErr == nil {
		return host
	}

	return address
}
