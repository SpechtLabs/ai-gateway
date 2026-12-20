package roots_test

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/roots"
	"github.com/spechtlabs/ai-gateway/pkg/credential/roots/rootstest"
)

// step is one reading of the authorities in the life of a process.
type step struct {
	// after is how much later than the step before it happens.
	after time.Duration

	// holds is what the secret holds then. Empty means it can't be read.
	holds string

	// wantErr is a part of the error. Empty means there is a pool.
	wantErr string

	// wantReads is how often the secret was read by then.
	wantReads int

	// wantTrusted are the authorities in the pool, by number.
	wantTrusted int
}

func TestBundle(t *testing.T) {
	t.Parallel()

	first, second := rootstest.NewAuthority(t, "first").PEM, rootstest.NewAuthority(t, "second").PEM

	cases := []struct {
		name  string
		steps []step
	}{
		{name: "is read once for a burst of connections", steps: []step{
			{holds: first, wantReads: 1, wantTrusted: 1},
			{after: time.Second, holds: first + second, wantReads: 1, wantTrusted: 1},
			{after: 58 * time.Second, holds: first + second, wantReads: 1, wantTrusted: 1},
		}},
		{name: "takes a new authority after the interval", steps: []step{
			{holds: first, wantReads: 1, wantTrusted: 1},
			{after: roots.Interval, holds: first + second, wantReads: 2, wantTrusted: 2},
			{after: roots.Interval, holds: second, wantReads: 3, wantTrusted: 1},
		}},
		{name: "keeps what worked while the secret can't be read", steps: []step{
			{holds: first, wantReads: 1, wantTrusted: 1},
			{after: roots.Interval, wantReads: 2, wantTrusted: 1},
			// The next connection asks again, without waiting.
			{after: time.Second, holds: first + second, wantReads: 3, wantTrusted: 2},
		}},
		{name: "keeps what worked while the secret holds something else", steps: []step{
			{holds: first, wantReads: 1, wantTrusted: 1},
			{after: roots.Interval, holds: "not a certificate", wantReads: 2, wantTrusted: 1},
		}},
		{name: "fails when it never worked", steps: []step{
			{wantErr: "Check `state.redis.ca` and what it points to.", wantReads: 1},
			{holds: "not a certificate", wantErr: "`state.redis.ca` holds no certificate.", wantReads: 2},
			{holds: first, wantReads: 3, wantTrusted: 1},
		}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var (
				now   = time.Date(2026, time.December, 20, 12, 0, 0, 0, time.UTC)
				holds string
				reads int
			)

			bundle := roots.New("state.redis.ca", func(context.Context) (string, humane.Error) {
				reads++

				if holds == "" {
					return "", humane.New("The secret can't be read.", "Wait.")
				}

				return holds, nil
			}, roots.WithClock(func() time.Time { return now }))

			for index, step := range tc.steps {
				now, holds = now.Add(step.after), step.holds

				pool, poolErr := bundle.Pool(t.Context())

				switch {
				case step.wantErr != "":
					if poolErr == nil || !strings.Contains(poolErr.Display(), step.wantErr) {
						t.Fatalf("step %d: the error doesn't say %q: %v", index+1, step.wantErr, poolErr)
					}
				case poolErr != nil:
					t.Fatalf("step %d: %s", index+1, poolErr.Display())
				case trusted(t, pool, first, second) != step.wantTrusted:
					t.Fatalf("step %d: %d authorities are trusted, want %d", index+1, trusted(t, pool, first, second), step.wantTrusted)
				}

				if reads != step.wantReads {
					t.Fatalf("step %d: the secret was read %d times, want %d", index+1, reads, step.wantReads)
				}
			}
		})
	}
}

// trusted counts the authorities that the pool accepts.
func trusted(t *testing.T, pool *x509.CertPool, authorities ...string) int {
	t.Helper()

	count := 0

	for _, authority := range authorities {
		block, _ := pem.Decode([]byte(authority))

		certificate, parseErr := x509.ParseCertificate(block.Bytes)
		if parseErr != nil {
			t.Fatal(parseErr)
		}

		if _, verifyErr := certificate.Verify(x509.VerifyOptions{Roots: pool}); verifyErr == nil {
			count++
		}
	}

	return count
}
