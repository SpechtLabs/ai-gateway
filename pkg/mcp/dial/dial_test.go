package dial_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
)

func TestPublic(t *testing.T) {
	t.Parallel()

	cases := []struct {
		address string
		public  bool
	}{
		{address: "93.184.216.34", public: true},
		{address: "2606:2800:220:1:248:1893:25c8:1946", public: true},
		{address: "127.0.0.1"},
		{address: "::1"},
		{address: "10.1.2.3"},
		{address: "172.16.0.1"},
		{address: "192.168.1.1"},
		{address: "169.254.169.254"}, // where clouds keep their metadata
		{address: "100.64.0.1"},
		{address: "0.0.0.0"},
		{address: "224.0.0.1"},
		{address: "255.255.255.255"},
		{address: "fd00::1"},
		{address: "fe80::1"},
		{address: "::ffff:10.0.0.1"}, // a private address written as IPv6
		{address: "64:ff9b::a00:1"},
	}

	for _, tc := range cases {
		t.Run(tc.address, func(t *testing.T) {
			t.Parallel()

			if got := dial.Public(netip.MustParseAddr(tc.address)); got != tc.public {
				t.Errorf("Public(%s) = %v, want %v", tc.address, got, tc.public)
			}
		})
	}
}

// names answers every lookup with the same addresses.
type names []netip.Addr

func (found names) LookupNetIP(context.Context, string, string) ([]netip.Addr, error) {
	return found, nil
}

func TestAPrivateAddressIsRefused(t *testing.T) {
	t.Parallel()

	inside := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNoContent) }))
	t.Cleanup(inside.Close)

	cases := []struct {
		name    string
		address string
		options []dial.Option
		refused bool
	}{
		{name: "a loopback address", address: inside.URL, refused: true},
		{name: "a name that leads inside", address: "http://internal.example:80", options: []dial.Option{dial.WithResolver(names{netip.MustParseAddr("10.0.0.7")})}, refused: true},
		{name: "allowed for this server", address: inside.URL, options: []dial.Option{dial.WithPrivate(true)}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, tc.address, nil)

			answer, sendErr := dial.NewClient(tc.options...).Do(request)
			if answer != nil {
				_ = answer.Body.Close()
			}

			var refused *dial.RefusedError
			if errors.As(sendErr, &refused) != tc.refused {
				t.Fatalf("error %v, want refused: %v", sendErr, tc.refused)
			}
		})
	}
}

// A redirect is an address nobody approved.
func TestARedirectIsNotFollowed(t *testing.T) {
	t.Parallel()

	reached := false

	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { reached = true }))
	t.Cleanup(target.Close)

	first := httptest.NewServer(http.RedirectHandler(target.URL, http.StatusFound))
	t.Cleanup(first.Close)

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, first.URL, nil)

	answer, sendErr := dial.NewClient(dial.WithPrivate(true)).Do(request)
	if sendErr != nil {
		t.Fatalf("sending: %v", sendErr)
	}

	_ = answer.Body.Close()

	if answer.StatusCode != http.StatusFound || reached {
		t.Errorf("status %d, target reached: %v", answer.StatusCode, reached)
	}
}
