package postgres_test

import (
	"cmp"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/roots"
	"github.com/spechtlabs/ai-gateway/pkg/credential/roots/rootstest"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
)

// tlsPassword is the password of the server this test starts.
const tlsPassword = "test"

// startTLS runs a Postgres in Docker that takes connections from outside
// only with TLS and a password, and returns its address. AIGW_TEST_POSTGRES_IMAGE
// names another version. The test is skipped where there is no Docker,
// except in CI.
func startTLS(t *testing.T, certificate, key string) string {
	t.Helper()

	image := cmp.Or(os.Getenv("AIGW_TEST_POSTGRES_IMAGE"), "postgres:18-alpine")

	const script = `set -e
mkdir -p /run/aigw
printf '%s\n' "$AIGW_CERTIFICATE" > /run/aigw/server.crt
printf '%s\n' "$AIGW_KEY" > /run/aigw/server.key
chown -R postgres /run/aigw
chmod 600 /run/aigw/server.key
# After the database is made, nothing but TLS with a password gets in.
printf '%s\n' 'printf "local all all trust\nhostssl all all all scram-sha-256\n" > "$PGDATA/pg_hba.conf"' > /docker-entrypoint-initdb.d/only-tls.sh
exec docker-entrypoint.sh postgres -c fsync=off -c ssl=on -c ssl_cert_file=/run/aigw/server.crt -c ssl_key_file=/run/aigw/server.key`

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()

	started, startErr := exec.CommandContext(ctx, "docker", "run", "--detach", "--rm", "--publish", "127.0.0.1::5432",
		"--env", "POSTGRES_PASSWORD="+tlsPassword, "--env", "POSTGRES_DB=aigw",
		"--env", "AIGW_CERTIFICATE="+certificate, "--env", "AIGW_KEY="+key, image, "sh", "-c", script).Output()
	if startErr != nil {
		if os.Getenv("CI") != "" {
			t.Fatalf("docker can't start %s: %v", image, startErr)
		}

		t.Skipf("docker can't start %s: %v", image, startErr)
	}

	container := strings.TrimSpace(string(started))

	t.Cleanup(func() {
		_ = exec.CommandContext(context.WithoutCancel(ctx), "docker", "rm", "--force", container).Run()
	})

	published, portErr := exec.CommandContext(ctx, "docker", "port", container, "5432/tcp").Output()
	if portErr != nil {
		t.Fatalf("the port of %s is unknown: %v", image, portErr)
	}

	address, _, _ := strings.Cut(strings.TrimSpace(string(published)), "\n")

	// The image starts Postgres twice: once to make the database, and then
	// for good, which is the second time it says that it is ready.
	var said []byte

	for range 600 {
		said, _ = exec.CommandContext(ctx, "docker", "logs", container).CombinedOutput()
		if strings.Count(string(said), "database system is ready to accept connections") >= 2 {
			return address
		}

		time.Sleep(100 * time.Millisecond)
	}

	t.Fatalf("%s doesn't listen on %s: %s", image, address, said)

	return ""
}

func fixed(value string) roots.Read {
	return func(context.Context) (string, humane.Error) { return value, nil }
}

// TestTLS connects to a Postgres whose certificate comes from an authority
// that exists for this test alone, as the one of a managed Postgres does.
// The certificate is for a name and not for the address the test dials,
// which is how a Cloud SQL instance on a private address looks.
func TestTLS(t *testing.T) {
	trusted, other := rootstest.NewAuthority(t, "the instance's authority"), rootstest.NewAuthority(t, "another authority")
	certificate, key := trusted.Issue(t, []string{"db.test"})

	address := startTLS(t, certificate, key)

	cases := []struct {
		name       string
		mode       string
		authority  string
		serverName string
		password   string
		// wantErr is a part of the message, with its advice. Empty means
		// that the database has to work.
		wantErr string
	}{
		{name: "the authority alone", mode: "verify-ca", authority: trusted.PEM},
		{name: "the authority and the name", mode: "verify-full", authority: trusted.PEM, serverName: "db.test"},
		{name: "two authorities, as during a rotation", mode: "verify-ca", authority: other.PEM + trusted.PEM},
		{name: "encrypted and unchecked", mode: "require"},
		{name: "the name of the address, which the certificate isn't for", mode: "verify-full", authority: trusted.PEM, wantErr: "The certificate of Postgres is not for \"127.0.0.1\", the name from `store.postgres.serverName` or the address."},
		{name: "another name", mode: "verify-full", authority: trusted.PEM, serverName: "other.test", wantErr: "The certificate of Postgres is not for \"other.test\""},
		{name: "another authority", mode: "verify-ca", authority: other.PEM, wantErr: "None of the certificate authorities in `store.postgres.ca`"},
		{name: "another authority and the right name", mode: "verify-full", authority: other.PEM, serverName: "db.test", wantErr: "None of the certificate authorities in `store.postgres.ca`"},
		{name: "the authorities of the system", mode: "verify-ca", wantErr: "x509"},
		{name: "a bundle without a certificate", mode: "verify-ca", authority: "not a certificate", wantErr: "`store.postgres.ca` holds no certificate."},
		{name: "the wrong password", mode: "verify-ca", authority: trusted.PEM, password: "guess", wantErr: "28P01"},
		{name: "no TLS", mode: "disable", wantErr: "28000"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			password := cmp.Or(tc.password, tlsPassword)
			options := []postgres.Option{postgres.WithPassword(func(context.Context) (string, humane.Error) { return password, nil })}

			if tc.authority != "" {
				options = append(options, postgres.WithAuthorities(roots.New("store.postgres.ca", fixed(tc.authority))))
			}

			database, openErr := postgres.Open(t.Context(), postgres.Settings{Address: address, Database: "aigw", Username: "postgres", TLS: tc.mode, ServerName: tc.serverName}, options...)
			if openErr != nil {
				t.Fatal(openErr.Display())
			}
			defer database.Close()

			_, statusErr := database.SchemaStatus(t.Context())

			if tc.wantErr != "" {
				if statusErr == nil || !strings.Contains(statusErr.Display(), tc.wantErr) {
					t.Fatalf("the error doesn't say %q: %s", tc.wantErr, display(statusErr))
				}

				return
			}

			if statusErr != nil {
				t.Fatal(statusErr.Display())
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
