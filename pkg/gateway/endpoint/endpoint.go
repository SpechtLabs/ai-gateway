// Package endpoint serves the APIs that clients call.
//
//	endpoint.go  the routes and the steps of a request
//	prepare.go   everything up to the decision
//	models.go    the model list
//	body.go      reads request bodies within a memory limit
//	span.go      what the trace says about a request
//	content.go   prompts and answers in traces, if the configuration asks for them
package endpoint

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/trace"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/clients/codex"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/fallback"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/keep"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/responses"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
)

// requestIDHeader tells the client which request to ask about.
const requestIDHeader = "X-Aigw-Request-Id"

// Facts are what a request policy can look at. They never hold content.
type Facts struct {
	// RequestID is unique.
	RequestID string

	// Principal is the caller.
	Principal identity.Principal

	// Client is the program.
	Client client.Info

	// Format is the API format.
	Format protocol.Format

	// RequestedModel is the name the client sent.
	RequestedModel string

	// Model is the model behind it.
	Model string

	// Models are all models the request names.
	Models []string

	// MCP are the MCP servers the request shows.
	MCP []scan.MCPServer

	// Header holds the headers, also those with credentials. No policy may
	// see them.
	Header http.Header

	// Policies are the policies that decide about this request. They are
	// one version for all questions about it. Nil asks the current ones.
	Policies *policy.Set
}

// Rules evaluates the request policy.
type Rules interface {
	// Check returns what to report, and what to tell the caller if the
	// request is denied. An error means that the policy failed, and the
	// request must not go ahead.
	Check(ctx context.Context, facts Facts) (findings []state.Finding, denied, failed humane.Error)
}

// SessionModels remembers which model a name stands for in a session.
type SessionModels interface {
	// SessionModel returns the model of the session, and stores the proposed
	// one if there is none yet.
	SessionModel(ctx context.Context, session, name, proposed string) (string, humane.Error)
}

// Handler serves the inference API.
type Handler struct {
	verifier identity.Verifier
	decider  *decide.Decider
	executor *execute.Executor
	rules    Rules
	pinned   SessionModels
	bodies   *bodies
	host     string

	// discovery and codex are nil when the gateway doesn't serve them.
	discovery *v1alpha1.Discovery
	codex     *codex.Catalog

	metrics   *metric.Request
	refusals  *refused.Tally
	content   *content.Recorder
	upstreams map[string]config.UpstreamType
	keeper    *keep.Keeper
	denials   *refused.Recorder
	logger    *otelzap.Logger
	tracer    trace.Tracer
	clock     func() time.Time
}

// Option configures a Handler.
type Option func(*Handler)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(handler *Handler) { handler.clock = clock }
}

// WithUpstreamTypes says which kind of provider each upstream is, by its
// name in the configuration. The span of a request names the provider with
// it.
func WithUpstreamTypes(upstreams map[string]config.UpstreamType) Option {
	return func(handler *Handler) { handler.upstreams = upstreams }
}

// WithBodyLimits bounds one body, and all bodies held at once, in bytes.
func WithBodyLimits(single, all int64) Option {
	return func(handler *Handler) { handler.bodies = newBodies(single, all) }
}

// WithRules evaluates a policy for every request.
func WithRules(rules Rules) Option {
	return func(handler *Handler) { handler.rules = rules }
}

// WithSessionModels remembers which model a name stands for in a session.
func WithSessionModels(pinned SessionModels) Option {
	return func(handler *Handler) { handler.pinned = pinned }
}

// WithPublicURL refuses requests for other host names. Old revisions with an
// address of their own would otherwise still apply old rules.
func WithPublicURL(address string) Option {
	return func(handler *Handler) {
		if parsed, parseErr := url.Parse(address); parseErr == nil {
			handler.host = parsed.Hostname()
		}
	}
}

// WithRefusals counts the refused requests for the provider page. A nil
// tally counts nothing.
func WithRefusals(tally *refused.Tally) Option {
	return func(handler *Handler) { handler.refusals = tally }
}

// WithMetrics counts refusals.
func WithMetrics(metrics *metric.Request) Option {
	return func(handler *Handler) { handler.metrics = metrics }
}

// WithContent records prompts and answers in traces, except for models with
// zero data retention. A nil recorder records nothing.
func WithContent(recorder *content.Recorder) Option {
	return func(handler *Handler) { handler.content = recorder }
}

// WithDenials keeps a record of why a request was refused before it
// started. A nil recorder keeps none.
func WithDenials(recorder *refused.Recorder) Option {
	return func(handler *Handler) { handler.denials = recorder }
}

// WithKeeper stores prompts and answers for the workers, except for
// requests that nobody may store. A nil keeper stores nothing.
func WithKeeper(keeper *keep.Keeper) Option {
	return func(handler *Handler) { handler.keeper = keeper }
}

// New returns the handler of the inference API.
func New(verifier identity.Verifier, decider *decide.Decider, executor *execute.Executor, logger *otelzap.Logger, tracer trace.Tracer, options ...Option) *Handler {
	handler := &Handler{
		verifier: verifier, decider: decider, executor: executor, logger: logger, tracer: tracer,
		bodies: newBodies(defaultBodyLimit, defaultBufferLimit), metrics: metric.Discard(), clock: time.Now,
	}

	for _, option := range options {
		option(handler)
	}

	return handler
}

// Register adds the routes to the mux.
func (handler *Handler) Register(mux *http.ServeMux) {
	for pattern, call := range map[string]struct {
		format    protocol.Format
		operation protocol.Operation
	}{
		"POST /v1/messages":              {protocol.FormatMessages, protocol.OperationGenerate},
		"POST /v1/messages/count_tokens": {protocol.FormatMessages, protocol.OperationCountTokens},
		"POST /v1/responses":             {protocol.FormatResponses, protocol.OperationGenerate},
		"POST /v1/responses/compact":     {protocol.FormatResponses, protocol.OperationCompact},
		"POST /v1/alpha/search":          {protocol.FormatResponses, protocol.OperationSearch},
		"POST /v1/chat/completions":      {protocol.FormatChat, protocol.OperationGenerate},
		"POST /v1/systemone":             {protocol.FormatSystemOne, protocol.OperationGenerate},
	} {
		mux.HandleFunc(pattern, handler.serve(call.format, call.operation))

		// LiteLLM serves every API without `/v1` too, and clients set up for
		// it use either.
		method, path, _ := strings.Cut(pattern, " /v1")
		mux.HandleFunc(method+" "+path, handler.serve(call.format, call.operation))
	}

	mux.HandleFunc("GET /v1/models", handler.models)
	mux.HandleFunc("GET /models", handler.models)
	mux.HandleFunc("GET "+DiscoveryPath, handler.discover)

	for _, path := range []string{"/model/info", "/v1/model/info"} {
		mux.HandleFunc("GET "+path, handler.modelInfo)
	}

	mux.HandleFunc("GET /model_group/info", handler.modelGroups)
	mux.HandleFunc("/", handler.unknown)
}

// serve handles one API. Counting tokens goes through the same checks,
// because it sends the whole conversation to the provider too.
func (handler *Handler) serve(format protocol.Format, operation protocol.Operation) http.HandlerFunc {
	codec := codecs.For(format)
	if operation == protocol.OperationSearch {
		codec = responses.SearchCodec{}
	}

	return func(writer http.ResponseWriter, request *http.Request) {
		received := handler.clock()
		requestID := newRequestID(writer)

		ctx, span := handler.tracer.Start(request.Context(), "POST "+request.URL.Path, trace.WithNewRoot(), trace.WithSpanKind(trace.SpanKindServer))
		defer span.End()

		request = request.WithContext(ctx)

		denied := &state.Denial{RequestID: requestID, At: received, Endpoint: request.URL.Path}

		job, failure := handler.prepare(writer, request, codec, operation, denied)
		if failure != nil {
			handler.refuse(writer, request, codec, *failure, requestID)
			handler.deny(ctx, denied, failure.Status, failure.ErrorCode(), state.Reason{})

			return
		}

		job.ReceivedAt = received

		if plan, planned := fallback.Read(job.Request.Body); planned && format == protocol.FormatMessages && operation == protocol.OperationGenerate {
			handler.fallBack(writer, request, job, plan, denied)

			return
		}

		handler.run(ctx, writer, job, denied)
	}
}

// run executes one job and writes down how it went.
func (handler *Handler) run(ctx context.Context, writer http.ResponseWriter, job *execute.Job, denied *state.Denial) {
	span := trace.SpanFromContext(ctx)

	answering, finish := handler.recordContent(span, writer, job)
	kept := handler.keep(job)
	event := handler.executor.Execute(ctx, kept.Writer(answering), job)

	// The executor refused it before it started: no event is stored,
	// so the record of the refusal is all there will be.
	if job.Denied != nil {
		denied.Trace = *job.Denied
		handler.deny(ctx, denied, event.Status, protocol.Code(event.Error), job.Denied.Refused)
	}

	kept.End(ctx)
	finish()
	handler.annotate(span, event)
	handler.logger.Ctx(ctx).Info("request", zap.Any("event", event), zap.Any("ruled_out", job.Decision.Dropped))
}

// unknown answers every other path. Nobody has signed in here, so the answer
// doesn't say which formats there are.
func (handler *Handler) unknown(writer http.ResponseWriter, request *http.Request) {
	handler.refuse(writer, request, codecs.For(codecOf(request)), protocol.Failure{Status: http.StatusNotFound, Code: protocol.CodeUnknownEndpoint,
		Problem: humane.New("This gateway has no such endpoint.",
			"Check the path, and the address your program is set to.")}, newRequestID(writer))
}

// authenticate verifies the token. Tools for Anthropic's API send it in one
// of two headers.
func (handler *Handler) authenticate(request *http.Request) (identity.Principal, *protocol.Failure) {
	if handler.host != "" && !strings.EqualFold(hostOf(request), handler.host) {
		return identity.Principal{}, &protocol.Failure{Status: http.StatusMisdirectedRequest, Final: true, Code: protocol.CodeWrongAddress,
			Problem: humane.New("This address doesn't take requests.", "Use https://"+handler.host+".")}
	}

	token, hasBearer := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if !hasBearer {
		token = request.Header.Get("X-Api-Key")
	}

	if token == "" {
		return identity.Principal{}, &protocol.Failure{Status: http.StatusUnauthorized, Code: protocol.CodeSignIn,
			Problem: humane.New("You are not signed in.", "Send the token from `aigw token` as `Authorization: Bearer <token>`.")}
	}

	principal, verifyErr := handler.verifier.Verify(request.Context(), token)
	if verifyErr == nil {
		return principal, nil
	}

	// The cause names claims and addresses, never the token.
	handler.logger.Ctx(request.Context()).Warn("token refused", zap.String("problem", verifyErr.Error()), zap.NamedError("cause", errors.Unwrap(verifyErr)))

	if errors.Is(verifyErr, identity.ErrIssuerUnreachable) {
		return identity.Principal{}, &protocol.Failure{Status: http.StatusServiceUnavailable, Code: protocol.CodeSignInUnavailable, Problem: verifyErr}
	}

	// The token is fine and the account isn't. A new token wouldn't help,
	// so the client must not be told to sign in. Who it is stays known, so
	// that the refusal can be recorded for them.
	if errors.Is(verifyErr, identity.ErrDeactivated) {
		return identity.Principal{ID: principal.ID}, &protocol.Failure{Status: http.StatusForbidden, Final: true, Code: protocol.CodeDeactivated, Problem: verifyErr}
	}

	if errors.Is(verifyErr, identity.ErrNotProvisioned) {
		return identity.Principal{ID: principal.ID}, &protocol.Failure{Status: http.StatusForbidden, Final: true, Code: protocol.CodeNotProvisioned, Problem: verifyErr}
	}

	return identity.Principal{}, &protocol.Failure{Status: http.StatusUnauthorized, Code: protocol.CodeSignIn, Problem: verifyErr}
}

func hostOf(request *http.Request) string {
	if host, _, splitErr := net.SplitHostPort(request.Host); splitErr == nil {
		return host
	}

	return request.Host
}

func (handler *Handler) refuse(writer http.ResponseWriter, request *http.Request, codec protocol.Codec, failure protocol.Failure, requestID string) {
	failure.RequestID = requestID
	trace.SpanFromContext(request.Context()).SetAttributes(attribute.Int("http.response.status_code", failure.Status))
	handler.metrics.Refuse(request.Context(), failure.Status, failure.Reason())
	handler.refusals.Count(refused.SideOf(failure.Status), string(failure.ErrorCode()))
	handler.logger.Ctx(request.Context()).Info("request not served", zap.String("request_id", requestID), zap.Int("status", failure.Status), zap.Error(failure.Problem))
	codec.WriteError(writer, failure)
}

// newRequestID picks an ID and tells the client. The ID starts with the
// time, which tells the search where to look for the request later.
func newRequestID(writer http.ResponseWriter) string {
	identifier := id.New()
	writer.Header().Set(requestIDHeader, identifier)

	return identifier
}
