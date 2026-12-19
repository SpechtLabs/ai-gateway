package login

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

const (
	keyringService = "aigw"
	keyringUser    = "session"

	// freshFor is how long a token has to last to be handed out.
	freshFor = time.Minute

	// lockRetry is the pause between attempts to get the lock.
	lockRetry = 50 * time.Millisecond
)

// Session is a sign-in. It contains secrets: keep it in the keychain only.
type Session struct {
	// Settings describe the app at the issuer.
	Settings Settings `json:"settings"`

	// TokenURL is where the session is refreshed.
	TokenURL string `json:"tokenUrl"`

	// Token is the current token for the gateway.
	Token string `json:"token"`

	// Expiry is when Token ends.
	Expiry time.Time `json:"expiry"`

	// RefreshToken gets the next one.
	RefreshToken string `json:"refreshToken"`

	// Gateway is the address the person signed in for. It is empty after a
	// sign-in with an issuer alone.
	Gateway string `json:"gateway,omitempty"`

	// Dashboard is the address of the gateway's web UI and admin API.
	Dashboard string `json:"dashboard,omitempty"`
}

// Keychain keeps one secret per service and user.
type Keychain interface {
	// Get returns the secret, or keyring.ErrNotFound.
	Get(service, user string) (string, error)

	// Set replaces the secret.
	Set(service, user, secret string) error

	// Delete removes the secret.
	Delete(service, user string) error
}

// systemKeychain is the keychain of the operating system.
type systemKeychain struct{}

var _ Keychain = systemKeychain{}

// Get implements Keychain.
func (systemKeychain) Get(service, user string) (string, error) {
	return keyring.Get(service, user)
}

// Set implements Keychain.
func (systemKeychain) Set(service, user, secret string) error {
	return keyring.Set(service, user, secret)
}

// Delete implements Keychain.
func (systemKeychain) Delete(service, user string) error {
	return keyring.Delete(service, user)
}

// Store keeps the session in the OS keychain.
type Store struct {
	keychain Keychain
	lockPath string
	clock    func() time.Time
}

// StoreOption configures a Store.
type StoreOption func(*Store)

// WithStoreClock injects the clock.
func WithStoreClock(clock func() time.Time) StoreOption {
	return func(store *Store) { store.clock = clock }
}

// WithKeychain replaces the keychain of the operating system.
func WithKeychain(keychain Keychain) StoreOption {
	return func(store *Store) { store.keychain = keychain }
}

// NewStore returns a store that keeps its lock file in directory.
func NewStore(directory string, options ...StoreOption) *Store {
	store := &Store{keychain: systemKeychain{}, lockPath: filepath.Join(directory, "aigw", "session.lock"), clock: time.Now}
	for _, option := range options {
		option(store)
	}

	return store
}

// Save replaces the session.
func (store *Store) Save(session *Session) humane.Error {
	encoded, encodeErr := json.Marshal(session) //nolint:gosec // The keychain is where the secrets belong.
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The session could not be encoded.", "Report this as a bug.")
	}

	if setErr := store.keychain.Set(keyringService, keyringUser, string(encoded)); setErr != nil {
		return humane.Wrap(setErr, "The session could not be saved in the keychain.", "Check that your keychain is unlocked.")
	}

	return nil
}

// Delete forgets the session.
func (store *Store) Delete() humane.Error {
	if deleteErr := store.keychain.Delete(keyringService, keyringUser); deleteErr != nil && !errors.Is(deleteErr, keyring.ErrNotFound) {
		return humane.Wrap(deleteErr, "The session could not be removed from the keychain.", "Check that your keychain is unlocked.")
	}

	return nil
}

// Fresh returns a token that lasts at least a minute. Several programs can
// ask at once, and an issuer may accept a refresh token only once, so a lock
// lets one of them refresh while the others wait for the result.
func (store *Store) Fresh(ctx context.Context) (string, humane.Error) {
	if mkdirErr := os.MkdirAll(filepath.Dir(store.lockPath), 0o700); mkdirErr != nil {
		return "", humane.Wrap(mkdirErr, "The directory for the lock file can't be created.", "Check the permissions of your cache directory.")
	}

	lock := flock.New(store.lockPath)
	if locked, lockErr := lock.TryLockContext(ctx, lockRetry); !locked {
		return "", humane.Wrap(lockErr, "Another `aigw` is still refreshing the session.", "Try again.")
	}
	defer func() { _ = lock.Unlock() }()

	session, loadErr := store.load()
	if loadErr != nil {
		return "", loadErr
	}

	if session.Expiry.Sub(store.clock()) > freshFor {
		return session.Token, nil
	}

	if refreshErr := session.refresh(ctx, store.clock()); refreshErr != nil {
		return "", refreshErr
	}

	return session.Token, store.Save(session)
}

// Addresses returns the gateway the person signed in for and its dashboard.
// Both are empty when the sign-in named only an issuer.
func (store *Store) Addresses() (string, string, humane.Error) {
	session, loadErr := store.load()
	if loadErr != nil {
		return "", "", loadErr
	}

	return session.Gateway, session.Dashboard, nil
}

func (store *Store) load() (*Session, humane.Error) {
	encoded, getErr := store.keychain.Get(keyringService, keyringUser)
	if getErr != nil {
		return nil, humane.Wrap(getErr, "You are not signed in.", "Run `aigw login`.")
	}

	session := &Session{}
	if decodeErr := json.Unmarshal([]byte(encoded), session); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "The saved session is damaged.", "Run `aigw login` again.")
	}

	return session, nil
}

// refresh gets the next token.
func (session *Session) refresh(ctx context.Context, now time.Time) humane.Error {
	if session.RefreshToken == "" {
		return humane.New("Your session has ended.", "Run `aigw login` again.")
	}

	app := oauth2.Config{ClientID: session.Settings.ClientID, ClientSecret: session.Settings.ClientSecret, Endpoint: oauth2.Endpoint{TokenURL: session.TokenURL}}

	token, refreshErr := app.TokenSource(issuerContext(ctx), &oauth2.Token{RefreshToken: session.RefreshToken}).Token()
	if refreshErr != nil {
		return humane.Wrap(refreshErr, "Your session could not be renewed.", "Run `aigw login` again.")
	}

	return session.take(token, now)
}

// take stores the issuer's answer.
func (session *Session) take(token *oauth2.Token, now time.Time) humane.Error {
	session.Token = token.AccessToken
	if session.Settings.Token == TokenID {
		identityToken, _ := token.Extra("id_token").(string)
		session.Token = identityToken
	}

	expiry := expiryOf(session.Token)
	if !expiry.After(now) {
		return humane.New("The issuer's token is not a valid JWT.", "Try the other kind: `--token id` or `--token access`.")
	}

	session.Expiry = expiry

	if token.RefreshToken != "" {
		session.RefreshToken = token.RefreshToken
	}

	return nil
}

// expiryOf reads when a JWT ends. The gateway verifies it, so this doesn't.
func expiryOf(token string) time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return time.Time{}
	}

	payload, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
	if decodeErr != nil {
		return time.Time{}
	}

	var claims struct {
		Expiry int64 `json:"exp"`
	}
	if parseErr := json.Unmarshal(payload, &claims); parseErr != nil {
		return time.Time{}
	}

	return time.Unix(claims.Expiry, 0)
}
