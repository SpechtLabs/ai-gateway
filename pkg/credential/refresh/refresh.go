// Package refresh keeps tokens that expire.
//
// Callers ask for the token on every request. Shortly before it expires, one
// of them starts a refresh in the background and everybody keeps using the
// old one. Any number of callers cause one refresh at a time.
//
//	refresh.go  the Cache and its sources
//	entry.go    one token and its refresh
package refresh

import (
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
)

const (
	// defaultBefore is how long before the end a token is renewed.
	defaultBefore = 5 * time.Minute

	// fetchTimeout bounds one refresh.
	fetchTimeout = 30 * time.Second

	// retryDelay is the pause after a refresh failed while the old token
	// still works.
	retryDelay = 10 * time.Second
)

// Key says what a token is for. Two tokens that differ in any field are never
// mixed up.
type Key struct {
	// Identity is who logs in: a client ID, a role or a service account.
	Identity string

	// Tenant is the directory or organization of the identity.
	Tenant string

	// Audience is who the token is meant for.
	Audience string

	// Scope is what the token allows.
	Scope string
}

// Token is a secret with an end. Never log it.
type Token struct {
	// Value is the secret.
	Value string

	// KeyID and Session belong to the secret on AWS. They are empty
	// elsewhere.
	KeyID string

	// Session is the AWS session token.
	Session string

	// Expires is when the token stops working. Zero means never.
	Expires time.Time
}

// Fetch asks for a new token.
type Fetch func(ctx context.Context, key Key) (Token, humane.Error)

// Cache holds one token per Key.
type Cache struct {
	fetch  Fetch
	clock  func() time.Time
	before time.Duration

	mutex   sync.Mutex
	entries map[Key]*entry
}

// Option configures a Cache.
type Option func(*Cache)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(cache *Cache) { cache.clock = clock }
}

// WithRefreshBefore sets how long before the end a token is renewed. Tokens
// that don't live that long are renewed after half their life.
func WithRefreshBefore(before time.Duration) Option {
	return func(cache *Cache) { cache.before = before }
}

// New returns an empty cache.
func New(fetch Fetch, options ...Option) *Cache {
	cache := &Cache{fetch: fetch, clock: time.Now, before: defaultBefore, entries: map[Key]*entry{}}
	for _, option := range options {
		option(cache)
	}

	return cache
}

// Get returns the current token for the key.
func (cache *Cache) Get(ctx context.Context, key Key) (Token, humane.Error) {
	return cache.entry(key).get(ctx)
}

// Invalidate drops the token if it is still the current one.
func (cache *Cache) Invalidate(key Key, value string) {
	cache.entry(key).invalidate(func(token Token) bool { return token.Value == value })
}

// InvalidateKeyID is Invalidate for a rejected request that only shows the ID
// of the key, not the secret.
func (cache *Cache) InvalidateKeyID(key Key, keyID string) {
	cache.entry(key).invalidate(func(token Token) bool { return token.KeyID == keyID })
}

// Source returns a credential source for the key.
func (cache *Cache) Source(key Key) *Source {
	return &Source{cache: cache, key: key}
}

func (cache *Cache) entry(key Key) *entry {
	cache.mutex.Lock()
	defer cache.mutex.Unlock()

	found, exists := cache.entries[key]
	if !exists {
		found = &entry{cache: cache, key: key}
		cache.entries[key] = found
	}

	return found
}

// Source returns the tokens of one Key.
type Source struct {
	cache *Cache
	key   Key
}

var (
	_ credential.Source      = (*Source)(nil)
	_ credential.Invalidator = (*Source)(nil)
)

// Token implements credential.Source.
func (source *Source) Token(ctx context.Context) (string, humane.Error) {
	token, tokenErr := source.cache.Get(ctx, source.key)
	if tokenErr != nil {
		return "", tokenErr
	}

	return token.Value, nil
}

// Invalidate implements credential.Invalidator.
func (source *Source) Invalidate(token string) bool {
	source.cache.Invalidate(source.key, token)

	return true
}
