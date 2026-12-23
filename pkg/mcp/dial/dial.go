// Package dial makes the HTTP clients that call MCP servers and the
// addresses they name. Such an address is somebody else's choice: a server's
// metadata says where its sign-in is, and a client says where its own
// description lives. Left unchecked, either can point the gateway at its own
// network. The specification asks for exactly these checks.
// https://modelcontextprotocol.io/specification/2026-07-28/basic/authorization/security-considerations
package dial

import (
	"context"
	"net"
	"net/http"
	"net/netip"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// connectTimeout bounds finding the address and connecting to it.
	connectTimeout = 10 * time.Second

	// handshakeTimeout bounds the TLS handshake.
	handshakeTimeout = 10 * time.Second

	// idleTimeout is how long an unused connection is kept.
	idleTimeout = 90 * time.Second

	// perHost bounds the idle connections to one server. Most requests of
	// one server go to one address.
	perHost = 32
)

// Resolver finds the addresses of a host.
type Resolver interface {
	LookupNetIP(ctx context.Context, network, host string) ([]netip.Addr, error)
}

type options struct {
	private  bool
	resolver Resolver
}

// Option changes how a client is built.
type Option func(*options)

// WithPrivate allows addresses inside private networks.
func WithPrivate(allowed bool) Option {
	return func(settings *options) { settings.private = allowed }
}

// WithResolver replaces the system's resolver.
func WithResolver(resolver Resolver) Option {
	return func(settings *options) { settings.resolver = resolver }
}

// NewClient returns a client that looks a name up once, refuses addresses
// that are not public unless told otherwise, connects to the address it
// checked, and follows no redirect. It has no timeout of its own: a tool can
// take minutes, so the caller bounds each call with its context.
func NewClient(choices ...Option) *http.Client {
	settings := &options{resolver: net.DefaultResolver}
	for _, choice := range choices {
		choice(settings)
	}

	dialer := &net.Dialer{Timeout: connectTimeout}

	transport := &http.Transport{
		// A proxy from the environment would be asked to connect to a name,
		// and the check of the address would never happen.
		Proxy:               nil,
		ForceAttemptHTTP2:   true,
		TLSHandshakeTimeout: handshakeTimeout,
		IdleConnTimeout:     idleTimeout,
		MaxIdleConnsPerHost: perHost,
		DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
			checked, checkErr := settings.resolve(ctx, address)
			if checkErr != nil {
				return nil, checkErr //nolint:golint-sl,nolintlint // callers match on the RefusedError inside
			}

			return dialer.DialContext(ctx, network, checked)
		},
	}

	return &http.Client{ //nolint:golint-sl,nolintlint // a tool can run for minutes, so every call sets its own limit
		Transport: transport,
		// A redirect is a new address that nobody approved, and it would
		// take the credential along.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// resolve returns the first address of the host that may be called, with
// the port. The caller connects to exactly that, so a second lookup can't
// return something else.
func (settings *options) resolve(ctx context.Context, address string) (string, error) {
	host, port, splitErr := net.SplitHostPort(address)
	if splitErr != nil {
		return "", humane.Wrap(splitErr, "The address of an MCP server has no port.", "Report this as a bug.")
	}

	found, lookupErr := settings.addresses(ctx, host)
	if lookupErr != nil {
		return "", lookupErr //nolint:golint-sl,nolintlint // wrapped where it was made
	}

	for _, candidate := range found {
		if settings.private || Public(candidate) {
			return net.JoinHostPort(candidate.String(), port), nil
		}
	}

	return "", &RefusedError{Host: host}
}

func (settings *options) addresses(ctx context.Context, host string) ([]netip.Addr, error) {
	if literal, parseErr := netip.ParseAddr(host); parseErr == nil {
		return []netip.Addr{literal}, nil
	}

	found, lookupErr := settings.resolver.LookupNetIP(ctx, "ip", host)
	if lookupErr != nil || len(found) == 0 {
		return nil, humane.Wrap(lookupErr, "The name of an MCP server can't be found.", "Check the server's address and the gateway's DNS.")
	}

	return found, nil
}

// Public reports whether an address belongs to the public internet. What
// it refuses is where a cloud keeps its metadata, where the gateway's own
// services listen, and everything else that only answers from inside.
func Public(address netip.Addr) bool {
	address = address.Unmap()

	if !address.IsValid() || address.IsLoopback() || address.IsPrivate() || address.IsUnspecified() ||
		address.IsLinkLocalUnicast() || address.IsLinkLocalMulticast() || address.IsMulticast() || address.IsInterfaceLocalMulticast() {
		return false
	}

	for _, inside := range reserved() {
		if inside.Contains(address) {
			return false
		}
	}

	return true
}

// reserved lists the ranges that the standard library's checks leave out.
// https://www.iana.org/assignments/iana-ipv4-special-registry
// https://www.iana.org/assignments/iana-ipv6-special-registry
func reserved() []netip.Prefix {
	return []netip.Prefix{
		netip.MustParsePrefix("0.0.0.0/8"),       // this network
		netip.MustParsePrefix("100.64.0.0/10"),   // shared address space of carriers, and of Tailscale
		netip.MustParsePrefix("192.0.0.0/24"),    // protocol assignments
		netip.MustParsePrefix("192.0.2.0/24"),    // documentation
		netip.MustParsePrefix("198.18.0.0/15"),   // benchmarking
		netip.MustParsePrefix("198.51.100.0/24"), // documentation
		netip.MustParsePrefix("203.0.113.0/24"),  // documentation
		netip.MustParsePrefix("240.0.0.0/4"),     // reserved, and broadcast
		netip.MustParsePrefix("64:ff9b::/96"),    // IPv4 addresses behind NAT64
		netip.MustParsePrefix("64:ff9b:1::/48"),  // the same, locally
		netip.MustParsePrefix("2001:db8::/32"),   // documentation
		netip.MustParsePrefix("2002::/16"),       // IPv4 addresses behind 6to4
	}
}
