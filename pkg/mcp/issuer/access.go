package issuer

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// outage is how long a replica goes on accepting a token it has seen
	// while the shared state doesn't answer, as it does for everything
	// else it knows from there.
	outage = 5 * time.Minute

	// remembered is how many tokens a replica remembers for that.
	remembered = 10_000
)

// ErrNoToken means that a token of the gateway is unknown, expired or
// taken back. The client has to renew it or sign in again.
var ErrNoToken = humane.New("The token is no longer valid.", "Renew it, or sign in to the MCP server again from your program.")

// ErrOtherServer means that a token is fine and was issued for another
// MCP server.
var ErrOtherServer = humane.New("The token was issued for another MCP server.", "Sign in to this MCP server from your program.")

// Reader reads small values. The shared state has this method.
type Reader interface {
	// Take returns a value or nil, and removes it if asked to.
	Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error)
}

// Checker tells a replica who an access token stands for.
type Checker struct {
	values Reader
	clock  func() time.Time

	lock sync.Mutex
	seen map[string]sighting
}

type sighting struct {
	access Access
	at     time.Time
}

// NewChecker returns a checker that reads from the shared state.
func NewChecker(values Reader, clock func() time.Time) *Checker {
	return &Checker{values: values, clock: clock, seen: map[string]sighting{}}
}

// Issued reports whether a token looks like one of the gateway's own, so
// that no token of the identity provider is ever looked up here.
func Issued(token string) bool { return strings.HasPrefix(token, AccessPrefix) }

// Check returns who a token stands for at an MCP server, as their
// sign-in described them, and the name of the client that holds it. The
// error is ErrNoToken, ErrOtherServer or identity.ErrIssuerUnreachable.
func (checker *Checker) Check(ctx context.Context, token, server string) (identity.Principal, string, humane.Error) {
	hashed, now := digest(token), checker.clock()

	access, found, readErr := checker.read(ctx, hashed, now)
	if readErr != nil {
		return identity.Principal{}, "", readErr
	}

	if !found || !now.Before(access.Expires) {
		return identity.Principal{}, "", ErrNoToken
	}

	if access.Server != server {
		return identity.Principal{}, "", ErrOtherServer
	}

	return access.Person.Principal(), access.Client, nil
}

func (checker *Checker) read(ctx context.Context, hashed string, now time.Time) (Access, bool, humane.Error) {
	var access Access

	encoded, takeErr := checker.values.Take(ctx, accessKey(hashed), false)
	if takeErr != nil {
		checker.lock.Lock()
		known, wasSeen := checker.seen[hashed]
		checker.lock.Unlock()

		if wasSeen && now.Sub(known.at) < outage {
			return known.access, true, nil
		}

		return access, false, humane.Wrap(identity.ErrIssuerUnreachable, "The gateway can't check the token at the moment.", "Try again in a few seconds.")
	}

	checker.lock.Lock()
	defer checker.lock.Unlock()

	if encoded == nil || json.Unmarshal(encoded, &access) != nil {
		delete(checker.seen, hashed)

		return access, false, nil
	}

	if len(checker.seen) >= remembered {
		checker.seen = map[string]sighting{}
	}

	checker.seen[hashed] = sighting{access: access, at: now}

	return access, true, nil
}
