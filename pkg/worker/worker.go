// Package worker holds the background jobs. Any number of workers can run:
// every job is safe to repeat, and those that should run once at a time take
// a lock in the shared state.
//
//	worker.go     the Worker and its loops
//	settle.go     requests of dead replicas, and an empty Redis
//	events.go     usage events go to Postgres
//	documents.go  limits, policies and prices go to all replicas
//	proofs.go     what upstreams keep
//	watch.go      numbers and warnings for alerts
package worker

import (
	"context"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	ingestInterval   = time.Second
	documentInterval = time.Minute
	priceInterval    = time.Hour
	maintainInterval = time.Hour
	watchInterval    = 15 * time.Second
	breakInterval    = 5 * time.Second
)

// Database is what the jobs need from Postgres.
type Database interface {
	store.Worker
	store.Documents
}

// Worker runs the jobs of one process.
type Worker struct {
	name      string
	jobs      state.Jobs
	database  Database
	settings  *config.Config
	provers   map[string]retention.Prover
	documents []Document
	prices    Prices
	health    Health
	quotas    []Quota
	contents  state.Contents
	denials   state.Denials
	calls     state.Calls
	vault     state.VaultJobs
	logger    *otelzap.Logger
	clock     func() time.Time
	numbers   *numbers
}

// Option configures a Worker.
type Option func(*Worker)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(worker *Worker) { worker.clock = clock }
}

// WithDatabase stores usage and the last valid documents. Without one,
// usage waits in Redis.
func WithDatabase(database Database) Option {
	return func(worker *Worker) { worker.database = database }
}

// WithProvers asks the upstreams what they keep.
func WithProvers(provers map[string]retention.Prover) Option {
	return func(worker *Worker) { worker.provers = provers }
}

// WithDocuments publishes files whenever they change.
func WithDocuments(documents ...Document) Option {
	return func(worker *Worker) { worker.documents = documents }
}

// Health tells how full the quotas are.
type Health interface {
	// Health returns the state of each candidate, in the same order.
	Health(ctx context.Context, candidates []state.Candidate, now time.Time) ([]state.CandidateHealth, humane.Error)
}

// Quota is a model with a quota at an upstream.
type Quota struct {
	// Model is the name that clients use.
	Model string

	// Candidate is the model as the shared state knows it.
	Candidate state.Candidate
}

// WithQuotas watches how full the quotas are.
func WithQuotas(health Health, quotas ...Quota) Option {
	return func(worker *Worker) { worker.health, worker.quotas = health, quotas }
}

// WithContents stores what requests carried, which the replicas hand over
// where `store.content` is on.
func WithContents(contents state.Contents) Option {
	return func(worker *Worker) { worker.contents = contents }
}

// WithCalls stores the records of calls of MCP tools, which the replicas
// hand over.
func WithCalls(calls state.Calls) Option {
	return func(worker *Worker) { worker.calls = calls }
}

// WithDenials stores why requests were refused, which the replicas hand
// over.
func WithDenials(denials state.Denials) Option {
	return func(worker *Worker) { worker.denials = denials }
}

// WithVault copies the sign-ins at MCP servers to the database, and puts
// them back when Redis has lost them.
func WithVault(vault state.VaultJobs) Option {
	return func(worker *Worker) { worker.vault = vault }
}

// WithPrices refreshes the prices.
func WithPrices(prices Prices) Option {
	return func(worker *Worker) { worker.prices = prices }
}

// New returns a worker. The name is unique for this process.
func New(name string, jobs state.Jobs, settings *config.Config, logger *otelzap.Logger, options ...Option) *Worker {
	worker := &Worker{name: name, jobs: jobs, settings: settings, logger: logger, clock: time.Now, numbers: newNumbers()}
	for _, option := range options {
		option(worker)
	}

	return worker
}

// Run works until ctx ends, and returns when every job has stopped.
func (worker *Worker) Run(ctx context.Context) {
	var running sync.WaitGroup

	loop := func(name string, interval time.Duration, job func(ctx context.Context) humane.Error) {
		running.Go(func() { lifecycle.Loop(ctx, name, interval, worker.logger, job) })
	}

	loop("settle requests of dead replicas", worker.settings.Worker.ReapInterval, worker.Reap)
	loop("watch spend and backlog", watchInterval, worker.Watch)
	loop("publish documents", documentInterval, worker.PublishDocuments)

	for upstream, prover := range worker.provers {
		loop("prove retention of "+upstream, worker.settings.Worker.ProofInterval, func(ctx context.Context) humane.Error {
			return worker.Prove(ctx, upstream, prover)
		})
	}

	if worker.prices != nil {
		loop("refresh prices", priceInterval, worker.RefreshPrices)
	}

	if worker.database != nil {
		loop("maintain the database", maintainInterval, worker.maintain)
		loop("store the history of the upstreams", breakInterval, worker.StoreBreaks)
		loop("store the refused requests", breakInterval, worker.StoreRefusals)

		if worker.denials != nil {
			loop("store the refused requests' reasons", contentInterval, worker.StoreDenials)
		}

		if worker.calls != nil {
			loop("store the calls of MCP tools", contentInterval, worker.StoreCalls)
		}

		if worker.contents != nil {
			loop("store the content of requests", contentInterval, worker.StoreContent)
		}

		if worker.vault != nil {
			loop("store the sign-ins at MCP servers", vaultInterval, worker.StoreVault)
		}

		// Ingest waits for events itself.
		loop("store usage events", ingestInterval, worker.ingestAll)
	}

	running.Wait()
}

// alone runs a job if no other worker does.
func (worker *Worker) alone(ctx context.Context, job string, lease time.Duration, run func(ctx context.Context) humane.Error) humane.Error {
	mine, lockErr := worker.jobs.Lock(ctx, job, worker.name, lease)
	if lockErr != nil || !mine {
		return lockErr
	}

	return run(ctx)
}
