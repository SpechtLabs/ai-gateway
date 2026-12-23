// Package oauth is the gateway as an OAuth client of an MCP server's
// authorization server: it finds that server, registers itself, asks a
// person for their consent and trades codes and refresh tokens for access
// tokens.
//
// Everything a server says about where its authorization server is decides
// where the gateway sends codes, secrets and refresh tokens. So nothing
// here is believed further than it must be: every address is called
// through the caller's HTTP client, which refuses private addresses and
// redirects, an issuer has to be the one that was asked, and the endpoints
// that were found once are kept by the caller and not looked up again.
package oauth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/vault"
)

const (
	// callTimeout bounds one request to an authorization server.
	callTimeout = 10 * time.Second

	// maxDocument is how much of an answer is read.
	maxDocument = 1 << 20

	methodNone  = "none"
	methodBasic = "client_secret_basic"
	methodPost  = "client_secret_post"
)

// Metadata is what was found out about the authorization server of one
// MCP server.
type Metadata struct {
	// Issuer names the authorization server.
	Issuer string

	// The endpoints. Registration and revocation are optional.
	AuthorizationEndpoint string
	TokenEndpoint         string
	RegistrationEndpoint  string
	RevocationEndpoint    string

	// Resource is what the MCP server calls itself.
	Resource string

	// Scopes are what the MCP server asks for.
	Scopes []string

	// SaysIssuer is true if answers name the issuer (RFC 9207).
	SaysIssuer bool

	// Methods are the ways a client may prove itself at the token
	// endpoint. Empty means the default, HTTP Basic.
	Methods []string

	// Documents is true if a client may be an address of a metadata
	// document instead of a registration.
	Documents bool
}

// Grant is what a token endpoint answered.
type Grant struct {
	// Access is the token for the MCP server.
	Access string

	// Refresh gets the next one. Empty if the answer had none, which for a
	// refresh means that the old one stays.
	Refresh string

	// Scopes are what was granted, if the answer said so.
	Scopes []string

	// ExpiresAt is when the access token ends. Zero if the answer didn't
	// say.
	ExpiresAt time.Time
}

// Client talks to authorization servers. It is safe for concurrent use.
type Client struct {
	doer   *http.Client
	clock  func() time.Time
	agent  string
	secure bool
}

// Option changes how a client is built.
type Option func(*Client)

// WithClock sets the clock, for tests.
func WithClock(clock func() time.Time) Option {
	return func(client *Client) { client.clock = clock }
}

// WithVersion names the gateway's version to the servers.
func WithVersion(version string) Option {
	return func(client *Client) { client.agent = "aigw/" + version }
}

// WithPlainHTTP accepts endpoints without TLS, for servers inside a
// private network and for development.
func WithPlainHTTP(allowed bool) Option {
	return func(client *Client) { client.secure = !allowed }
}

// New returns a client that calls through the doer, which decides which
// addresses may be reached at all.
func New(doer *http.Client, options ...Option) *Client {
	client := &Client{doer: doer, clock: time.Now, agent: "aigw", secure: true}

	for _, option := range options {
		option(client)
	}

	return client
}

// Verifier returns a PKCE verifier and its S256 challenge.
func Verifier() (string, string, humane.Error) {
	verifier, randErr := Random()
	if randErr != nil {
		return "", "", randErr
	}

	digest := sha256.Sum256([]byte(verifier))

	return verifier, base64.RawURLEncoding.EncodeToString(digest[:]), nil
}

// Random returns 32 random bytes as text, for a state or a verifier.
func Random() (string, humane.Error) {
	raw := make([]byte, 32)
	if _, randErr := rand.Read(raw); randErr != nil {
		return "", humane.Wrap(randErr, "The system has no random numbers.", "Check the operating system.")
	}

	return base64.RawURLEncoding.EncodeToString(raw), nil
}

// AuthorizationURL is where a person gives their consent.
func AuthorizationURL(registration vault.Registration, redirect, state, challenge string, scopes []string) string {
	query := url.Values{
		"response_type": {"code"}, "client_id": {registration.ClientID}, "redirect_uri": {redirect},
		"state": {state}, "code_challenge": {challenge}, "code_challenge_method": {"S256"},
	}

	if len(scopes) > 0 {
		query.Set("scope", strings.Join(scopes, " "))
	}

	if registration.Resource != "" {
		query.Set("resource", registration.Resource)
	}

	separator := "?"
	if strings.Contains(registration.AuthorizationEndpoint, "?") {
		separator = "&"
	}

	return registration.AuthorizationEndpoint + separator + query.Encode()
}

// Exchange trades the code of a consent for tokens.
func (client *Client) Exchange(ctx context.Context, registration vault.Registration, redirect, code, verifier string) (Grant, humane.Error) {
	return client.token(ctx, registration, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {redirect}, "code_verifier": {verifier},
	})
}

// Refresh trades a refresh token for the next tokens. It fails with an
// InvalidGrantError if the authorization server no longer accepts it.
func (client *Client) Refresh(ctx context.Context, registration vault.Registration, refresh string) (Grant, humane.Error) {
	return client.token(ctx, registration, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {refresh}})
}

// Revoke tells the authorization server that a token is no longer wanted.
// Not every server has an endpoint for it, which is reported as false.
func (client *Client) Revoke(ctx context.Context, registration vault.Registration, token string) (bool, humane.Error) {
	if registration.RevocationEndpoint == "" || token == "" {
		return false, nil
	}

	status, _, _, callErr := client.post(ctx, registration, registration.RevocationEndpoint, url.Values{"token": {token}})
	if callErr != nil {
		return false, callErr
	}

	if status/100 != 2 {
		return false, humane.New(fmt.Sprintf("The authorization server answered %d to the revocation.", status),
			"The token is deleted here either way. Revoke it at the server itself if it has to end there too.")
	}

	return true, nil
}

// tokenAnswer is the body of a token endpoint.
type tokenAnswer struct {
	AccessToken  string          `json:"access_token"`
	RefreshToken string          `json:"refresh_token"`
	TokenType    string          `json:"token_type"`
	ExpiresIn    json.Number     `json:"expires_in"`
	Scope        string          `json:"scope"`
	Error        string          `json:"error"`
	Description  string          `json:"error_description"`
	Rest         json.RawMessage `json:"-"`
}

func (client *Client) token(ctx context.Context, registration vault.Registration, form url.Values) (Grant, humane.Error) {
	if registration.Resource != "" {
		form.Set("resource", registration.Resource)
	}

	status, _, body, callErr := client.post(ctx, registration, registration.TokenEndpoint, form)
	if callErr != nil {
		return Grant{}, callErr
	}

	var answer tokenAnswer

	// Some servers answer 200 with an error in the body, and some answer
	// an error with a body that is no JSON.
	parseErr := json.Unmarshal(body, &answer)

	switch {
	case answer.Error == "invalid_grant":
		return Grant{}, &InvalidGrantError{Description: clean(answer.Description)}
	case answer.Error == "invalid_client":
		return Grant{}, &InvalidClientError{Description: clean(answer.Description)}
	case answer.Error != "":
		return Grant{}, humane.New(fmt.Sprintf("The authorization server refused with %q: %s", clean(answer.Error), clean(answer.Description)),
			"Check the client and the scopes in the server's `oauth` settings.")
	case status/100 != 2 || parseErr != nil || answer.AccessToken == "":
		return Grant{}, humane.New(fmt.Sprintf("The authorization server answered %d without a token.", status),
			"Try again.", "Check the server's `oauth` settings if it keeps happening.")
	case answer.TokenType != "" && !strings.EqualFold(answer.TokenType, "bearer"):
		return Grant{}, humane.New(fmt.Sprintf("The authorization server issued a token of the type %q.", clean(answer.TokenType)),
			"The gateway can only send bearer tokens. Ask the server's owner for a client that gets one.")
	}

	grant := Grant{Access: answer.AccessToken, Refresh: answer.RefreshToken, Scopes: scopes(answer.Scope)}

	if seconds, numberErr := answer.ExpiresIn.Int64(); numberErr == nil && seconds > 0 {
		grant.ExpiresAt = client.clock().Add(time.Duration(seconds) * time.Second)
	}

	return grant, nil
}

// post sends a form as the gateway's client.
func (client *Client) post(ctx context.Context, registration vault.Registration, address string, form url.Values) (int, http.Header, []byte, humane.Error) {
	header := http.Header{"Content-Type": {"application/x-www-form-urlencoded"}}

	switch {
	case registration.ClientSecret == "":
		form.Set("client_id", registration.ClientID)
	case registration.PostsSecret:
		form.Set("client_id", registration.ClientID)
		form.Set("client_secret", registration.ClientSecret)
	default:
		basic := url.QueryEscape(registration.ClientID) + ":" + url.QueryEscape(registration.ClientSecret)
		header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(basic)))
	}

	return client.call(ctx, http.MethodPost, address, header, []byte(form.Encode()))
}

// call sends one request and reads at most maxDocument of the answer.
func (client *Client) call(ctx context.Context, method, address string, header http.Header, body []byte) (int, http.Header, []byte, humane.Error) {
	if checkErr := client.usable(address); checkErr != nil {
		return 0, nil, nil, checkErr
	}

	bounded, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()

	request, buildErr := http.NewRequestWithContext(bounded, method, address, strings.NewReader(string(body)))
	if buildErr != nil {
		return 0, nil, nil, humane.Wrap(buildErr, "An address of the authorization server can't be used.", "Check the server's `oauth` settings.")
	}

	if header != nil {
		request.Header = header
	}

	request.Header.Set("Accept", "application/json")
	request.Header.Set("User-Agent", client.agent)

	answer, sendErr := client.doer.Do(request)
	if sendErr != nil {
		return 0, nil, nil, humane.Wrap(sendErr, fmt.Sprintf("The authorization server at %s can't be reached.", hostOf(address)),
			"Try again.", "Set `private: true` on the server if its authorization server is inside your network.")
	}

	defer func() { _ = answer.Body.Close() }()

	content, readErr := io.ReadAll(io.LimitReader(answer.Body, maxDocument+1))
	if readErr != nil || len(content) > maxDocument {
		return 0, nil, nil, humane.New(fmt.Sprintf("The answer of the authorization server at %s can't be read, or is larger than 1 MiB.", hostOf(address)), "Try again.")
	}

	return answer.StatusCode, answer.Header, content, nil
}

// usable refuses addresses the gateway doesn't send secrets to.
func (client *Client) usable(address string) humane.Error {
	parsed, parseErr := url.Parse(address)
	if parseErr != nil || parsed.Host == "" || parsed.User != nil || parsed.Scheme != "https" && (parsed.Scheme != "http" || client.secure) {
		return humane.New(fmt.Sprintf("The authorization server names the address %q, which the gateway doesn't call.", clean(address)),
			"An address has to use https. Set `private: true` on the server if it is inside your network and speaks plain http.")
	}

	return nil
}

func hostOf(address string) string {
	parsed, parseErr := url.Parse(address)
	if parseErr != nil {
		return "an unreadable address"
	}

	return parsed.Host
}

// scopes splits what a server granted. GitHub separates with commas.
func scopes(granted string) []string {
	found := strings.FieldsFunc(granted, func(sign rune) bool { return sign == ' ' || sign == ',' })
	slices.Sort(found)

	return slices.Compact(found)
}

// clean makes text of a server safe to show: short, and without anything
// that isn't printable.
func clean(text string) string {
	kept := strings.Map(func(sign rune) rune {
		if sign < ' ' || sign == 0x7f {
			return -1
		}

		return sign
	}, text)

	if len(kept) > 200 {
		kept = kept[:200]
	}

	return kept
}
