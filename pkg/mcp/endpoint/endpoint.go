// Package endpoint is the HTTP side of the MCP gateway: `/mcp/{server}`.
//
//	endpoint.go  the routes and who may use them
//	era.go       which revision a client speaks, and its session
//	answer.go    what the gateway answers itself
//	relay.go     passing a server's answer on
//	refuse.go    errors, as the protocol writes them
//
// A client of the revision without sessions is served by any replica with
// nothing to remember. A client of an older revision gets a session ID
// that every replica can check.
package endpoint

import (
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// maxBody bounds one message of a client. Tool arguments are small,
	// and a file goes through a resource, not through an argument.
	maxBody = 4 << 20

	// keepAlive is how often an idle stream gets a comment line. Load
	// balancers cut streams that are silent for longer than their idle
	// timeout, which is 30 seconds at the shortest.
	keepAlive = 20 * time.Second

	serverValue = "server"
)

// Server is one MCP server on offer.
type Server struct {
	// Client talks to it.
	Client *upstream.Client

	// Title is what people see instead of the key.
	Title string

	// Personal is true for a server every person signs in to themselves.
	Personal bool

	// Pinned is true for a server whose tools people only get as an
	// administrator approved them.
	Pinned bool
}

// Handler serves the MCP endpoints.
type Handler struct {
	// signIn is nil where no client signs in with OAuth.
	signIn *signIn

	verifier identity.Verifier
	servers  map[string]Server
	access   *access.Policy
	tools    Tools
	limits   Limits
	calls    Calls
	logger   *otelzap.Logger
	tracer   trace.Tracer
	blocked  func() map[string]string
	stops    Stops
	under    openings

	// hearing are the clients that wait for news of their tools, and
	// listening how long one of their streams stays open.
	hearing   listeners
	listening time.Duration
	clock     func() time.Time

	// mail and kept carry a person's answers to a server's questions
	// between replicas. patience is how long a person has, and poll how
	// often a waiting call looks.
	mail     state.Mailbox
	kept     state.Shared
	patience time.Duration
	poll     time.Duration

	// lease is how long a parked call counts as held without a sign of
	// life, and parked how many this replica holds.
	lease  time.Duration
	parked atomic.Int64

	host      string
	dashboard string
	version   string
	beat      time.Duration
}

// Option changes how a handler is built.
type Option func(*Handler)

// WithBlocked tells the handler who is blocked, as the snapshot of the
// replica knows it.
func WithBlocked(blocked func() map[string]string) Option {
	return func(handler *Handler) { handler.blocked = blocked }
}

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(handler *Handler) { handler.clock = clock }
}

// WithPublicURL refuses requests for other host names.
func WithPublicURL(address string) Option {
	return func(handler *Handler) {
		if parsed, parseErr := url.Parse(address); parseErr == nil {
			handler.host = parsed.Hostname()
		}
	}
}

// WithDashboard is the address of the dashboard, where people connect
// their accounts.
func WithDashboard(address string) Option {
	return func(handler *Handler) { handler.dashboard = strings.TrimRight(address, "/") }
}

// WithVersion is the gateway's version, which clients are told.
func WithVersion(version string) Option {
	return func(handler *Handler) { handler.version = version }
}

// WithKeepAlive changes how often an idle stream gets a comment line.
func WithKeepAlive(interval time.Duration) Option {
	return func(handler *Handler) { handler.beat = interval }
}

// WithListenLifetime sets how long a stream stays open on which a client
// waits for news of its tools, for tests.
func WithListenLifetime(lifetime time.Duration) Option {
	return func(handler *Handler) { handler.listening = lifetime }
}

// New returns a handler for the servers.
func New(verifier identity.Verifier, servers map[string]Server, policy *access.Policy, logger *otelzap.Logger, options ...Option) *Handler {
	handler := &Handler{
		verifier: verifier, servers: servers, access: policy, logger: logger, tracer: noop.NewTracerProvider().Tracer("mcp"),
		blocked: func() map[string]string { return nil }, stops: nothingStopped{}, clock: time.Now, version: "dev", beat: keepAlive, patience: inputWait, poll: inputPoll, lease: parkLease,
		listening: listenLifetime,
	}

	handler.hearing.closing = make(chan struct{})

	for _, option := range options {
		option(handler)
	}

	return handler
}

// Register adds the routes to the mux.
func (handler *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("POST /mcp/{"+serverValue+"}", handler.post)
	mux.HandleFunc("DELETE /mcp/{"+serverValue+"}", handler.end)

	// The stream a client of the older revisions opens for messages that
	// belong to no request. The gateway has none to send, and the
	// protocol's answer to that is 405.
	mux.HandleFunc("GET /mcp/{"+serverValue+"}", handler.listenTo)

	// All servers of a person as one.
	mux.HandleFunc("POST /mcp", handler.postAll)
	mux.HandleFunc("DELETE /mcp", handler.endAll)
	mux.HandleFunc("GET /mcp", handler.listenToAll)

	handler.registerSignIn(mux)
}

// endAll closes a session at the combined address. What the gateway
// keeps with the servers for it ends by itself.
func (handler *Handler) endAll(writer http.ResponseWriter, request *http.Request) {
	if _, admitted := handler.admitAll(writer, request); admitted {
		writer.WriteHeader(http.StatusNoContent)
	}
}

func (handler *Handler) listenToAll(writer http.ResponseWriter, request *http.Request) {
	if from, admitted := handler.admitAll(writer, request); admitted {
		handler.attend(writer, request, from)
	}
}

// caller is who sent a request and what for.
type caller struct {
	principal identity.Principal
	key       string
	server    Server
}

// admit checks the token, the account and whether the server is for this
// person. It has answered already when it reports false.
func (handler *Handler) admit(writer http.ResponseWriter, request *http.Request) (caller, bool) {
	principal, status, problem := handler.authenticate(request)
	if problem != nil {
		if status == http.StatusUnauthorized {
			handler.challenge(writer, request, problem)
		}

		refuse(writer, status, nil, rpc.CodeInvalidRequest, problem)

		return caller{}, false
	}

	key := request.PathValue(serverValue)

	server, exists := handler.servers[key]
	if !exists || !handler.access.Allows(principal, key) {
		// The same answer for a server that doesn't exist and one that is
		// somebody else's.
		refuse(writer, http.StatusNotFound, nil, rpc.CodeInvalidRequest, humane.New("This gateway has no MCP server of that name for you.",
			"Check the address, or ask an administrator which servers you can use."))

		return caller{}, false
	}

	if handler.stopped(writer, key) {
		return caller{}, false
	}

	return caller{principal: principal, key: key, server: server}, true
}

// authenticate verifies the token.
func (handler *Handler) authenticate(request *http.Request) (identity.Principal, int, humane.Error) {
	if handler.host != "" && !strings.EqualFold(hostOf(request), handler.host) {
		return identity.Principal{}, http.StatusMisdirectedRequest, humane.New("This address doesn't take requests.", "Use https://"+handler.host+".")
	}

	principal, status, verifyErr := handler.identify(request)
	if verifyErr != nil {
		return identity.Principal{}, status, verifyErr
	}

	if _, blocked := handler.blocked()[principal.ID]; blocked {
		return identity.Principal{}, http.StatusForbidden, humane.New("Your account is blocked.", "Contact an administrator.")
	}

	return principal, http.StatusOK, nil
}

// identify finds out who a token stands for: one the gateway issued to a
// client that signed in with OAuth, or one of the identity provider.
func (handler *Handler) identify(request *http.Request) (identity.Principal, int, humane.Error) {
	token, hasBearer := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if !hasBearer || token == "" {
		return identity.Principal{}, http.StatusUnauthorized, humane.New("You are not signed in.",
			"Send the token from `aigw token` as `Authorization: Bearer <token>`.")
	}

	if issuer.Issued(token) {
		return handler.issued(request, token)
	}

	principal, verifyErr := handler.verifier.Verify(request.Context(), token)

	switch {
	case verifyErr == nil:
	case errors.Is(verifyErr, identity.ErrIssuerUnreachable):
		return identity.Principal{}, http.StatusServiceUnavailable, verifyErr
	case errors.Is(verifyErr, identity.ErrDeactivated), errors.Is(verifyErr, identity.ErrNotProvisioned):
		return identity.Principal{}, http.StatusForbidden, verifyErr
	default:
		// The cause names claims and addresses, never the token.
		handler.logger.Ctx(request.Context()).Warn("token refused", zap.String("problem", verifyErr.Error()), zap.NamedError("cause", errors.Unwrap(verifyErr)))

		return identity.Principal{}, http.StatusUnauthorized, verifyErr
	}

	return principal, http.StatusOK, nil
}

func hostOf(request *http.Request) string {
	if host, _, splitErr := net.SplitHostPort(request.Host); splitErr == nil {
		return host
	}

	return request.Host
}

// post handles one message of a client.
func (handler *Handler) post(writer http.ResponseWriter, request *http.Request) {
	started := handler.clock()

	from, admitted := handler.admit(writer, request)
	if !admitted {
		return
	}

	message, body, isMessage := readMessage(writer, request)
	if !isMessage {
		return
	}

	speaking, known := handler.eraOf(writer, request, from, message)
	if !known {
		return
	}

	request, span := handler.begin(request, started)
	defer span.End()

	request, entry, done := handler.track(request, from, speaking)
	defer done()

	passing := exchange{caller: from, era: speaking, message: message, body: body, trail: nameOf(message), opening: entry}
	status := handler.dispatch(writer, request, passing)

	handler.record(request, passing, status, started)
	annotate(span, passing, from.principal.ID, false, status)

	handler.logger.Ctx(request.Context()).Info("mcp", zap.String("user", from.principal.ID), zap.String("server", from.key),
		zap.String("method", message.Method), zap.String("name", rpc.Name(message)), zap.String("revision", speaking.version),
		zap.Int("status", status), zap.Duration("duration", handler.clock().Sub(started)))
}

// listenTo answers the GET of the older revisions: a stream that says
// when the tools of the server changed.
func (handler *Handler) listenTo(writer http.ResponseWriter, request *http.Request) {
	if from, admitted := handler.admit(writer, request); admitted {
		handler.attend(writer, request, from)
	}
}

// end closes a session of the older revisions.
func (handler *Handler) end(writer http.ResponseWriter, request *http.Request) {
	from, admitted := handler.admit(writer, request)
	if !admitted {
		return
	}

	if held, valid := handler.sessionOf(request, from); valid {
		from.server.Client.Close(request.Context(), owner(from, era{session: held.ID}), from.principal.ID)
	}

	writer.WriteHeader(http.StatusNoContent)
}
