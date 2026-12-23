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

	// Message is the parsed message and Body its bytes.
	Message rpc.Message
	Body    []byte

	// Modern is true if the client speaks the revision without sessions.
	// Its body then already carries what a modern server needs.
	Modern bool

	// Params are the client's `Mcp-Param-*` headers.
	Params http.Header
}

// Client talks to one server. It is safe for concurrent use.
type Client struct {
	name    string
	address string
	doer    *http.Client
	source  credential.Source
	header  string
	timeout time.Duration
	clock   func() time.Time
	agent   string

	mutex    sync.Mutex
	facts    Facts
	known    time.Time
	sessions map[string]*session
}

// session is one session with an older server.
type session struct {
	id    string
	facts Facts
	used  time.Time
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
		clock: time.Now, agent: "dev", sessions: map[string]*session{},
	}

	for _, option := range options {
		option(client)
	}

	return client
}

// Describe returns what the server says about itself. For an older server
// that opens the owner's session.
func (client *Client) Describe(ctx context.Context, owner string) (Facts, humane.Error) {
	facts, factsErr := client.era(ctx)
	if factsErr != nil || facts.Modern {
		return facts, factsErr
	}

	opened, openErr := client.open(ctx, owner)
	if openErr != nil {
		return Facts{}, openErr
	}

	return opened.facts, nil
}

// Send passes the call on and returns the server's answer as it is. The
// caller closes its body, which also ends the call.
func (client *Client) Send(ctx context.Context, call Call) (*http.Response, humane.Error) {
	facts, factsErr := client.era(ctx)
	if factsErr != nil {
		return nil, factsErr
	}

	if facts.Modern {
		return client.post(ctx, client.timeout, modernBody(call), modernHeader(call))
	}

	return client.sendLegacy(ctx, call)
}

// sendLegacy sends within the owner's session. A server that has forgotten
// the session answers 404, and gets the call again in a new one.
func (client *Client) sendLegacy(ctx context.Context, call Call) (*http.Response, humane.Error) {
	opened, openErr := client.open(ctx, call.Owner)
	if openErr != nil {
		return nil, openErr
	}

	answer, sendErr := client.post(ctx, client.timeout, call.Body, legacyHeader(opened))
	if sendErr != nil || answer.StatusCode != http.StatusNotFound {
		return answer, sendErr
	}

	_ = answer.Body.Close()

	client.forget(call.Owner, opened)

	opened, openErr = client.open(ctx, call.Owner)
	if openErr != nil {
		return nil, openErr
	}

	return client.post(ctx, client.timeout, call.Body, legacyHeader(opened))
}

// Close ends the owner's session with an older server, if there is one.
func (client *Client) Close(ctx context.Context, owner string) {
	client.mutex.Lock()
	opened := client.sessions[owner]
	delete(client.sessions, owner)
	client.mutex.Unlock()

	if opened == nil || opened.id == "" {
		return
	}

	// The server may refuse or not know DELETE. Either way the session is
	// gone for the gateway.
	if answer, sendErr := client.do(ctx, setupTimeout, http.MethodDelete, nil, legacyHeader(opened)); sendErr == nil {
		_ = answer.Body.Close()
	}
}

// post sends one message.
func (client *Client) post(ctx context.Context, timeout time.Duration, body []byte, header http.Header) (*http.Response, humane.Error) {
	header.Set("Content-Type", "application/json")
	header.Set("Accept", "application/json, text/event-stream")

	return client.do(ctx, timeout, http.MethodPost, body, header)
}

// do sends one request with the gateway's sign-in. The timeout covers the
// answer's body too, and ends when the body is closed.
func (client *Client) do(ctx context.Context, timeout time.Duration, method string, body []byte, header http.Header) (*http.Response, humane.Error) {
	bounded, cancel := context.WithTimeout(ctx, timeout)

	request, buildErr := http.NewRequestWithContext(bounded, method, client.address, bytes.NewReader(body))
	if buildErr != nil {
		cancel()

		return nil, humane.Wrap(buildErr, "The address of the MCP server "+client.name+" can't be used.", "Check `mcp.servers."+client.name+".url`.")
	}

	request.Header = header
	request.Header.Set("User-Agent", "aigw/"+client.agent)

	if signErr := client.sign(bounded, request); signErr != nil {
		cancel()

		return nil, signErr
	}

	answer, sendErr := client.doer.Do(request)
	if sendErr != nil {
		cancel()

		return nil, humane.Wrap(sendErr, "The MCP server "+client.name+" can't be reached.",
			"Try again.", "Check `mcp.servers."+client.name+".url` if it keeps happening.")
	}

	answer.Body = &timedBody{ReadCloser: answer.Body, cancel: cancel}

	return answer, nil
}

// sign adds the shared credential, if the server has one.
func (client *Client) sign(ctx context.Context, request *http.Request) humane.Error {
	if client.source == nil {
		return nil
	}

	secret, secretErr := client.source.Token(ctx)
	if secretErr != nil {
		return humane.Wrap(secretErr, "The gateway's credential for the MCP server "+client.name+" can't be read.",
			"Check `mcp.servers."+client.name+".credential`.")
	}

	if client.header == authorization {
		secret = "Bearer " + secret
	}

	request.Header.Set(client.header, secret)

	return nil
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
