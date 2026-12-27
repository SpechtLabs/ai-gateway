// Package upstream talks to one MCP server on behalf of the people who use
// it through the gateway.
//
//	upstream.go  sending a call
//	era.go       finding out which revision the server speaks
//	wire.go      the requests the gateway writes itself
//
// A server speaks either the revision without sessions or one of the older
// ones. The client finds out with the first call and remembers it. For an
// older server it keeps one session per person, opens it when needed and
// opens a new one when the server has forgotten it.
package upstream

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// DefaultTimeout bounds one call. Tools can run for minutes.
	DefaultTimeout = 5 * time.Minute

	// setupTimeout bounds the requests the gateway sends on its own:
	// asking for the revision and opening a session.
	setupTimeout = 20 * time.Second

	// factsLifetime is how long the answer about the revision is used.
	factsLifetime = 5 * time.Minute

	// sessionLifetime is how long an unused session with the server is
	// remembered.
	sessionLifetime = time.Hour

	// sharedLifetime is how long the other replicas find a session. A
	// replica extends it only every quarter of the lifetime, so it is
	// longer by that much: no replica may still use a session that the
	// others can no longer find.
	sharedLifetime = sessionLifetime + sessionLifetime/4

	// maxSessions bounds the sessions one replica remembers per server.
	maxSessions = 10000

	// maxSetupBody bounds the answers to the gateway's own requests.
	maxSetupBody = 1 << 20

	authorization = "Authorization"
)

// Facts are what a server says about itself.
type Facts struct {
	// Modern is true for a server of the revision without sessions.
	Modern bool

	// Version is the revision the gateway speaks with it.
	Version string

	// Capabilities, ServerInfo and Instructions are the server's own.
	Capabilities []byte
	ServerInfo   []byte
	Instructions string
}

// Call is one message of a client for the server.
type Call struct {
	// Owner keys the session with an older server. It names the person,
	// and their client's session if it has one.
	Owner string

	// User is the person who calls, as `issuer:user`. A server people
	// sign in to gets their own token.
	User string

	// Message is the parsed message and Body its bytes.
	Message rpc.Message
	Body    []byte

	// Modern is true if the client speaks the revision without sessions.
	// Its body then already carries what a modern server needs.
	Modern bool

	// Params are the client's `Mcp-Param-*` headers.
	Params http.Header

	// Input is which requests for input the client can show a person.
	// The server only asks for what it is told here. An owner always
	// comes with the same input.
	Input rpc.Input

	// Detached keeps a call to an older server going after ctx ends,
	// until the call's timeout or until the answer's body is closed. A
	// call that waits for a person's answer outlives the request it
	// came in.
	Detached bool
}

// Client talks to one server. It is safe for concurrent use.
type Client struct {
	name    string
	address string
	doer    *http.Client
	source  credential.Source
	grants  Grants
	route   Router
	header  string
	timeout time.Duration
	clock   func() time.Time
	agent   string

	// sse is true for a server of the older transport with one stream.
	sse bool

	// shared is where replicas keep the sessions with an older server,
	// so that one client has one session whichever replica it reaches.
	// Nil keeps them on this replica alone.
	shared state.Shared

	mutex    sync.Mutex
	facts    Facts
	known    time.Time
	sessions map[string]*session
	streams  map[string]*stream
}

// session is one session with an older server.
type session struct {
	id    string
	facts Facts
	used  time.Time

	// extended is when the shared copy was last kept for longer.
	extended time.Time
}

// Option changes how a client is built.
type Option func(*Client)

// WithCredential sends the secret of the source with every request, in the
// header. `Authorization` gets it as a bearer token.
func WithCredential(source credential.Source, header string) Option {
	return func(client *Client) {
		client.source = source

		if header != "" {
			client.header = http.CanonicalHeaderKey(header)
		}
	}
}

// Person is what the gateway knows of whoever calls beyond their ID. It
// travels in the context of a call, for the kinds of sign-in that tell a
// server who calls.
type Person struct {
	// Name is the sign-in name, if the identity provider gave one.
	Name string

	// Groups are the person's groups.
	Groups []string

	// Token is the identity provider's token the person's client sent,
	// or empty for a client that signed in at the gateway itself. Never
	// log it.
	Token string
}

type personKey struct{}

// WithPerson returns a context that says who calls.
func WithPerson(ctx context.Context, person Person) context.Context {
	return context.WithValue(ctx, personKey{}, person)
}

// PersonOf returns who calls, or an empty Person.
func PersonOf(ctx context.Context) Person {
	person, _ := ctx.Value(personKey{}).(Person)

	return person
}

// Grants hands out what a server gave to a person.
type Grants interface {
	// Token returns the person's access token for the server.
	Token(ctx context.Context, user, server string) (string, humane.Error)

	// Renew returns another token than the one the server just refused.
	Renew(ctx context.Context, user, server, refused string) (string, humane.Error)
}

// Router says how to sign in to a server for one person, before a request
// goes there. It returns who the token is for when a rule names somebody
// else than the configuration, and an error when the server must not be
// called for this person.
type Router func(ctx context.Context, user, server string) (audience string, problem humane.Error)

// WithRoute asks before every request of a person whether and how the
// gateway signs in to the server for them.
func WithRoute(route Router) Option {
	return func(client *Client) { client.route = route }
}

type audienceKey struct{}

// AudienceOf returns who a token for the server has to be for, when a rule
// names somebody else than the configuration. It is empty otherwise.
func AudienceOf(ctx context.Context) string {
	audience, _ := ctx.Value(audienceKey{}).(string)

	return audience
}

// WithGrants sends every person's own token, which the grants hand out.
func WithGrants(grants Grants) Option {
	return func(client *Client) { client.grants = grants }
}

// WithSharedSessions keeps the sessions with an older server where every
// replica finds them. A server that remembers something within a session
// then remembers it whichever replica a request reaches.
func WithSharedSessions(shared state.Shared) Option {
	return func(client *Client) { client.shared = shared }
}

// WithSSE talks the older transport, "HTTP with SSE" of 2024-11-05: one
// stream that stays open, and messages posted beside it.
func WithSSE() Option {
	return func(client *Client) { client.sse = true }
}

// WithTimeout bounds one call.
func WithTimeout(timeout time.Duration) Option {
	return func(client *Client) {
		if timeout > 0 {
			client.timeout = timeout
		}
	}
}

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(client *Client) { client.clock = clock }
}

// WithVersion is the gateway's version, which the server is told.
func WithVersion(version string) Option {
	return func(client *Client) { client.agent = version }
}

// New returns a client for the server at the address. The doer is the one
// of pkg/mcp/dial, which checks where it connects to.
func New(name, address string, doer *http.Client, options ...Option) *Client {
	client := &Client{
		name: name, address: address, doer: doer, header: authorization, timeout: DefaultTimeout,
		clock: time.Now, agent: "dev", sessions: map[string]*session{}, streams: map[string]*stream{},
	}

	for _, option := range options {
		option(client)
	}

	return client
}

// Describe returns what the server says about itself. For an older server
// that opens the owner's session, for a client that can show the input.
func (client *Client) Describe(ctx context.Context, owner, user string, input rpc.Input) (Facts, humane.Error) {
	if client.sse {
		opened, _, openErr := client.stream(ctx, owner, user)
		if openErr != nil {
			return Facts{}, openErr
		}

		return opened.facts, nil
	}

	facts, factsErr := client.era(ctx, user)
	if factsErr != nil || facts.Modern {
		return facts, factsErr
	}

	opened, openErr := client.open(ctx, owner, user, input)
	if openErr != nil {
		return Facts{}, openErr
	}

	return opened.facts, nil
}

// Send passes the call on and returns the server's answer as it is. The
// caller closes its body, which also ends the call.
func (client *Client) Send(ctx context.Context, call Call) (*http.Response, humane.Error) {
	if client.sse {
		return client.sendSSE(ctx, call)
	}

	facts, factsErr := client.era(ctx, call.User)
	if factsErr != nil {
		return nil, factsErr
	}

	if facts.Modern {
		return client.post(ctx, client.timeout, modernBody(call), modernHeader(call), call.User)
	}

	return client.sendLegacy(ctx, call)
}

// sendLegacy sends within the owner's session. A server that has forgotten
// the session answers 404, and gets the call again in a new one.
func (client *Client) sendLegacy(ctx context.Context, call Call) (*http.Response, humane.Error) {
	opened, openErr := client.open(ctx, call.Owner, call.User, call.Input)
	if openErr != nil {
		return nil, openErr
	}

	answer, sendErr := client.postLegacy(ctx, opened, call)
	if sendErr != nil || answer.StatusCode != http.StatusNotFound {
		return answer, sendErr
	}

	_ = answer.Body.Close()

	client.forget(call.Owner, opened)
	client.unshare(ctx, call.Owner, opened)

	opened, openErr = client.open(ctx, call.Owner, call.User, call.Input)
	if openErr != nil {
		return nil, openErr
	}

	return client.postLegacy(ctx, opened, call)
}

// postLegacy sends the call within the session. A detached call follows
// ctx until the server starts to answer, and after that only its timeout
// and the answer's body: whoever reads the answer may go on after the
// request that started the call has ended.
func (client *Client) postLegacy(ctx context.Context, opened *session, call Call) (*http.Response, humane.Error) {
	if !call.Detached || client.timeout <= 0 {
		return client.post(ctx, client.timeout, call.Body, legacyHeader(opened), call.User)
	}

	lasting, release := context.WithCancel(context.WithoutCancel(ctx))
	unhook := context.AfterFunc(ctx, release)

	answer, sendErr := client.post(lasting, client.timeout, call.Body, legacyHeader(opened), call.User)

	unhook()

	if sendErr != nil {
		release()

		return nil, sendErr
	}

	answer.Body = &timedBody{ReadCloser: answer.Body, cancel: release}

	return answer, nil
}

// Close ends the owner's session with an older server, if there is one.
func (client *Client) Close(ctx context.Context, owner, user string) {
	if client.sse {
		client.closeStream(owner)

		return
	}

	client.mutex.Lock()
	opened := client.sessions[owner]
	delete(client.sessions, owner)
	client.mutex.Unlock()

	if opened == nil {
		opened = client.load(ctx, owner)
	}

	if opened == nil || opened.id == "" {
		return
	}

	client.unshare(ctx, owner, opened)

	// The server may refuse or not know DELETE. Either way the session is
	// gone for the gateway.
	if answer, sendErr := client.do(ctx, setupTimeout, http.MethodDelete, nil, legacyHeader(opened), user); sendErr == nil {
		_ = answer.Body.Close()
	}
}

// post sends one message.
func (client *Client) post(ctx context.Context, timeout time.Duration, body []byte, header http.Header, user string) (*http.Response, humane.Error) {
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json, text/event-stream")

	return client.do(ctx, timeout, http.MethodPost, body, header, user)
}

// do sends one request with the sign-in the server asks for. A server
// that refuses a person's token gets the request once more with the next
// one, because a token can end before its time: the person may have
// signed out at the server, or the server may count differently.
func (client *Client) do(ctx context.Context, timeout time.Duration, method string, body []byte, header http.Header, user string) (*http.Response, humane.Error) {
	return client.doAt(ctx, timeout, method, client.address, body, header, user)
}

// doAt is do for another address of the server, which the older
// transport has for messages.
func (client *Client) doAt(ctx context.Context, timeout time.Duration, method, address string, body []byte, header http.Header, user string) (*http.Response, humane.Error) {
	// The gateway's own requests, such as a look at the tools, come without
	// a person and have nothing a rule could decide.
	if client.route != nil && user != "" {
		audience, routeErr := client.route(ctx, user, client.name)
		if routeErr != nil {
			return nil, routeErr
		}

		if audience != "" {
			ctx = context.WithValue(ctx, audienceKey{}, audience)
		}
	}

	answer, used, sendErr := client.attempt(ctx, timeout, method, address, body, header, user, "")
	if sendErr != nil || client.grants == nil || answer.StatusCode != http.StatusUnauthorized {
		return answer, sendErr
	}

	_ = answer.Body.Close()

	next, renewErr := client.grants.Renew(ctx, user, client.name, used)
	if renewErr != nil {
		return nil, renewErr
	}

	answer, _, sendErr = client.attempt(ctx, timeout, method, address, body, header.Clone(), user, next)

	return answer, sendErr
}

// attempt sends the request once and returns the secret it carried. The
// timeout covers the answer's body too, and ends when the body is closed.
// Without one the request lasts as long as ctx, which a stream needs.
func (client *Client) attempt(ctx context.Context, timeout time.Duration, method, address string, body []byte, header http.Header, user, token string) (*http.Response, string, humane.Error) {
	bounded, cancel := ctx, context.CancelFunc(func() {})
	if timeout > 0 {
		bounded, cancel = context.WithTimeout(ctx, timeout)
	}

	request, buildErr := http.NewRequestWithContext(bounded, method, address, bytes.NewReader(body))
	if buildErr != nil {
		cancel()

		return nil, "", humane.Wrap(buildErr, "The address of the MCP server "+client.name+" can't be used.", "Check `mcp.servers."+client.name+".url`.")
	}

	request.Header = header
	request.Header.Set("User-Agent", "aigw/"+client.agent)

	used, signErr := client.sign(bounded, request, user, token)
	if signErr != nil {
		cancel()

		return nil, "", signErr
	}

	answer, sendErr := client.doer.Do(request)
	if sendErr != nil {
		cancel()

		return nil, "", humane.Wrap(sendErr, "The MCP server "+client.name+" can't be reached.",
			"Try again.", "Check `mcp.servers."+client.name+".url` if it keeps happening.")
	}

	answer.Body = &timedBody{ReadCloser: answer.Body, cancel: cancel}

	return answer, used, nil
}

// sign adds the person's token or the shared credential, whichever the
// server has, and returns it. A token that is passed in is used as it is.
func (client *Client) sign(ctx context.Context, request *http.Request, user, token string) (string, humane.Error) {
	if client.grants != nil {
		if token == "" {
			granted, grantErr := client.grants.Token(ctx, user, client.name)
			if grantErr != nil {
				return "", grantErr
			}

			token = granted
		}

		request.Header.Set(authorization, "Bearer "+token)

		return token, nil
	}

	if client.source == nil {
		return "", nil
	}

	secret, secretErr := client.source.Token(ctx)
	if secretErr != nil {
		return "", humane.Wrap(secretErr, "The gateway's credential for the MCP server "+client.name+" can't be read.",
			"Check `mcp.servers."+client.name+".credential`.")
	}

	if client.header == authorization {
		secret = "Bearer " + secret
	}

	request.Header.Set(client.header, secret)

	return secret, nil
}

// timedBody ends the call's timeout with the body.
type timedBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

// Close implements io.Closer.
func (body *timedBody) Close() error {
	defer body.cancel()

	return body.ReadCloser.Close() //nolint:golint-sl,nolintlint // io.Closer passes the cause on as it is
}
