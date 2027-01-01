// Package session signs people in to the web UI and recognizes them on later
// requests. Programs send a token instead, and the same Manager takes both.
//
//	session.go  who sent a request
//	signin.go   the way through the issuer and back
//	cookies.go  the cookies
//
// The browser only holds a random ID. What belongs to it is in the shared
// state, under a hash of the ID, so reading the state doesn't help anyone to
// take over a session. Neither IDs nor tokens are ever logged.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// defaultIdle ends a session nobody uses. The open UI refreshes itself,
	// so this is about closed browsers.
	defaultIdle = time.Hour

	// defaultLifetime ends every session. Groups come from the sign-in, so
	// this is also how long a removed role can last.
	defaultLifetime = 12 * time.Hour
)

// Values keeps small values for a while. state.Admin has these methods.
type Values interface {
	// Put stores a value.
	Put(ctx context.Context, key string, value []byte, keep time.Duration) humane.Error

	// Take returns a value or nil, and removes it if asked to.
	Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error)
}

// Credential proves to the issuer who the gateway is. Set one field, or none
// for a public client.
type Credential struct {
	// Secret is a client secret.
	Secret string

	// Assertion is a signed token of the platform, instead of a secret.
	Assertion string
}

// Settings describe the app at the issuer.
type Settings struct {
	// Name is the issuer's name in the configuration.
	Name string

	// Issuer is the issuer's address.
	Issuer string

	// ClientID is the app's ID. The issuer has to list it as an audience.
	ClientID string

	// Scopes are requested at sign-in.
	Scopes []string

	// PublicURL is the address people open. `/auth/callback` below it is the
	// redirect address to register at the issuer.
	PublicURL string
}

// Caller is who sent a request.
type Caller struct {
	identity.Principal

	// Cookie is set when a browser sent the request by itself. Another site
	// could have caused it, so changes need more proof.
	Cookie bool

	// SignedIn is the caller as their sign-in described them, before the
	// directory was asked. Whatever outlives this request keeps this one,
	// and asks the directory again when it is used.
	SignedIn identity.Principal
}

// Manager signs people in and recognizes them.
type Manager struct {
	settings   Settings
	verifier   identity.Verifier
	values     Values
	credential func(ctx context.Context) (Credential, humane.Error)
	clock      func() time.Time
	idle       time.Duration
	lifetime   time.Duration
	logger     *otelzap.Logger
	apply      func(principal identity.Principal) (identity.Principal, humane.Error)
	signedIn   func(ctx context.Context, principal identity.Principal, at time.Time)

	mutex    sync.Mutex
	provider *oidc.Provider
}

// Option configures a Manager.
type Option func(*Manager)

// WithCredential sets how the gateway proves itself to the issuer. It is
// asked at every sign-in, because assertions expire.
func WithCredential(credential func(ctx context.Context) (Credential, humane.Error)) Option {
	return func(manager *Manager) { manager.credential = credential }
}

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(manager *Manager) { manager.clock = clock }
}

// WithIdle sets how long an unused session lasts.
func WithIdle(idle time.Duration) Option {
	return func(manager *Manager) { manager.idle = idle }
}

// WithLifetime sets how long any session lasts.
func WithLifetime(lifetime time.Duration) Option {
	return func(manager *Manager) { manager.lifetime = lifetime }
}

// WithDirectory sets what is asked about every caller after their token or
// their session was accepted: it adds groups, and refuses people whose
// account was disabled since. A session outlives its token, so without this
// a disabled person would stay signed in until the session ends.
func WithDirectory(apply func(principal identity.Principal) (identity.Principal, humane.Error)) Option {
	return func(manager *Manager) { manager.apply = apply }
}

// WithSignedIn sets what is told about every sign-in: the person the token
// named, and when. The admin role records them as a user with it. It
// returns nothing, so that no failure there refuses a sign-in.
func WithSignedIn(signedIn func(ctx context.Context, principal identity.Principal, at time.Time)) Option {
	return func(manager *Manager) { manager.signedIn = signedIn }
}

// WithLogger injects the logger.
func WithLogger(logger *otelzap.Logger) Option {
	return func(manager *Manager) { manager.logger = logger }
}

// New returns a manager.
func New(settings Settings, verifier identity.Verifier, values Values, options ...Option) *Manager {
	manager := &Manager{
		settings: settings, verifier: verifier, values: values,
		credential: func(context.Context) (Credential, humane.Error) { return Credential{}, nil },
		clock:      time.Now, idle: defaultIdle, lifetime: defaultLifetime, logger: otelzap.New(zap.NewNop()),
		apply:    func(principal identity.Principal) (identity.Principal, humane.Error) { return principal, nil },
		signedIn: func(context.Context, identity.Principal, time.Time) {},
	}
	for _, option := range options {
		option(manager)
	}

	return manager
}

// record is what the state holds about a session. It is written once, so
// that a request which is still running can't bring it back after sign-out.
type record struct {
	User    string    `json:"user"`
	Name    string    `json:"name"`
	Issuer  string    `json:"issuer"`
	Groups  []string  `json:"groups"`
	Expires time.Time `json:"expires"`
}

func signedOut() humane.Error {
	return humane.New("You aren't signed in.", "Sign in, or send the token from `aigw token` as `Authorization: Bearer <token>`.")
}

// Authenticate returns who sent the request. If the error is
// identity.ErrIssuerUnreachable or StateError, trying again can help.
// Otherwise the caller has to sign in.
func (manager *Manager) Authenticate(request *http.Request) (Caller, humane.Error) {
	if authorization := request.Header.Get("Authorization"); authorization != "" {
		token, isBearer := strings.CutPrefix(authorization, "Bearer ")
		if !isBearer {
			return Caller{}, signedOut()
		}

		principal, verifyErr := manager.verifier.Verify(request.Context(), token)
		if verifyErr != nil {
			return Caller{}, verifyErr
		}

		applied, applyErr := manager.apply(principal)

		return Caller{Principal: applied, SignedIn: principal}, applyErr
	}

	cookie, cookieErr := request.Cookie(manager.cookieName(sessionCookie))
	if cookieErr != nil || cookie.Value == "" {
		return Caller{}, signedOut()
	}

	return manager.resume(request.Context(), hash(cookie.Value))
}

// resume finds a session and keeps it from going idle. The time of the last
// use is a key of its own that expires.
func (manager *Manager) resume(ctx context.Context, key string) (Caller, humane.Error) {
	var found record

	used, usedErr := manager.values.Take(ctx, usedKey(key), false)
	if usedErr != nil {
		return Caller{}, newStateError(usedErr)
	}

	if used == nil {
		return Caller{}, signedOut()
	}

	if readErr := manager.read(ctx, sessionKey(key), false, &found); readErr != nil {
		return Caller{}, readErr
	}

	now := manager.clock()
	if !now.Before(found.Expires) {
		return Caller{}, signedOut()
	}

	// Once a minute is enough.
	if last, parseErr := time.Parse(time.RFC3339, string(used)); parseErr != nil || now.Sub(last) >= time.Minute {
		if putErr := manager.use(ctx, key, now); putErr != nil {
			return Caller{}, putErr
		}
	}

	// The session holds what the token said. What the directory says is
	// asked now, so that it is never older than a few seconds.
	signedIn := identity.Principal{ID: found.User, Name: found.Name, Issuer: found.Issuer, Groups: found.Groups}

	principal, applyErr := manager.apply(signedIn)
	if applyErr != nil {
		return Caller{}, applyErr
	}

	return Caller{Principal: principal, Cookie: true, SignedIn: signedIn}, nil
}

func (manager *Manager) use(ctx context.Context, key string, now time.Time) humane.Error {
	if putErr := manager.values.Put(ctx, usedKey(key), []byte(now.UTC().Format(time.RFC3339)), manager.idle); putErr != nil {
		return newStateError(putErr)
	}

	return nil
}

// start stores a new session and returns its ID.
func (manager *Manager) start(ctx context.Context, principal identity.Principal) (string, humane.Error) {
	identifier, now := rand.Text()+rand.Text(), manager.clock()

	stored := record{User: principal.ID, Name: principal.Name, Issuer: principal.Issuer, Groups: principal.Groups, Expires: now.Add(manager.lifetime)}
	if writeErr := manager.write(ctx, sessionKey(hash(identifier)), stored, manager.lifetime); writeErr != nil {
		return "", writeErr
	}

	return identifier, manager.use(ctx, hash(identifier), now)
}

// end removes a session. An unknown one is fine.
func (manager *Manager) end(ctx context.Context, identifier string) humane.Error {
	for _, key := range []string{sessionKey(hash(identifier)), usedKey(hash(identifier))} {
		if _, takeErr := manager.values.Take(ctx, key, true); takeErr != nil {
			return newStateError(takeErr)
		}
	}

	return nil
}

func (manager *Manager) write(ctx context.Context, key string, value any, keep time.Duration) humane.Error {
	encoded, encodeErr := json.Marshal(value)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The sign-in could not be stored.", "This is a bug. Please report it.")
	}

	if putErr := manager.values.Put(ctx, key, encoded, keep); putErr != nil {
		return newStateError(putErr)
	}

	return nil
}

func (manager *Manager) read(ctx context.Context, key string, remove bool, into any) humane.Error {
	encoded, takeErr := manager.values.Take(ctx, key, remove)
	if takeErr != nil {
		return newStateError(takeErr)
	}

	if encoded == nil || json.Unmarshal(encoded, into) != nil {
		return signedOut()
	}

	return nil
}

func hash(secret string) string {
	sum := sha256.Sum256([]byte(secret))

	return hex.EncodeToString(sum[:])
}

func sessionKey(hashed string) string { return "session:" + hashed }

func usedKey(hashed string) string { return "session-used:" + hashed }

func signInKey(state string) string { return "sign-in:" + hash(state) }

// callbackURL is where the issuer sends people back to.
func (manager *Manager) callbackURL() string {
	return strings.TrimSuffix(manager.settings.PublicURL, "/") + "/auth/callback"
}

// prefix is the path of the public address without a slash at the end. It is
// empty for a gateway with an address of its own.
func (manager *Manager) prefix() string {
	address, parseErr := url.Parse(manager.settings.PublicURL)
	if parseErr != nil {
		return ""
	}

	return strings.TrimRight(address.Path, "/")
}

// insecure reports whether this runs on the developer's own machine without
// TLS, where some browsers refuse secure cookies.
func (manager *Manager) insecure() bool {
	address, parseErr := url.Parse(manager.settings.PublicURL)

	return parseErr == nil && address.Scheme == "http" && (address.Hostname() == "localhost" || address.Hostname() == "127.0.0.1")
}
