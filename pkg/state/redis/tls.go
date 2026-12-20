package redis

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/roots"
)

const (
	// dialTimeout bounds connecting, with the TLS handshake.
	dialTimeout = 5 * time.Second

	adviceCA = "Set `state.redis.ca` to the certificate authorities of the Redis instance, as PEM. A managed Redis shows them next to its address."

	adviceServerName = "Set `state.redis.serverName` to a name or address the certificate is for. The cause lists them."
)

// dialer opens encrypted connections. It checks the server's certificate
// against the certificate authorities as they are when the connection is
// made, so that a new authority needs no restart: the connections that are
// open stay, and every new one sees the new bundle.
type dialer struct {
	// authorities is nil where the ones of the system decide.
	authorities *roots.Bundle
	serverName  string
}

// newDialer returns what connects with TLS. The name to check is the host
// of the address unless another one is set.
func newDialer(settings Settings, clock func() time.Time) *dialer {
	name := settings.ServerName
	if name == "" {
		if host, _, splitErr := net.SplitHostPort(settings.Address); splitErr == nil {
			name = host
		}
	}

	opened := &dialer{serverName: name}
	if settings.CA != nil {
		opened.authorities = roots.New("state.redis.ca", settings.CA, roots.WithClock(clock))
	}

	return opened
}

// dial connects and proves who answers. There is no way to turn the proof
// off.
func (dialer *dialer) dial(ctx context.Context, network, address string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	// A nil pool means the authorities of the system.
	var pool *x509.CertPool

	if dialer.authorities != nil {
		read, readErr := dialer.authorities.Pool(ctx)
		if readErr != nil {
			return nil, humane.Wrap(readErr, "Redis can't be checked.", "Check `state.redis.ca`.")
		}

		pool = read
	}

	plain, dialErr := (&net.Dialer{}).DialContext(ctx, network, address)
	if dialErr != nil {
		return nil, humane.Wrap(dialErr, "Redis can't be reached.", advice)
	}

	encrypted := tls.Client(plain, &tls.Config{MinVersion: tls.VersionTLS12, RootCAs: pool, ServerName: dialer.serverName})

	if handshakeErr := encrypted.HandshakeContext(ctx); handshakeErr != nil {
		_ = plain.Close()

		return nil, dialer.explain(handshakeErr)
	}

	return encrypted, nil
}

// explain says which setting a failed handshake is about. The checks of
// macOS and Windows name an unknown authority in words of their own, so
// every certificate that fails for another reason than its name or its
// dates counts as one that no known authority signed.
func (dialer *dialer) explain(handshakeErr error) humane.Error {
	var (
		refused *tls.CertificateVerificationError
		name    x509.HostnameError
		invalid x509.CertificateInvalidError
	)

	switch {
	case !errors.As(handshakeErr, &refused):
		return humane.Wrap(handshakeErr, "Redis didn't complete the TLS handshake.", "Check that `state.redis.address` is the port that speaks TLS. On Memorystore for Redis that is 6378.")
	case errors.As(handshakeErr, &name):
		return humane.Wrap(handshakeErr, "The certificate of Redis is for another name.", adviceServerName)
	case errors.As(handshakeErr, &invalid) && invalid.Reason == x509.Expired:
		return humane.Wrap(handshakeErr, "The certificate of Redis is not valid today.", "Check the clock of this machine and the dates of the certificate.")
	case dialer.authorities == nil:
		return humane.Wrap(handshakeErr, "No certificate authority of this system signed the certificate of Redis.", adviceCA)
	default:
		return humane.Wrap(handshakeErr, "None of the certificate authorities in `state.redis.ca` signed the certificate of Redis.", adviceCA,
			"After a rotation, put the old and the new authorities into the bundle.")
	}
}
