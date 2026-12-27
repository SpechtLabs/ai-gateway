// Package execute carries out a decision: it starts the request in the shared
// state, calls providers until one answers, streams the answer and settles
// the cost.
//
//	execute.go   the Executor, its parts and the steps of a request
//	start.go     budgets, quota and session of a request
//	attempt.go   calls one upstream after the other
//	failure.go   what counts as a failure, and what the client hears
//	prepare.go   the body for one upstream
//	answer.go    passes the provider's answer on to the client
//	stages.go    the steps an answer goes through
//	summary.go   the portable summary of a compacted conversation
//	search.go    web searches for upstreams that can't do them
//	bill.go      adds up what the calls of a request cost
//	settle.go    charges the request
package execute

import (
	"context"
	"net/http"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/intercept"
)

// statusClientGone is nginx's status for a client that hung up. Nobody
// receives it; it only shows up in events.
const statusClientGone = 499

// defaultLinger is how long the gateway keeps reading after the client left,
// to learn the real usage.
const defaultLinger = 30 * time.Second

// Job is a request that was decided.
type Job struct {
	// RequestID is unique.
	RequestID string

	// ReceivedAt is when the request arrived.
	ReceivedAt time.Time

	// Path is the API path.
	Path string

	// Operation is what the client wants done.
	Operation protocol.Operation

	// Principal is the caller.
	Principal identity.Principal

	// Client is the program.
	Client client.Info

	// Tags are the tags the client put on the request.
	Tags []string

	// Header holds the client's headers.
	Header http.Header

	// Request is what the client sent.
	Request *protocol.Request

	// Codec speaks the client's format.
	Codec protocol.Codec

	// Release gives back the memory reserved for the body.
	Release func()

	// Decision says where the request can go.
	Decision decide.Decision

	// Policies are the policies the decision was made with. What is asked
	// about the request later, such as about a secret in it, asks the same
	// version. Nil asks the current ones.
	Policies *policy.Set

	// Renamed says how the name the client sent became the model.
	Renamed state.Reason

	// Denied is set by the executor when it refuses the request before it
	// started: why, and what was known by then. No event is stored for
	// such a request.
	Denied *state.Trace

	// FallbackLeft is set by the executor when the upstream it asked last
	// doesn't run the request's list of fallback models. The list was
	// taken out of the call, and is still to be run after a refusal.
	FallbackLeft bool

	// Sent is called with the format and the body of every call to a
	// provider, where the operator keeps content. It is nil otherwise.
	Sent func(format protocol.Format, body []byte)

	// Findings are what the request policy reported.
	Findings []state.Finding
}

// billable is false for calls that cost nothing.
func (job *Job) billable() bool {
	return job.Operation != protocol.OperationCountTokens
}

// Inspection is the result of looking for secrets in a request.
type Inspection struct {
	// Body replaces the request's body. It is nil if nothing changed.
	Body []byte

	// Findings go into the usage event.
	Findings []state.Finding

	// Blocked is set when the request must not be sent. The client sees it.
	Blocked humane.Error
}

// Inspector looks for secrets before anything leaves the gateway.
type Inspector interface {
	// Inspect searches the request of a job.
	Inspect(ctx context.Context, job *Job) Inspection
}

// Recording receives a copy of what a request does, for a shadow run. Its
// methods must not block.
type Recording interface {
	// Sent is called with the body of every call to a provider.
	Sent(body []byte)

	// Response is called with the provider's status and content type.
	Response(status int, contentType string)

	// Write receives the provider's bytes as they arrive.
	Write(chunk []byte)

	// End receives the final event.
	End(event state.Event)
}

// Mirror picks requests for a shadow run.
type Mirror interface {
	// Begin returns nil for requests that aren't copied.
	Begin(job *Job, start state.Start, started state.Started) Recording
}

// Search serves the web search tool for upstreams that lack it.
type Search struct {
	// Searcher asks the search service.
	Searcher websearch.Searcher

	// Price is what one search costs.
	Price cost.Micros

	// MaxUses bounds the searches of one request.
	MaxUses int

	// StoresNothing is set when the service keeps no queries. Without it,
	// requests that need zero retention can't search.
	StoresNothing bool
}

// Executor carries out jobs.
type Executor struct {
	store         state.Store
	providers     map[string]provider.Provider
	replica       string
	maxConcurrent int64
	budgets       *budget.Book
	failover      config.Failover
	converter     *convert.Converter
	keepEncrypted bool
	inspector     Inspector
	mirror        Mirror
	search        *Search
	metrics       *metric.Request
	refusals      *refused.Tally
	logger        *otelzap.Logger
	clock         func() time.Time
	linger        time.Duration
	maxOutputs    map[string]int64
	lessons       lessons
	paramLessons  paramLessons
}

// Option configures an Executor.
type Option func(*Executor)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(executor *Executor) { executor.clock = clock }
}

// WithMaxConcurrent limits one user's requests in flight.
func WithMaxConcurrent(limit int64) Option {
	return func(executor *Executor) { executor.maxConcurrent = limit }
}

// WithLogger injects the logger.
func WithLogger(logger *otelzap.Logger) Option {
	return func(executor *Executor) { executor.logger = logger }
}

// WithBudgets charges requests to budgets.
func WithBudgets(budgets *budget.Book) Option {
	return func(executor *Executor) { executor.budgets = budgets }
}

// WithFailover sets the retries and when an upstream is taken out.
func WithFailover(failover config.Failover) Option {
	return func(executor *Executor) { executor.failover = failover }
}

// WithSealing protects encrypted content. Messages between agents stay
// encrypted if keepEncrypted is set.
func WithSealing(converter *convert.Converter, keepEncrypted bool) Option {
	return func(executor *Executor) { executor.converter, executor.keepEncrypted = converter, keepEncrypted }
}

// WithInspector searches requests for secrets.
func WithInspector(inspector Inspector) Option {
	return func(executor *Executor) { executor.inspector = inspector }
}

// WithMirror copies requests to a shadow.
func WithMirror(mirror Mirror) Option {
	return func(executor *Executor) { executor.mirror = mirror }
}

// WithSearch serves web searches.
func WithSearch(search Search) Option {
	return func(executor *Executor) { executor.search = &search }
}

// WithRefusals counts the requests that are refused before they start,
// which leave no usage event. A nil tally counts nothing.
func WithRefusals(tally *refused.Tally) Option {
	return func(executor *Executor) { executor.refusals = tally }
}

// WithMetrics counts what happens.
func WithMetrics(metrics *metric.Request) Option {
	return func(executor *Executor) { executor.metrics = metrics }
}

// WithLinger sets how long to read on after the client left.
func WithLinger(linger time.Duration) Option {
	return func(executor *Executor) { executor.linger = linger }
}

// WithDefaultMaxOutput sets the output limit by model for translated requests
// without one.
func WithDefaultMaxOutput(limits map[string]int64) Option {
	return func(executor *Executor) { executor.maxOutputs = limits }
}

// New returns an executor for this replica. The providers are by upstream.
func New(store state.Store, providers map[string]provider.Provider, replica string, options ...Option) *Executor {
	executor := &Executor{
		store: store, providers: providers, replica: replica, maxConcurrent: 1, budgets: budget.New(nil, nil),
		metrics: metric.Discard(), logger: otelzap.New(zap.NewNop()), clock: time.Now, linger: defaultLinger,
	}

	for _, option := range options {
		option(executor)
	}

	return executor
}

// run is the state of one request on its way.
type run struct {
	job       *Job
	start     state.Start
	event     state.Event
	body      []byte
	bill      bill
	recording Recording

	// quotaTokens is what the last upstream counts against its quota.
	quotaTokens int64

	// prices are those of the request's models at the last upstream.
	prices prices

	// healthy is set when the last upstream answered well.
	healthy bool

	// everything converts all encrypted content, after a refusal.
	everything bool

	// metered holds a meter for every call of an answer with searches.
	metered  []protocol.Meter
	answered *intercept.Answer

	// redacted is set when a secret was replaced in the body, and
	// dropsBound when reasoning that depends on it may be left out.
	redacted, dropsBound bool

	// setsBetas is set when the header with the client's betas doesn't go
	// to the provider as it came, and betas is what goes instead.
	setsBetas bool
	betas     []string

	// unsure names what the upstream may refuse, and plain is set when it
	// is left out, because it was refused.
	unsure string
	plain  bool

	// refused are the parameters this upstream doesn't take for the model,
	// and tested the ones this request found out about itself.
	refused []string
	tested  []string

	// rewritten is set when the conversation lost some blocks on its way.
	rewritten bool

	// called is set once a provider was asked.
	called bool

	// tracing collects why the request went where it went.
	tracing tracing
}

func (run *run) candidate(index int) decide.Candidate {
	return run.job.Decision.Candidates[index]
}

// Execute runs the job and writes the answer. It returns the event that was
// charged, which is also complete when the request failed.
func (executor *Executor) Execute(ctx context.Context, writer http.ResponseWriter, job *Job) state.Event {
	defer job.Release()
	defer executor.metrics.Begin(ctx)()

	run := &run{job: job, event: newEvent(job), body: job.Request.Body.Source()}

	if unable := executor.unsearchable(job); unable != nil {
		executor.refuse(ctx, writer, run, *unable)

		return run.event
	}

	run.start = executor.newStart(run)

	started, failure := executor.begin(ctx, writer, run)
	if failure != nil {
		executor.refuse(ctx, writer, run, *failure)
		run.event.Side = sideOf(run.event.Status, run.event.Error)
		job.Denied = run.denied(started, failure)

		// Nothing settles this request, so no usage event will count it.
		executor.refusals.Count(refused.SideOf(failure.Status), string(failure.ErrorCode()))

		return run.event
	}

	if executor.mirror != nil {
		run.recording = executor.mirror.Begin(job, run.start, started)
	}

	run.tracing.open(job)

	if blocked := executor.inspect(ctx, run); blocked != nil {
		executor.refuse(ctx, writer, run, *blocked)
		run.tracing.trace.Refused = state.Reason{Code: state.ReasonRefusedLeak}
	} else if job.Operation == protocol.OperationSearch {
		executor.look(ctx, writer, run)
	} else {
		executor.call(ctx, writer, run, started)
	}

	run.event.DurationMillis = executor.clock().Sub(job.ReceivedAt).Milliseconds()
	run.event.Side = sideOf(run.event.Status, run.event.Error)
	run.bill.fill(&run.event)
	run.closeTrace(executor.clock())
	executor.settle(ctx, run)
	executor.metrics.Finish(ctx, run.event)

	if run.recording != nil {
		run.recording.End(run.event)
	}

	return run.event
}

func newEvent(job *Job) state.Event {
	first := job.Decision.Candidates[0]

	return state.Event{
		RequestID:      job.RequestID,
		StartedAt:      job.ReceivedAt,
		User:           job.Principal.ID,
		UserName:       job.Principal.Name,
		Groups:         job.Principal.Groups,
		Client:         job.Client.Name,
		ClientVersion:  job.Client.Version,
		Session:        sessionOf(job),
		Agent:          job.Client.Agent,
		AgentName:      job.Client.AgentName,
		AgentParent:    job.Client.AgentParent,
		Tags:           job.Tags,
		Endpoint:       job.Path,
		RequestedModel: job.Request.Model,
		Model:          job.Decision.Model,
		Retention:      first.Clearance.Level(),
		Proof:          first.Clearance.Source(),
		Kind:           state.KindFinal,
		Findings:       job.Findings,
	}
}

// inspect looks for secrets. It returns what to tell the client if the
// request must not be sent.
func (executor *Executor) inspect(ctx context.Context, run *run) *protocol.Failure {
	if executor.inspector == nil {
		return nil
	}

	inspection := executor.inspector.Inspect(ctx, run.job)
	run.event.Findings = append(run.event.Findings, inspection.Findings...)

	if inspection.Blocked != nil {
		return &protocol.Failure{Status: http.StatusForbidden, Final: true, Code: protocol.CodeSecret, Problem: inspection.Blocked}
	}

	if inspection.Body != nil {
		run.body, run.redacted = inspection.Body, true
	}

	return nil
}

// refuse answers a request that no provider saw.
func (executor *Executor) refuse(ctx context.Context, writer http.ResponseWriter, run *run, failure protocol.Failure) {
	failure.RequestID = run.job.RequestID
	run.event.Status = failure.Status
	run.event.Error = errorCode(failure)

	executor.metrics.Refuse(ctx, failure.Status, failure.Reason())
	run.job.Codec.WriteError(writer, failure)
}
