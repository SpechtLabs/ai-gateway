package redis_test

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	goredis "github.com/redis/go-redis/v9"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/roots/rootstest"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
)

func fixed(value string) func(context.Context) (string, humane.Error) {
	return func(context.Context) (string, humane.Error) { return value, nil }
}

// TestTLS connects to a server that only speaks TLS and asks for a password,
// with a certificate from an authority that exists for this test alone, as
// a managed Redis has one.
func TestTLS(t *testing.T) {
	const password = "open sesame"

	trusted, other := rootstest.NewAuthority(t, "the instance's authority"), rootstest.NewAuthority(t, "another authority")
	certificate, key := trusted.Issue(t, []string{"redis.test"}, net.IPv4(127, 0, 0, 1))

	address := startServer(t, map[string]string{"server.crt": certificate, "server.key": key},
		"--port", "0", "--tls-port", "6379", "--tls-cert-file", "/run/aigw/server.crt", "--tls-key-file", "/run/aigw/server.key",
		"--tls-auth-clients", "no", "--requirepass", password)

	cases := []struct {
		name     string
		settings redis.Settings
		// wantErr is a part of the message, with its advice. Empty means
		// that the store has to work.
		wantErr string
	}{
		{name: "the right authority, checked against the address", settings: redis.Settings{CA: fixed(trusted.PEM), Password: fixed(password)}},
		{name: "the right authority, checked against a name", settings: redis.Settings{CA: fixed(trusted.PEM), ServerName: "redis.test", Password: fixed(password)}},
		{name: "two authorities, as during a rotation", settings: redis.Settings{CA: fixed(other.PEM + trusted.PEM), Password: fixed(password)}},
		{name: "no authority", settings: redis.Settings{Password: fixed(password)}, wantErr: "`state.redis.ca`"},
		{name: "another authority", settings: redis.Settings{CA: fixed(other.PEM), Password: fixed(password)}, wantErr: "None of the certificate authorities in `state.redis.ca`"},
		{name: "another name", settings: redis.Settings{CA: fixed(trusted.PEM), ServerName: "other.test", Password: fixed(password)}, wantErr: "`state.redis.serverName`"},
		{name: "a bundle without a certificate", settings: redis.Settings{CA: fixed("not a certificate"), Password: fixed(password)}, wantErr: "`state.redis.ca` holds no certificate"},
		{name: "the wrong password", settings: redis.Settings{CA: fixed(trusted.PEM), Password: fixed("guess")}, wantErr: "Redis doesn't answer."},
		{name: "no password", settings: redis.Settings{CA: fixed(trusted.PEM)}, wantErr: "Redis doesn't answer."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.settings.Address, tc.settings.TLS = address, true

			store := redis.New(tc.settings)
			defer func() { _ = store.Close() }()

			pingErr := store.Ping(t.Context())

			if tc.wantErr != "" {
				if pingErr == nil || !strings.Contains(pingErr.Display(), tc.wantErr) {
					t.Fatalf("the error doesn't say %q: %v", tc.wantErr, display(pingErr))
				}

				return
			}

			if pingErr != nil {
				t.Fatal(pingErr.Display())
			}

			// The scripts run over this connection like over any other.
			if restoreErr := store.Restore(t.Context(), state.Restored{}); restoreErr != nil {
				t.Fatal(restoreErr.Display())
			}

			if renewErr := store.Renew(t.Context(), "r1", time.Minute); renewErr != nil {
				t.Fatal(renewErr.Display())
			}

			if started := mustStart(t, store, start("q-"+tc.name, nil)); started.Verdict != state.VerdictOK {
				t.Errorf("start = %+v", started)
			}
		})
	}
}

func display(problem humane.Error) string {
	if problem == nil {
		return "no error"
	}

	return problem.Display()
}

// TestAuthoritiesChange checks that new authorities count without a restart
// and that a bundle that can't be read doesn't take away one that worked.
func TestAuthoritiesChange(t *testing.T) {
	old, renewed := rootstest.NewAuthority(t, "the old authority"), rootstest.NewAuthority(t, "the new authority")
	certificate, key := renewed.Issue(t, nil, net.IPv4(127, 0, 0, 1))

	address := startServer(t, map[string]string{"server.crt": certificate, "server.key": key},
		"--port", "0", "--tls-port", "6379", "--tls-cert-file", "/run/aigw/server.crt", "--tls-key-file", "/run/aigw/server.key", "--tls-auth-clients", "no")

	var (
		bundle atomic.Pointer[string]
		reads  atomic.Int64
	)

	bundle.Store(&old.PEM)

	now := &clock{now: time.Now()}
	store := redis.New(redis.Settings{Address: address, TLS: true, CA: func(context.Context) (string, humane.Error) {
		reads.Add(1)

		if found := bundle.Load(); found != nil {
			return *found, nil
		}

		return "", humane.New("The secret can't be read.", "Wait.")
	}}, redis.WithClock(now.Now))

	defer func() { _ = store.Close() }()

	// The server already has the certificate of the new authority, and the
	// gateway only knows the old one.
	if pingErr := store.Ping(t.Context()); pingErr == nil || !strings.Contains(pingErr.Display(), "`state.redis.ca`") {
		t.Fatalf("the old authority is enough: %v", display(pingErr))
	}

	// Somebody puts both into the secret. The gateway keeps running.
	both := old.PEM + renewed.PEM
	bundle.Store(&both)

	if pingErr := store.Ping(t.Context()); pingErr == nil {
		t.Fatal("the bundle was read again within the minute")
	}

	now.Add(2 * time.Minute)

	if pingErr := store.Ping(t.Context()); pingErr != nil {
		t.Fatalf("the new authority doesn't count: %v", pingErr.Display())
	}

	// The secret can't be read for a while. New connections still open.
	bundle.Store(nil)
	now.Add(2 * time.Minute)

	before := reads.Load()

	// Its connections are closed from the server's side, as a server does
	// when it gets a new certificate.
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM([]byte(both))

	direct := goredis.NewClient(&goredis.Options{Addr: address, TLSConfig: &tls.Config{RootCAs: pool, MinVersion: tls.VersionTLS12}})
	defer func() { _ = direct.Close() }()

	if killErr := direct.Do(t.Context(), "CLIENT", "KILL", "TYPE", "normal", "SKIPME", "yes").Err(); killErr != nil {
		t.Fatal(killErr)
	}

	if pingErr := store.Ping(t.Context()); pingErr != nil {
		t.Fatalf("a bundle that can't be read took the good one away: %v", pingErr.Display())
	}

	if reads.Load() == before {
		t.Error("the connection that replaced the closed one didn't read the bundle")
	}
}

// TestEviction reads the rule for a full memory from a server that drops
// keys, as a managed Redis does unless told otherwise, and from one that
// keeps them.
func TestEviction(t *testing.T) {
	cases := []struct {
		name      string
		arguments []string
		want      string
	}{
		{name: "the default of a managed Redis", arguments: []string{"--maxmemory", "64mb", "--maxmemory-policy", "volatile-lru"}, want: "volatile-lru"},
		{name: "a server that drops any key", arguments: []string{"--maxmemory-policy", "allkeys-lfu"}, want: "allkeys-lfu"},
		{name: "a server that keeps every key", arguments: []string{"--maxmemory-policy", "noeviction"}, want: state.EvictionNone},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := redis.New(redis.Settings{Address: startServer(t, nil, tc.arguments...)})
			defer func() { _ = store.Close() }()

			policy, policyErr := store.Eviction(t.Context())
			if policyErr != nil || policy != tc.want {
				t.Fatalf("eviction = %q, %v, want %q", policy, policyErr, tc.want)
			}
		})
	}
}
