package login

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gofrs/flock"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/zalando/go-keyring"
	"golang.org/x/oauth2"
)

const (
	keyringService = "aigw"
	keyringUser    = "session"

	// FreshFor is how long a token has to last to be handed out. A program
	// that keeps a token must ask again within this time, or it can send
	// one that has ended.
	FreshFor = time.Minute

	freshFor = FreshFor

	// lockRetry is the pause between attempts to get the lock.
	lockRetry = 50 * time.Millisecond

	// partSize is the most one keychain item holds. Windows takes 2,560
	// bytes for an item, and the library for macOS about 3,000. A session
	// with the tokens of a large issuer is longer, so it is spread over
	// several items.
	partSize = 1800

	// partsPrefix starts the first item of a session that has several.
	// The number of parts follows.
	partsPrefix = "parts:"

	// maxParts bounds a session at a size no issuer reaches.
	maxParts = 64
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

// Store keeps the session in the OS keychain. On a machine without one it
// keeps it in a file that only the owner can read, if it was given one.
type Store struct {
	keychain Keychain
	lockPath string
	clock    func() time.Time

	// file is the place for a machine without a keychain, and missing says
	// whether this is one.
	file    *sessionFile
	missing func() bool

	// choice settles once where the session is kept.
	choice   sync.Once
	chosen   Keychain
	usesFile bool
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

// WithSessionFile names the file that keeps the session on a machine
// without a keychain. Without this option such a machine can't sign in.
func WithSessionFile(path string) StoreOption {
	return func(store *Store) { store.file = &sessionFile{path: path} }
}

// WithKeychainProbe replaces the check for whether the machine has no
// keychain.
func WithKeychainProbe(missing func() bool) StoreOption {
	return func(store *Store) { store.missing = missing }
}

// NewStore returns a store that keeps its lock file in directory.
func NewStore(directory string, options ...StoreOption) *Store {
	store := &Store{keychain: systemKeychain{}, lockPath: filepath.Join(directory, "aigw", "session.lock"), clock: time.Now, missing: keychainMissing}
	for _, option := range options {
		option(store)
	}

	return store
}

// vault returns where the session is kept: the keychain, or the file when
// the machine has no keychain and the store has a file.
func (store *Store) vault() Keychain {
	store.choice.Do(func() {
		store.chosen = store.keychain

		if store.file != nil && store.missing() {
			store.chosen, store.usesFile = *store.file, true
		}
	})

	return store.chosen
}

// File returns the file that keeps the session, and whether it is in use
// because this machine has no keychain.
func (store *Store) File() (string, bool) {
	store.vault()

	if !store.usesFile {
		return "", false
	}

	return store.file.path, true
}

// Save replaces the session.
func (store *Store) Save(session *Session) humane.Error {
	encoded, encodeErr := json.Marshal(session) //nolint:gosec // The keychain is where the secrets belong.
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The session could not be encoded.", "Report this as a bug.")
	}

	first, parts := string(encoded), []string(nil)
	if len(encoded) > partSize {
		parts = split(string(encoded), partSize)
		first = partsPrefix + strconv.Itoa(len(parts))
	}

	if len(parts) > maxParts {
		return humane.New("The issuer's tokens are too long for the keychain.", "Report this as a bug, and name your identity provider.")
	}

	// The parts come first, so that a reader never finds a count without
	// them.
	for index, part := range parts {
		if setErr := store.vault().Set(keyringService, partName(index+1), part); setErr != nil {
			return saveFailed(setErr)
		}
	}

	if setErr := store.vault().Set(keyringService, keyringUser, first); setErr != nil {
		return saveFailed(setErr)
	}

	return store.forget(len(parts) + 1)
}

// saveFailed explains why the keychain took nothing.
func saveFailed(setErr error) humane.Error {
	if explained, isExplained := errors.AsType[humane.Error](setErr); isExplained {
		return explained
	}

	if errors.Is(setErr, keyring.ErrSetDataTooBig) {
		return humane.Wrap(setErr, "The session is too long for one entry of the keychain.", "Report this as a bug, and name your operating system.")
	}

	return humane.Wrap(setErr, "The session could not be saved in the keychain.", "Unlock your keychain and allow `aigw` to use it, then sign in again.")
}

// split cuts text into pieces of at most size bytes.
func split(text string, size int) []string {
	var parts []string
	for len(text) > size {
		parts = append(parts, text[:size])
		text = text[size:]
	}

	return append(parts, text)
}

// partName is the keychain user of a part. Parts count from 1.
func partName(number int) string {
	return keyringUser + "." + strconv.Itoa(number)
}

// forget removes the parts from a number on, which an earlier and longer
// session left behind.
func (store *Store) forget(from int) humane.Error {
	for number := from; number <= maxParts; number++ {
		deleteErr := store.vault().Delete(keyringService, partName(number))
		if errors.Is(deleteErr, keyring.ErrNotFound) {
			return nil
		}

		if deleteErr != nil {
			return removeFailed(deleteErr)
		}
	}

	return nil
}

// removeFailed explains why the session is still there.
func removeFailed(deleteErr error) humane.Error {
	if explained, isExplained := errors.AsType[humane.Error](deleteErr); isExplained {
		return explained
	}

	return humane.Wrap(deleteErr, "The session could not be removed from the keychain.", "Unlock your keychain and allow `aigw` to use it, then try again.")
}

// Delete forgets the session.
func (store *Store) Delete() humane.Error {
	if deleteErr := store.vault().Delete(keyringService, keyringUser); deleteErr != nil && !errors.Is(deleteErr, keyring.ErrNotFound) {
		return removeFailed(deleteErr)
	}

	if forgetErr := store.forget(1); forgetErr != nil {
		return forgetErr
	}

	// A file that an earlier sign-in left, before this machine had a
	// keychain, holds secrets too.
	if store.file != nil && !store.usesFile && store.file.exists() {
		if removeErr := os.Remove(store.file.path); removeErr != nil {
			return humane.Wrap(removeErr, "The session file "+store.file.path+" could not be removed.", "Delete it yourself: it holds an earlier sign-in.")
		}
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

	before := session.RefreshToken

	if refreshErr := session.refresh(ctx, store.clock()); refreshErr != nil {
		if session.RefreshToken != before {
			// The issuer already took the old refresh token. Without the
			// new one the next attempt could only fail.
			_ = store.Save(session)
		}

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
	encoded, getErr := store.vault().Get(keyringService, keyringUser)
	if getErr != nil {
		return nil, loadFailed(getErr)
	}

	if count, isSplit := strings.CutPrefix(encoded, partsPrefix); isSplit {
		joined, joinErr := store.join(count)
		if joinErr != nil {
			return nil, joinErr
		}

		encoded = joined
	}

	session := &Session{}
	if decodeErr := json.Unmarshal([]byte(encoded), session); decodeErr != nil {
		return nil, humane.Wrap(decodeErr, "The saved session is damaged.", "Run `aigw login` again.")
	}

	return session, nil
}

// loadFailed tells a person who never signed in from one whose keychain
// didn't answer. The first needs no cause; the second needs to know that
// the session may well be there.
func loadFailed(getErr error) humane.Error {
	if errors.Is(getErr, keyring.ErrNotFound) {
		return humane.New("You are not signed in.", "Run `aigw login https://ai.example.com`, with the address of your gateway.")
	}

	if explained, isExplained := errors.AsType[humane.Error](getErr); isExplained {
		return explained
	}

	return humane.Wrap(getErr, "The keychain of this machine didn't hand out your session.",
		"Unlock the keychain and allow `aigw` to read its entry, then try again.",
		"If the keychain stays closed, as it can over SSH, sign in again with `aigw login`.")
}

// join reads the parts of a session.
func (store *Store) join(count string) (string, humane.Error) {
	damaged := humane.New("The saved session is damaged.", "Run `aigw login` again.")

	parts, countErr := strconv.Atoi(count)
	if countErr != nil || parts < 1 || parts > maxParts {
		return "", damaged
	}

	var joined strings.Builder

	for number := 1; number <= parts; number++ {
		part, getErr := store.vault().Get(keyringService, partName(number))
		if getErr != nil {
			return "", damaged
		}

		joined.WriteString(part)
	}

	return joined.String(), nil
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

	takeErr := session.take(token, now)
	if takeErr == nil || !session.lacksIdentity(token) {
		return takeErr
	}

	// OpenID Connect lets an issuer leave the ID token out of a renewal.
	// Some hand it out when the renewal names the scopes of the sign-in,
	// `openid` among them, so that is tried once before giving up.
	again, renewed := session.renewWithScopes(ctx)
	if !renewed {
		return takeErr
	}

	return session.take(again, now)
}

// lacksIdentity reports whether the session needs an ID token that the
// issuer's answer doesn't have.
func (session *Session) lacksIdentity(token *oauth2.Token) bool {
	identityToken, _ := token.Extra("id_token").(string)

	return session.Settings.Token == TokenID && identityToken == ""
}

// maxTokenAnswer bounds what is read from the issuer.
const maxTokenAnswer = 1 << 20

// renewWithScopes asks for the next token and names the scopes of the
// sign-in, which the oauth2 package doesn't do for a renewal. It uses the
// session's refresh token, which is the new one if the issuer just handed
// one out. It reports whether an ID token came back.
func (session *Session) renewWithScopes(ctx context.Context) (*oauth2.Token, bool) {
	form := url.Values{
		"grant_type": {"refresh_token"}, "refresh_token": {session.RefreshToken},
		"client_id": {session.Settings.ClientID}, "scope": {strings.Join(session.Settings.Scopes, " ")},
	}
	if session.Settings.ClientSecret != "" {
		form.Set("client_secret", session.Settings.ClientSecret)
	}

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, session.TokenURL, strings.NewReader(form.Encode()))
	if requestErr != nil {
		return nil, false
	}

	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")

	response, sendErr := (&http.Client{Timeout: requestTimeout}).Do(request)
	if sendErr != nil {
		return nil, false
	}
	defer func() { _ = response.Body.Close() }()

	var answer struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
		IDToken      string `json:"id_token"`
	}

	if decodeErr := json.NewDecoder(io.LimitReader(response.Body, maxTokenAnswer)).Decode(&answer); decodeErr != nil {
		return nil, false
	}

	if response.StatusCode == http.StatusOK && answer.RefreshToken != "" {
		// Also when the rest is of no use: the issuer ended the one before.
		session.RefreshToken = answer.RefreshToken
	}

	if response.StatusCode != http.StatusOK || answer.IDToken == "" {
		return nil, false
	}

	token := &oauth2.Token{AccessToken: answer.AccessToken, RefreshToken: answer.RefreshToken}

	return token.WithExtra(map[string]any{"id_token": answer.IDToken}), true
}

// take stores the issuer's answer.
func (session *Session) take(token *oauth2.Token, now time.Time) humane.Error {
	// The refresh token comes first: an issuer that hands out a new one has
	// ended the old one, whatever else is wrong with its answer.
	if token.RefreshToken != "" {
		session.RefreshToken = token.RefreshToken
	}

	next := token.AccessToken

	if session.Settings.Token == TokenID {
		identityToken, _ := token.Extra("id_token").(string)
		if identityToken == "" {
			// OpenID Connect lets an issuer renew a session without a new
			// ID token. The old one stays in place until it ends.
			return humane.New("The issuer renewed your session without an ID token.",
				"Run `aigw login` again.",
				"If this happens every time, ask whoever runs the gateway whether it takes access tokens, and sign in with `aigw login --token access`.")
		}

		next = identityToken
	}

	expiry := expiryOf(next)
	if !expiry.After(now) {
		return humane.New("The issuer's token is not a valid JWT.", "Try the other kind: `--token id` or `--token access`.")
	}

	session.Token, session.Expiry = next, expiry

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
