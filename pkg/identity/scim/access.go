package scim

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// issuedPrefix marks the tokens the gateway hands out itself, so that
	// they are looked up and everything else isn't.
	issuedPrefix = "aigw-scim-"

	// DefaultTokenLifetime is how long such a token works. Microsoft asks
	// for one to six hours.
	DefaultTokenLifetime = time.Hour

	// assertionType is how RFC 7523 names a signed token that proves who
	// the client is.
	assertionType = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"

	// maxForm bounds the body of a token request.
	maxForm = 64 << 10
)

// Secret returns a static bearer token, from wherever it is kept.
type Secret func(ctx context.Context) (string, humane.Error)

// Values keeps the tokens the gateway hands out, for every replica. Redis
// does, as for the sessions of the web UI.
type Values interface {
	// Put stores a value.
	Put(ctx context.Context, key string, value []byte, keep time.Duration) humane.Error

	// Take returns a value or nil, and removes it if asked to.
	Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error)
}

// Federation lets an identity provider trade a token it signed itself for a
// token of the gateway, so that neither side stores a secret. Microsoft
// Entra calls this workload identity federation.
type Federation struct {
	// Assertions checks the identity provider's token: its signature,
	// issuer, audience and whatever else was configured.
	Assertions identity.Verifier

	// ClientID is what the identity provider has to send as `client_id`.
	// Empty accepts any.
	ClientID string

	// Lifetime is how long a token of the gateway works.
	Lifetime time.Duration

	// Issued keeps the tokens.
	Issued Values
}

// Access decides who may call the server. A request gets in with any one of
// the three kinds of credential that are configured.
type Access struct {
	secrets    []Secret
	tokens     identity.Verifier
	federation *Federation
}

// AccessOption configures an Access.
type AccessOption func(*Access)

// WithSecrets accepts static bearer tokens. Two at once let one be replaced
// without a moment in which neither works.
func WithSecrets(secrets ...Secret) AccessOption {
	return func(access *Access) { access.secrets = secrets }
}

// WithTokens accepts signed tokens of issuers, such as the one Microsoft
// Entra sends when the secret field of the provisioning app is empty.
func WithTokens(tokens identity.Verifier) AccessOption {
	return func(access *Access) { access.tokens = tokens }
}

// WithFederation accepts tokens the gateway handed out at TokenPath.
func WithFederation(federation Federation) AccessOption {
	return func(access *Access) {
		if federation.Lifetime <= 0 {
			federation.Lifetime = DefaultTokenLifetime
		}

		access.federation = &federation
	}
}

// NewAccess returns an Access that lets nobody in until an option says who.
func NewAccess(options ...AccessOption) *Access {
	access := &Access{}

	for _, option := range options {
		option(access)
	}

	return access
}

// Client returns the name of the client that sent a request, for the audit
// log. The error is for the log too: the answer to the client says nothing
// about why.
func (access *Access) Client(request *http.Request) (string, humane.Error) {
	token, isBearer := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if token = strings.TrimSpace(token); !isBearer || token == "" {
		return "", humane.New("The request has no bearer token.", "Send the credential as `Authorization: Bearer <token>`.")
	}

	if name, known := access.static(request.Context(), token); known {
		return name, nil
	}

	if access.federation != nil && strings.HasPrefix(token, issuedPrefix) {
		return access.issued(request.Context(), token)
	}

	if access.tokens != nil && strings.Count(token, ".") == 2 {
		principal, verifyErr := access.tokens.Verify(request.Context(), token)
		if verifyErr != nil {
			return "", verifyErr
		}

		return principal.Issuer, nil
	}

	return "", humane.New("The bearer token is none this gateway accepts.", "Compare it with the secrets under `scim.tokens`, or set up `scim.issuers` or `scim.federation`.")
}

// static compares a token with every configured secret, and with all of
// them, so that the time it takes says nothing about which one matched or
// how much of it. Hashing first makes the lengths equal.
func (access *Access) static(ctx context.Context, token string) (string, bool) {
	given := sha256.Sum256([]byte(token))
	found := ""

	for place, secret := range access.secrets {
		wanted, readErr := secret(ctx)
		if readErr != nil || wanted == "" {
			continue
		}

		expected := sha256.Sum256([]byte(strings.TrimSpace(wanted)))
		if subtle.ConstantTimeCompare(given[:], expected[:]) == 1 {
			found = "token-" + string(rune('1'+place))
		}
	}

	return found, found != ""
}

func issuedKey(token string) string {
	sum := sha256.Sum256([]byte(token))

	return "scim-token:" + hex.EncodeToString(sum[:])
}

func (access *Access) issued(ctx context.Context, token string) (string, humane.Error) {
	client, takeErr := access.federation.Issued.Take(ctx, issuedKey(token), false)
	if takeErr != nil {
		return "", humane.Wrap(takeErr, "The token could not be looked up.", "Check that Redis is up.")
	}

	if client == nil {
		return "", humane.New("The token expired or was never handed out here.", "The identity provider gets a new one at "+TokenPath+" by itself.")
	}

	return string(client), nil
}

// grant is what a token request leads to: a client that may have a token, or
// a refusal in the words of RFC 6749, section 5.2.
type grant struct {
	// client is the name of the client, once its signed token was checked.
	client string

	// clientID is the `client_id` of the request, bounded, for the audit log.
	clientID string

	status            int
	code, description string
}

func denied(status int, code, description string) grant {
	return grant{status: status, code: code, description: description}
}

// exchange checks a request to TokenPath: the client credentials grant of
// RFC 6749 with a signed token as the credential (RFC 7523, section 2.2).
// It changes nothing.
func (access *Access) exchange(writer http.ResponseWriter, request *http.Request) grant {
	request.Body = http.MaxBytesReader(writer, request.Body, maxForm)

	if parseErr := request.ParseForm(); parseErr != nil {
		return denied(http.StatusBadRequest, "invalid_request", "The body is not a form.")
	}

	form := request.PostForm
	clientID := printable(form.Get("client_id"))

	var answer grant

	switch {
	case form.Get("grant_type") != "client_credentials":
		answer = denied(http.StatusBadRequest, "unsupported_grant_type", "Use grant_type=client_credentials.")
	case form.Get("client_assertion_type") != assertionType || form.Get("client_assertion") == "":
		answer = denied(http.StatusBadRequest, "invalid_request", "Send the signed token as client_assertion, with client_assertion_type="+assertionType+".")
	case access.federation.ClientID != "" && subtle.ConstantTimeCompare([]byte(form.Get("client_id")), []byte(access.federation.ClientID)) != 1:
		answer = denied(http.StatusUnauthorized, "invalid_client", "The client_id is not the one this gateway expects.")
	default:
		principal, verifyErr := access.federation.Assertions.Verify(request.Context(), form.Get("client_assertion"))
		if verifyErr != nil {
			// The message of a verifier is written for the one who holds
			// the token and names no secret.
			answer = denied(http.StatusUnauthorized, "invalid_client", verifyErr.Error())
		} else {
			answer = grant{client: principal.Issuer}
		}
	}

	answer.clientID = clientID

	return answer
}

// issue makes a token for a client and keeps its hash.
func (access *Access) issue(ctx context.Context, client string) (string, humane.Error) {
	token := issuedPrefix + rand.Text() + rand.Text()

	if putErr := access.federation.Issued.Put(ctx, issuedKey(token), []byte(client), access.federation.Lifetime); putErr != nil {
		return "", humane.Wrap(putErr, "The token could not be stored.", "Check that Redis is up.")
	}

	return token, nil
}

// revoke takes back a token that was made and never handed out.
func (access *Access) revoke(ctx context.Context, token string) {
	_, _ = access.federation.Issued.Take(ctx, issuedKey(token), true)
}

// printable bounds a text a caller chose, for the audit log.
func printable(value string) string {
	const most = 128

	kept := strings.Map(func(character rune) rune {
		if character < ' ' || character > '~' {
			return -1
		}

		return character
	}, value)

	return kept[:min(len(kept), most)]
}
