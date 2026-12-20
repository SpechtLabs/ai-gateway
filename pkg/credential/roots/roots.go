// Package roots keeps the certificate authorities that a server's
// certificate is checked against, where they are not the ones of the system:
// a managed Redis or Postgres has authorities of its own.
//
// The authorities are a secret reference like any other, and they change:
// a provider adds a new one years before the old one ends and asks for both
// to be trusted meanwhile. A Bundle is therefore read again for new
// connections, so that a rotation needs no restart.
package roots

import (
	"context"
	"crypto/x509"
	"fmt"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Interval is how old the authorities may be that a new connection is
// checked against. Connections open in bursts, and the authorities may come
// from a service that is asked for every reading.
const Interval = time.Minute

// Read returns the authorities as PEM, with one or more certificates.
type Read func(ctx context.Context) (string, humane.Error)

// Bundle is a set of certificate authorities that is read again from time
// to time.
type Bundle struct {
	setting string
	read    Read
	clock   func() time.Time

	mutex  sync.Mutex
	text   string
	pool   *x509.CertPool
	readAt time.Time
}

// Option configures a Bundle.
type Option func(*Bundle)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(bundle *Bundle) { bundle.clock = clock }
}

// New returns the authorities that read returns. The setting is the key of
// the configuration they come from, for the messages.
func New(setting string, read Read, options ...Option) *Bundle {
	bundle := &Bundle{setting: setting, read: read, clock: time.Now}

	for _, option := range options {
		option(bundle)
	}

	return bundle
}

// Setting returns the key of the configuration the authorities come from.
func (bundle *Bundle) Setting() string {
	return bundle.setting
}

// Pool returns the authorities, read again if the last reading is older
// than Interval. A bundle that can't be read or holds no certificate doesn't
// replace one that worked: the next connection tries again.
func (bundle *Bundle) Pool(ctx context.Context) (*x509.CertPool, humane.Error) {
	bundle.mutex.Lock()
	defer bundle.mutex.Unlock()

	now := bundle.clock()
	if bundle.pool != nil && now.Sub(bundle.readAt) < Interval {
		return bundle.pool, nil
	}

	text, readErr := bundle.read(ctx)
	if readErr == nil && text == bundle.text && bundle.pool != nil {
		bundle.readAt = now

		return bundle.pool, nil
	}

	pool := x509.NewCertPool()
	if readErr == nil && !pool.AppendCertsFromPEM([]byte(text)) {
		readErr = humane.New(fmt.Sprintf("`%s` holds no certificate.", bundle.setting),
			"Put one or more certificates in PEM form there, each between `-----BEGIN CERTIFICATE-----` and `-----END CERTIFICATE-----`.")
	}

	if readErr != nil {
		if bundle.pool != nil {
			return bundle.pool, nil
		}

		return nil, humane.Wrap(readErr, "The certificate authorities can't be read.", fmt.Sprintf("Check `%s` and what it points to.", bundle.setting))
	}

	bundle.text, bundle.pool, bundle.readAt = text, pool, now

	return pool, nil
}
