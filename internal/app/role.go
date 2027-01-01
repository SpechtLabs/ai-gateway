package app

import (
	"context"
	"net/http"
	"slices"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state/redis"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
)

// role is one role of the gateway, built and not yet answering. `aigw serve`,
// `aigw admin` and `aigw worker` each run one behind a server of their own,
// and `aigw all` runs the three behind one.
type role struct {
	signals *signals

	// register adds what the role answers to a mux. The worker answers
	// nothing.
	register func(mux *http.ServeMux)

	// ready reports whether the role can take requests.
	ready func() bool

	// work runs the role's jobs until ctx ends. Only the worker has some
	// that are no part of answering.
	work func(ctx context.Context)

	// prepare is what the role does once before it reports ready. The
	// worker's publishes the policies and the limits of its files, so that
	// no replica that starts with it finds only older ones.
	prepare func(ctx context.Context) humane.Error

	// drain ends the streams on which clients wait for news, when the
	// role stops taking requests. It is nil for a role without such.
	drain func()

	// flush sends on what the role still holds, after the last request. The
	// worker's waits for its jobs to do so, and they have to be running.
	flush func(ctx context.Context)

	closing []func(ctx context.Context)
}

// newRole returns a role that reports under its name in logs, traces and
// metrics.
func (app *App) newRole(ctx context.Context, name string) (*role, humane.Error) {
	signals, signalsErr := app.newSignals(ctx, name)
	if signalsErr != nil {
		return nil, signalsErr
	}

	built := &role{
		signals:  signals,
		register: func(*http.ServeMux) {},
		ready:    func() bool { return true },
		work:     func(context.Context) {},
		prepare:  func(context.Context) humane.Error { return nil },
		flush:    func(context.Context) {},
	}
	built.later(signals.close)

	return built, nil
}

// later adds a step for the end of the role. The steps run in reverse
// order, as deferred calls do.
func (role *role) later(step func(ctx context.Context)) {
	role.closing = append(role.closing, step)
}

// close releases what the role holds.
func (role *role) close(ctx context.Context) {
	for _, step := range slices.Backward(role.closing) {
		step(ctx)
	}

	role.closing = nil
}

// start runs the role's jobs beyond the end of ctx, until the returned
// function is called. That one waits for them, and may be called twice.
func (role *role) start(ctx context.Context) func() {
	working, cancel := context.WithCancel(context.WithoutCancel(ctx))

	var running sync.WaitGroup

	running.Go(func() { role.work(working) })

	return func() {
		cancel()
		running.Wait()
	}
}

// begin prepares the role and then starts its jobs, as start does. The
// worker's preparation publishes the policies and the limits of this
// process before it answers, so that its own roles find them at their first
// look.
func (role *role) begin(ctx context.Context) (func(), humane.Error) {
	if prepareErr := role.prepare(ctx); prepareErr != nil {
		return nil, prepareErr
	}

	return role.start(ctx), nil
}

// failed closes the role and returns the reason it could not be built.
func (role *role) failed(ctx context.Context, reason humane.Error) (*role, humane.Error) {
	role.close(ctx)

	return nil, reason
}

// pooled are the stores that the roles of one process share. A process with
// one role has none, and the role opens its own.
type pooled struct {
	redis    *redis.Store
	database *postgres.Database
}

// openRedis returns the shared state and what gives it back.
func (connections *connections) openRedis(settings config.Redis) (*redis.Store, func(ctx context.Context), humane.Error) {
	if connections.pooled.redis != nil {
		return connections.pooled.redis, func(context.Context) {}, nil
	}

	store, storeErr := connections.newRedis(settings)
	if storeErr != nil {
		return nil, nil, storeErr
	}

	return store, func(context.Context) { _ = store.Close() }, nil
}

// openDatabase returns the database, with tables this binary can use, and
// what gives it back.
func (connections *connections) openDatabase(ctx context.Context, settings *config.Config) (*postgres.Database, func(ctx context.Context), humane.Error) {
	if connections.pooled.database != nil {
		return connections.pooled.database, func(context.Context) {}, nil
	}

	database, databaseErr := connections.newDatabase(ctx, settings)
	if databaseErr != nil {
		return nil, nil, databaseErr
	}

	if readyErr := ready(ctx, settings, database); readyErr != nil {
		database.Close()

		return nil, nil, readyErr
	}

	return database, func(context.Context) { database.Close() }, nil
}
