// Package signer signs the short tokens an MCP server with `auth: signed`
// gets: a JWT that says who calls, issued by the gateway.
//
// No key is configured. Every replica makes its own key pair when it
// starts, keeps the private half in memory, and publishes the public half
// through Redis, so that any replica can hand all public keys to a server
// that checks a signature. A replica replaces its key once a day. A key
// that is no longer published is one no token can still be valid for.
package signer

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// Path is where the gateway serves its public keys.
	Path = "/.well-known/jwks.json"

	// Lifetime is how long a token is valid. A call carries a new one.
	Lifetime = 5 * time.Minute

	// PublishEvery is how often a replica says that its key is in use.
	// It is also how long a server refuses this replica's tokens after
	// Redis lost its data, which the end-to-end suite found: until the
	// key is back with the others, nobody can check a token signed with
	// it. One small write every ten seconds is a low price for that.
	PublishEvery = 10 * time.Second

	// rotateAfter is how long a replica signs with one key.
	rotateAfter = 24 * time.Hour

	// published is how long a key stays with the others after a replica
	// said last that it uses it. A replica that died is gone from the
	// list after this, and its last token ended before.
	published = 3*PublishEvery + 2*Lifetime

	// listed is how long the list of the other replicas' keys is used
	// before Redis is asked again. The address needs no sign-in, so
	// it must not cost a Redis call per request.
	listed = 2 * time.Second

	// maxGroups bounds the groups a token names. A person in hundreds of
	// groups would otherwise make a header no server accepts.
	maxGroups = 200

	idBytes = 16
)

// Server is what a token for one server says.
type Server struct {
	// Audience is the token's audience: the server's own address, unless
	// its operator wants another name.
	Audience string

	// Groups adds the person's groups to the token.
	Groups bool
}

// pair is a key a replica signs with.
type pair struct {
	id     string
	signer jose.Signer
	public []byte
	since  time.Time
}

// Signer signs tokens and serves the public keys. It is safe for
// concurrent use.
type Signer struct {
	issuer  string
	keyring state.Keyring
	servers map[string]Server
	clock   func() time.Time

	mutex    sync.Mutex
	current  *pair
	previous *pair
	others   map[string][]byte
	asked    time.Time
}

var _ upstream.Grants = (*Signer)(nil)

// Option configures a Signer.
type Option func(*Signer)

// WithClock sets the clock.
func WithClock(clock func() time.Time) Option {
	return func(signer *Signer) { signer.clock = clock }
}

// New returns a signer of tokens that name the issuer, which is the
// gateway's own address. Call MakeKey before the first token.
func New(issuer string, keyring state.Keyring, servers map[string]Server, options ...Option) *Signer {
	signer := &Signer{issuer: issuer, keyring: keyring, servers: servers, clock: time.Now}

	for _, option := range options {
		option(signer)
	}

	return signer
}

// MakeKey makes the replica's key and publishes it. It fails only if no key
// can be made. A key that can't be published yet is published by Publish
// later: until then only this replica can hand it out.
func (signer *Signer) MakeKey(ctx context.Context) humane.Error {
	if rotateErr := signer.rotate(); rotateErr != nil {
		return rotateErr
	}

	_ = signer.Publish(ctx)

	return nil
}

// Publish says that the replica's keys are in use, and replaces a key
// that is a day old. Call it every PublishEvery.
func (signer *Signer) Publish(ctx context.Context) humane.Error {
	signer.mutex.Lock()
	due := signer.current == nil || signer.clock().Sub(signer.current.since) >= rotateAfter
	signer.mutex.Unlock()

	if due {
		if rotateErr := signer.rotate(); rotateErr != nil {
			return rotateErr
		}
	}

	signer.mutex.Lock()
	current, previous := signer.current, signer.previous
	signer.mutex.Unlock()

	// The key before goes on being published as long as a token it
	// signed can be valid.
	if previous != nil && signer.clock().Sub(current.since) < 2*Lifetime {
		if publishErr := signer.keyring.PublishKey(ctx, previous.id, previous.public, published); publishErr != nil {
			return publishErr
		}
	}

	return signer.keyring.PublishKey(ctx, current.id, current.public, published)
}

// rotate makes a new key and keeps the one before for the tokens it
// signed.
func (signer *Signer) rotate() humane.Error {
	private, makeErr := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if makeErr != nil {
		return humane.Wrap(makeErr, "The gateway could not make a key to sign with.", "Restart the replica.")
	}

	id := make([]byte, idBytes)
	if _, readErr := rand.Read(id); readErr != nil {
		return humane.Wrap(readErr, "The gateway could not name its key.", "Restart the replica.")
	}

	made := &pair{id: hex.EncodeToString(id), since: signer.clock()}
	key := jose.JSONWebKey{Key: private, KeyID: made.id, Algorithm: string(jose.ES256), Use: "sig"}

	signing, signerErr := jose.NewSigner(jose.SigningKey{Algorithm: jose.ES256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if signerErr != nil {
		return humane.Wrap(signerErr, "The gateway could not sign with its key.", "Restart the replica.")
	}

	public, encodeErr := json.Marshal(key.Public())
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The gateway could not write its public key.", "Restart the replica.")
	}

	made.signer, made.public = signing, public

	signer.mutex.Lock()
	signer.previous, signer.current = signer.current, made
	signer.mutex.Unlock()

	return nil
}

// claims are what a token says.
type claims struct {
	Issuer   string   `json:"iss"`
	Subject  string   `json:"sub"`
	Audience string   `json:"aud"`
	Expires  int64    `json:"exp"`
	Issued   int64    `json:"iat"`
	NotYet   int64    `json:"nbf"`
	ID       string   `json:"jti"`
	Name     string   `json:"name,omitempty"`
	Groups   []string `json:"groups,omitempty"`
}

// Token implements upstream.Grants: a new token that names the person, for
// the server alone.
func (signer *Signer) Token(ctx context.Context, user, server string) (string, humane.Error) {
	target, known := signer.servers[server]

	signer.mutex.Lock()
	current := signer.current
	signer.mutex.Unlock()

	switch {
	case !known:
		return "", humane.New("The gateway signs no tokens for the MCP server "+server+".", "Set `mcp.servers."+server+".auth` to `signed`.")
	case user == "":
		return "", humane.New("A token for the MCP server "+server+" has to name a person, and nobody is signed in.", "Sign in and try again.")
	case current == nil:
		return "", humane.New("The gateway has no key to sign with yet.", "Try again in a few seconds.")
	}

	id := make([]byte, idBytes)
	if _, readErr := rand.Read(id); readErr != nil {
		return "", humane.Wrap(readErr, "The gateway could not number a token.", "Try again.")
	}

	now, person := signer.clock(), upstream.PersonOf(ctx)
	said := claims{
		Issuer: signer.issuer, Subject: user, Audience: target.Audience, ID: hex.EncodeToString(id), Name: person.Name,
		Issued: now.Unix(), NotYet: now.Add(-time.Minute).Unix(), Expires: now.Add(Lifetime).Unix(),
	}

	if target.Groups {
		said.Groups = person.Groups[:min(len(person.Groups), maxGroups)]
	}

	// A struct of strings and numbers always encodes.
	payload, _ := json.Marshal(said)

	signed, signErr := current.signer.Sign(payload)
	if signErr != nil {
		return "", humane.Wrap(signErr, "The gateway could not sign a token for the MCP server "+server+".", "Try again.")
	}

	token, writeErr := signed.CompactSerialize()
	if writeErr != nil {
		return "", humane.Wrap(writeErr, "The gateway could not write a token for the MCP server "+server+".", "Try again.")
	}

	return token, nil
}

// Renew implements upstream.Grants. A server that refused a token the
// gateway signed a moment ago refuses the next one too.
func (signer *Signer) Renew(ctx context.Context, _, server, _ string) (string, humane.Error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return "", humane.Wrap(ctxErr, "The call to the MCP server "+server+" was given up.", "Try again.")
	}

	return "", humane.New("The MCP server "+server+" doesn't accept the tokens this gateway signs.",
		"Ask whoever runs the server to check tokens against "+signer.issuer+Path+", with the issuer "+signer.issuer+" and the audience "+signer.servers[server].Audience+".",
		"Check that the server's clock is right: a token is valid for "+Lifetime.String()+".")
}

// ServeHTTP answers with the public keys of all replicas, as a JSON Web
// Key Set. It needs no sign-in: public keys are what they are called.
func (signer *Signer) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	keys := signer.public(request.Context())

	ids := make([]string, 0, len(keys))
	for id := range keys {
		ids = append(ids, id)
	}

	slices.Sort(ids)

	set := struct {
		Keys []json.RawMessage `json:"keys"`
	}{Keys: make([]json.RawMessage, 0, len(ids))}

	for _, id := range ids {
		set.Keys = append(set.Keys, keys[id])
	}

	// Raw messages that were written as JSON encode.
	body, _ := json.Marshal(set)

	writer.Header().Set("Content-Type", "application/jwk-set+json")
	writer.Header().Set("Cache-Control", "public, max-age=60")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = writer.Write(body)
}

// public returns every key a token can be signed with now: this
// replica's, and those the others published.
func (signer *Signer) public(ctx context.Context) map[string][]byte {
	signer.mutex.Lock()
	stale := signer.clock().Sub(signer.asked) >= listed
	signer.mutex.Unlock()

	if stale {
		// Without Redis the last list goes on being used.
		others, listErr := signer.keyring.PublishedKeys(ctx)

		signer.mutex.Lock()
		signer.asked = signer.clock()

		if listErr == nil {
			signer.others = others
		}

		signer.mutex.Unlock()
	}

	signer.mutex.Lock()
	defer signer.mutex.Unlock()

	keys := make(map[string][]byte, len(signer.others)+2)

	for id, key := range signer.others {
		if json.Valid(key) {
			keys[id] = key
		}
	}

	for _, own := range []*pair{signer.previous, signer.current} {
		if own != nil && (own == signer.current || signer.clock().Sub(signer.current.since) < 2*Lifetime) {
			keys[own.id] = own.public
		}
	}

	return keys
}
