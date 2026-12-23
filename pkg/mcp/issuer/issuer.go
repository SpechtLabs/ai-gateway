// Package issuer makes the gateway the authorization server of its own MCP
// endpoints, for clients that can only sign in with OAuth.
//
// A client is sent to the gateway's web UI, where the person signs in at
// the identity provider as for everything else and says yes to this one
// client for this one MCP server. The client then gets a token of the
// gateway: random, bound to that server, and gone after an hour unless it
// is renewed. Nothing here is a key somebody could have made up or kept: a
// token only exists as a digest in the shared state and the database, and
// every use asks the directory again whether its person is still there.
//
//	issuer.go     the types and what the package needs from others
//	client.go     who a client is: entered, a metadata document, or registered
//	redirect.go   which addresses a browser may be sent back to
//	authorize.go  a request, the person's answer and the code
//	token.go      codes and refresh tokens become tokens
//	access.go     what a replica checks on every MCP request
//	metadata.go   the documents clients find all of this with
//	http.go       the routes
package issuer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// AccessPrefix starts every access token, RefreshPrefix every refresh
	// token and codePrefix every code. A scanner for leaked secrets can
	// look for them, and the gateway tells its own tokens from those of
	// the identity provider without trying to read them.
	AccessPrefix = "aigw_at_"
	// RefreshPrefix starts every refresh token.
	RefreshPrefix = "aigw_rt_"

	// responseCode is the one response type, and the name of the
	// parameter a code travels in.
	responseCode = "code"
	// methodNone is how a client without a secret authenticates.
	methodNone = "none"
	codePrefix = "aigw_ac_"

	// AccessLifetime is how long an access token works.
	AccessLifetime = time.Hour

	// RefreshGrace is how long a refresh token still works after it was
	// used. Several clients refresh from two processes at once, and the
	// slower one would lose its sign-in.
	RefreshGrace = 60 * time.Second

	// requestLifetime is how long a person has to answer a request.
	requestLifetime = 10 * time.Minute

	// codeLifetime is how long a client has to fetch its tokens.
	codeLifetime = time.Minute

	// usedLifetime is how long the gateway remembers which grant a code
	// led to, to take the grant back if the code shows up again.
	usedLifetime = 10 * time.Minute

	// Scope is the one permission there is: to use the MCP server the
	// token was issued for.
	Scope = "mcp"
)

// Values keeps small values for a while. The shared state has these
// methods.
type Values interface {
	// Put stores a value.
	Put(ctx context.Context, key string, value []byte, keep time.Duration) humane.Error

	// Take returns a value or nil, and removes it if asked to.
	Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error)
}

// Person is what a sign-in said about somebody: what the identity
// provider's token held, before the directory is asked.
type Person struct {
	// ID identifies them for good, as `issuer:user`.
	ID string `json:"id"`

	// Name is for people.
	Name string `json:"name,omitempty"`

	// Issuer is the configured name of the issuer.
	Issuer string `json:"issuer,omitempty"`

	// Groups are the groups of the token.
	Groups []string `json:"groups,omitempty"`
}

// PersonOf is the Person a caller is.
func PersonOf(principal identity.Principal) Person {
	return Person{ID: principal.ID, Name: principal.Name, Issuer: principal.Issuer, Groups: principal.Groups}
}

// Principal is the caller a Person is.
func (person Person) Principal() identity.Principal {
	return identity.Principal{ID: person.ID, Name: person.Name, Issuer: person.Issuer, Groups: person.Groups}
}

// Grant is one person's yes to one client for one MCP server.
type Grant struct {
	// ID identifies it.
	ID string

	// Person is who said yes, as their sign-in described them.
	Person Person

	// ClientID and ClientName are the client.
	ClientID, ClientName string

	// Server is the key of the MCP server.
	Server string

	// CreatedAt is when they said yes, UsedAt when the client last
	// renewed its token, and ExpiresAt when it has to ask again.
	CreatedAt, UsedAt, ExpiresAt time.Time
}

// Renewal is one refresh token of a grant, and the access token that was
// issued with it. Both are digests.
type Renewal struct {
	// Refresh and Access are the digests of the two tokens.
	Refresh, Access string

	// CreatedAt is when they were issued.
	CreatedAt time.Time

	// SupersededAt is when the refresh token was used, or zero.
	SupersededAt time.Time
}

// Grants keeps the grants and their tokens. The database implements it.
type Grants interface {
	// StartGrant stores a new grant with its first tokens.
	StartGrant(ctx context.Context, grant Grant, first Renewal) humane.Error

	// Renewal finds a refresh token and its grant. It reports false for
	// one it doesn't know.
	Renewal(ctx context.Context, refresh string) (Grant, Renewal, bool, humane.Error)

	// Renew marks a refresh token as used, unless it is already, and
	// stores the tokens that follow it.
	Renew(ctx context.Context, grant, used string, next Renewal) humane.Error

	// GrantsOf lists the grants of a person that have not expired.
	GrantsOf(ctx context.Context, user string, now time.Time) ([]Grant, humane.Error)

	// EndGrant deletes a grant and returns the digests of its access
	// tokens, so that they can be taken from the shared state. With a
	// user it only deletes a grant of theirs. It reports false for a
	// grant that isn't there.
	EndGrant(ctx context.Context, id, user string) (Grant, []string, bool, humane.Error)

	// GrantOfAccess finds the grant an access token belongs to.
	GrantOfAccess(ctx context.Context, access string) (string, bool, humane.Error)

	// RegisterClient stores a client that registered itself. It reports
	// false when there are as many as the gateway keeps.
	RegisterClient(ctx context.Context, client Client, now time.Time) (bool, humane.Error)

	// RegisteredClient finds one.
	RegisteredClient(ctx context.Context, id string) (Client, bool, humane.Error)
}

// digest is what the gateway stores of a token.
func digest(token string) string {
	sum := sha256.Sum256([]byte(token))

	return hex.EncodeToString(sum[:])
}

// secret returns a new random token with a prefix.
func secret(prefix string) string {
	return prefix + rand.Text() + rand.Text()
}

func accessKey(hashed string) string { return "mcp-access:" + hashed }

func requestKey(id string) string { return "mcp-authorize:" + digest(id) }

func codeKey(code string) string { return "mcp-code:" + digest(code) }

func usedKey(code string) string { return "mcp-code-used:" + digest(code) }
