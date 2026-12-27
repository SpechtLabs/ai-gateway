// Package exchange trades the token a person came to the gateway with for
// one an MCP server accepts, at an authorization server that both trust.
// The person is not asked, and the gateway keeps no token of theirs: what
// it gets is held in memory until it expires, on the replica that asked.
//
// Two flows are spoken. OAuth 2.0 Token Exchange is
// https://www.rfc-editor.org/rfc/rfc8693. The on-behalf-of flow of
// Microsoft Entra ID is
// https://learn.microsoft.com/entra/identity-platform/v2-oauth2-on-behalf-of-flow.
package exchange

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

const (
	// timeout bounds one request to an authorization server.
	timeout = 15 * time.Second

	// margin is how long before its end a token is no longer handed out.
	margin = time.Minute

	// shortest is how long a token is used whose lifetime the answer
	// doesn't say.
	shortest = 5 * time.Minute

	// maxKept bounds the tokens one replica holds.
	maxKept = 50_000

	// maxAnswer bounds an authorization server's answer.
	maxAnswer = 1 << 20

	// The names RFC 8693 and RFC 7523 give to grants and kinds of tokens.
	// None of them is a secret.
	grantExchange   = "urn:ietf:params:oauth:grant-type:token-exchange"
	grantJWTBearer  = "urn:ietf:params:oauth:grant-type:jwt-bearer"            //nolint:gosec // G101: the name of a grant, not a secret.
	typeAccessToken = "urn:ietf:params:oauth:token-type:access_token"          //nolint:gosec,golint-sl,nolintlint // G101, hardcodedcreds: the name of a kind of token, not a token.
	typeAssertion   = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer" //nolint:gosec // G101: the name of a kind of proof, not a secret.
)

// Server is how the token for one server is asked for.
type Server struct {
	// TokenURL is the token endpoint of the authorization server.
	TokenURL string

	// OnBehalfOf asks the way Entra wants it. Otherwise the request is
	// a token exchange of RFC 8693.
	OnBehalfOf bool

	// ClientID names the gateway there. Assertion or Secret prove it,
	// and a public client has neither.
	ClientID  string
	Assertion credential.Source
	Secret    credential.Source

	// Scope, Audience and Resource say what the token is for.
	Scope    string
	Audience string
	Resource string
}

// Doer sends a request. *http.Client is one.
type Doer interface {
	Do(request *http.Request) (*http.Response, error)
}

// kept is a token a replica holds for one person and server.
type kept struct {
	// wait lets one request ask at a time.
	wait sync.Mutex

	token   string
	expires time.Time

	// subject is the digest of the token it was exchanged for. A person
	// who signs in again gets a new exchange.
	subject [sha256.Size]byte
}

// Exchanger gets tokens for people. It is safe for concurrent use.
type Exchanger struct {
	servers map[string]Server
	doer    Doer
	clock   func() time.Time

	mutex sync.Mutex
	held  map[string]*kept
}

var _ upstream.Grants = (*Exchanger)(nil)

// Option configures an Exchanger.
type Option func(*Exchanger)

// WithClock sets the clock.
func WithClock(clock func() time.Time) Option {
	return func(exchanger *Exchanger) { exchanger.clock = clock }
}

// WithDoer sets what sends the requests.
func WithDoer(doer Doer) Option {
	return func(exchanger *Exchanger) { exchanger.doer = doer }
}

// New returns an exchanger for the servers, by key.
func New(servers map[string]Server, options ...Option) *Exchanger {
	exchanger := &Exchanger{servers: servers, clock: time.Now, held: map[string]*kept{}, doer: &http.Client{
		Timeout: timeout,
		// A token endpoint that redirects would get the person's token
		// sent somewhere nobody configured.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}

	for _, option := range options {
		option(exchanger)
	}

	return exchanger
}

// Token implements upstream.Grants: the token the authorization server
// gives for the one the person came with.
func (exchanger *Exchanger) Token(ctx context.Context, user, server string) (string, humane.Error) {
	return exchanger.token(ctx, user, server, "")
}

// Renew implements upstream.Grants: a new exchange after the server
// refused a token. If the new one is the same, there is no other.
func (exchanger *Exchanger) Renew(ctx context.Context, user, server, refused string) (string, humane.Error) {
	token, tokenErr := exchanger.token(ctx, user, server, refused)
	if tokenErr != nil {
		return "", tokenErr
	}

	if token == refused {
		return "", refusedByServer(server)
	}

	return token, nil
}

func refusedByServer(server string) humane.Error {
	return humane.New("The MCP server "+server+" doesn't accept the token the authorization server gave for you.",
		"Ask an administrator to check `mcp.servers."+server+".exchange`: its scope or audience has to be what the server expects.")
}

// token returns the held token unless it is the refused one or about to
// end, and asks for a new one otherwise.
func (exchanger *Exchanger) token(ctx context.Context, user, server, refused string) (string, humane.Error) {
	target, known := exchanger.servers[server]
	subject := upstream.PersonOf(ctx).Token

	switch {
	case !known:
		return "", humane.New("The gateway exchanges no tokens for the MCP server "+server+".", "Set `mcp.servers."+server+".auth` to `exchange`.")
	case user == "" || subject == "":
		return "", humane.New("The MCP server "+server+" needs the token of your identity provider, and this request came without one.",
			"Connect your client with `aigw setup`, which sends that token. A client that signed in at the gateway in a browser has none.",
			"For a look at the server's tools, run `aigw mcp review "+server+" --check`.")
	}

	// A rule can name another audience than the configuration for some
	// people. Such a token is kept apart from the others.
	if audience := upstream.AudienceOf(ctx); audience != "" {
		target.Audience = audience
	}

	entry := exchanger.entry(server + "\x00" + user + "\x00" + target.Audience)

	entry.wait.Lock()
	defer entry.wait.Unlock()

	digest := sha256.Sum256([]byte(subject))
	if entry.token != "" && entry.token != refused && entry.subject == digest && exchanger.clock().Before(entry.expires.Add(-margin)) {
		return entry.token, nil
	}

	asked := exchanger.clock()

	token, lasts, askErr := exchanger.ask(ctx, server, target, subject)
	if askErr != nil {
		return "", askErr
	}

	entry.token, entry.subject, entry.expires = token, digest, asked.Add(lasts)

	return token, nil
}

// entry returns the place of one person's token for one server.
func (exchanger *Exchanger) entry(key string) *kept {
	exchanger.mutex.Lock()
	defer exchanger.mutex.Unlock()

	if entry := exchanger.held[key]; entry != nil {
		return entry
	}

	if len(exchanger.held) >= maxKept {
		exchanger.makeRoom()
	}

	entry := &kept{}
	exchanger.held[key] = entry

	return entry
}

// makeRoom drops the tokens that ended, and every token if that frees
// nothing: the next call of each person asks again. The caller holds the
// mutex.
func (exchanger *Exchanger) makeRoom() {
	now := exchanger.clock()

	for key, entry := range exchanger.held {
		if entry.wait.TryLock() {
			if !now.Before(entry.expires) {
				delete(exchanger.held, key)
			}

			entry.wait.Unlock()
		}
	}

	if len(exchanger.held) >= maxKept {
		exchanger.held = map[string]*kept{}
	}
}

// form builds the request for a server's flow.
func form(ctx context.Context, server string, target Server, subject string) (url.Values, humane.Error) {
	values := url.Values{}

	if target.OnBehalfOf {
		values.Set("grant_type", grantJWTBearer)
		values.Set("assertion", subject)
		values.Set("requested_token_use", "on_behalf_of")
	} else {
		values.Set("grant_type", grantExchange)
		values.Set("subject_token", subject)
		values.Set("subject_token_type", typeAccessToken)
		values.Set("requested_token_type", typeAccessToken)
	}

	for name, value := range map[string]string{"client_id": target.ClientID, "scope": target.Scope, "audience": target.Audience, "resource": target.Resource} {
		if value != "" {
			values.Set(name, value)
		}
	}

	for name, source := range map[string]credential.Source{"client_assertion": target.Assertion, "client_secret": target.Secret} {
		if source == nil {
			continue
		}

		proof, proofErr := source.Token(ctx)
		if proofErr != nil {
			return nil, humane.Wrap(proofErr, "The gateway can't prove to the authorization server of the MCP server "+server+" who it is.",
				"Ask an administrator to check `mcp.servers."+server+".exchange.clientAssertion` or `clientSecret`.")
		}

		values.Set(name, proof)
	}

	if target.Assertion != nil {
		values.Set("client_assertion_type", typeAssertion)
	}

	return values, nil
}

// answer is what a token endpoint says, in success and in failure.
type answer struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	ExpiresIn   int64  `json:"expires_in"`
	Problem     string `json:"error"`
	Description string `json:"error_description"`
}

// ask exchanges the person's token and returns the new one and how long
// it lasts.
func (exchanger *Exchanger) ask(ctx context.Context, server string, target Server, subject string) (string, time.Duration, humane.Error) {
	values, formErr := form(ctx, server, target, subject)
	if formErr != nil {
		return "", 0, formErr
	}

	bounded, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	request, buildErr := http.NewRequestWithContext(bounded, http.MethodPost, target.TokenURL, strings.NewReader(values.Encode()))
	if buildErr != nil {
		return "", 0, humane.Wrap(buildErr, "The address of the authorization server of the MCP server "+server+" is not one.",
			"Ask an administrator to check `mcp.servers."+server+".exchange.tokenUrl`.")
	}

	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")

	response, sendErr := exchanger.doer.Do(request)
	if sendErr != nil {
		// The cause names the address and never the form.
		return "", 0, humane.New("The authorization server of the MCP server "+server+" can't be reached.", "Try again in a few seconds.")
	}

	defer func() { _ = response.Body.Close() }()

	content, _ := io.ReadAll(io.LimitReader(response.Body, maxAnswer))

	var got answer

	// An answer that is no JSON is handled as one without a token.
	_ = json.Unmarshal(content, &got)

	if response.StatusCode != http.StatusOK || got.AccessToken == "" {
		return "", 0, refusal(server, response.StatusCode, got)
	}

	if kind := got.TokenType; kind != "" && !strings.EqualFold(kind, "Bearer") {
		return "", 0, humane.New("The authorization server of the MCP server "+server+" gave a token of the kind "+shown(kind)+", which the gateway can't send.",
			"Ask an administrator to check `mcp.servers."+server+".exchange`: the gateway sends bearer tokens.")
	}

	lasts := time.Duration(got.ExpiresIn) * time.Second
	if lasts <= 0 {
		lasts = shortest
	}

	return got.AccessToken, lasts, nil
}

// refusal says why there is no token, in words for the person who calls.
// The description of the authorization server is passed on: it is written
// for that, and names codes an administrator can look up.
func refusal(server string, status int, got answer) humane.Error {
	described := ""
	if got.Description != "" {
		described = " It says: " + shown(got.Description)
	}

	switch got.Problem {
	case "invalid_grant", "interaction_required", "consent_required", "login_required":
		return humane.New("The authorization server gave no token for you for the MCP server "+server+"."+described,
			"Sign in again with `aigw login`: the token you came with may have ended, or lack what the exchange needs.",
			"If it stays, ask an administrator whether your account may use "+server+" and whether the gateway has consent for it.")
	case "invalid_client", "unauthorized_client":
		return humane.New("The authorization server of the MCP server "+server+" doesn't accept the gateway as a client."+described,
			"Ask an administrator to check `mcp.servers."+server+".exchange`: the client ID, and the assertion or secret that proves it.")
	case "invalid_scope", "invalid_target", "invalid_request", "unsupported_grant_type":
		return humane.New("The authorization server of the MCP server "+server+" refuses what the gateway asks for."+described,
			"Ask an administrator to check `mcp.servers."+server+".exchange`: the flow, and the scope, audience or resource.")
	}

	return humane.New("The authorization server of the MCP server "+server+" answered "+http.StatusText(status)+" and gave no token."+described,
		"Try again in a few seconds.", "If it stays, ask an administrator to check `mcp.servers."+server+".exchange.tokenUrl`.")
}

// shown cuts a text of an authorization server to what fits a message,
// on one line.
func shown(text string) string {
	const longest = 400

	text = strings.Join(strings.Fields(text), " ")
	if len(text) > longest {
		text = strings.ToValidUTF8(text[:longest], "") + "…"
	}

	return text
}
