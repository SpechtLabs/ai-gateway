// Package app wires the bricks of pkg/ together, one function per role.
//
//	app.go          what every role and command shares
//	connections.go  logins, upstreams, keys and the shared state
//	serve.go        the inference API
//	worker.go       the background jobs
//	admin.go        the web UI and the usage API
//	database.go     Postgres and its migrations
package app

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/config/file"
	"github.com/spechtlabs/ai-gateway/pkg/config/lock"
	"github.com/spechtlabs/ai-gateway/pkg/config/remote"
	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
)

// closeTimeout bounds the last steps at shutdown.
const closeTimeout = 5 * time.Second

// Build describes the binary.
type Build struct {
	// Version is the release version.
	Version string `json:"version"`

	// Commit is the git commit.
	Commit string `json:"commit"`

	// Date is the build date.
	Date string `json:"date"`
}

// App is the wired application.
type App struct {
	build   Build
	lookup  func(name string) (string, bool)
	refresh time.Duration
}

// Option configures an App.
type Option func(*App)

// WithBuild sets the build metadata.
func WithBuild(build Build) Option {
	return func(app *App) { app.build = build }
}

// WithEnvironment injects the environment variables.
func WithEnvironment(lookup func(name string) (string, bool)) Option {
	return func(app *App) { app.lookup = lookup }
}

// WithRefreshInterval sets how often a replica looks for what the others
// published: limits, shadow runs and the directory. It is for tests, which
// would otherwise wait two seconds after every change.
func WithRefreshInterval(interval time.Duration) Option {
	return func(app *App) { app.refresh = interval }
}

// New returns the application.
func New(options ...Option) *App {
	app := &App{build: Build{Version: "dev", Commit: "none", Date: "unknown"}, lookup: os.LookupEnv, refresh: snapshot.Interval}
	for _, option := range options {
		option(app)
	}

	return app
}

// Build returns the build metadata.
func (app *App) Build() Build {
	return app.build
}

// Lookup returns an environment variable.
func (app *App) Lookup(name string) (string, bool) {
	return app.lookup(name)
}

// LoadConfig reads and validates the configuration with its lock file.
func (app *App) LoadConfig(ctx context.Context, path string) (*config.Config, humane.Error) {
	settings, locked, loadErr := app.ReadConfig(ctx, path)
	if loadErr != nil {
		return nil, loadErr
	}

	return file.Complete(settings, locked)
}

// ReadConfig reads the configuration and its lock file without combining or
// validating them.
func (app *App) ReadConfig(ctx context.Context, path string) (*config.Config, *lock.File, humane.Error) {
	reader := newReader(newAccount())

	content, readErr := reader.Read(ctx, path)
	if errors.Is(readErr, remote.ErrMissing) {
		return nil, nil, file.Missing(path)
	}

	if readErr != nil {
		return nil, nil, humane.Wrap(readErr, fmt.Sprintf("The configuration %q can't be read.", path), "Pass the right file with `--config`.")
	}

	settings, parseErr := file.Parse(path, content, app.lookup)
	if parseErr != nil {
		return nil, nil, parseErr
	}

	settings.UserLimits, settings.Policies = remote.Near(path, settings.UserLimits), remote.Near(path, settings.Policies)

	lockContent, lockErr := reader.Read(ctx, lock.Path(path))
	if errors.Is(lockErr, remote.ErrMissing) {
		return settings, &lock.File{}, nil
	}

	if lockErr != nil {
		return nil, nil, lockErr
	}

	locked, parseErr := lock.Parse(lockContent)

	return settings, locked, parseErr
}

// signals are the logs, traces and metrics of a process.
type signals struct {
	*telemetry.Telemetry

	meters *metric.Meters
}

func (app *App) newSignals(ctx context.Context, role string) (*signals, humane.Error) {
	logs, telemetryErr := telemetry.New(role, app.build.Version)
	if telemetryErr != nil {
		return nil, telemetryErr
	}

	meters, metersErr := metric.New(ctx, logs.Resource)
	if metersErr != nil {
		return nil, metersErr
	}

	return &signals{Telemetry: logs, meters: meters}, nil
}

// close sends what is still waiting, also after the process was told to
// stop.
func (signals *signals) close(ctx context.Context) {
	closeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()

	for _, closeErr := range []humane.Error{signals.meters.Close(closeCtx), signals.Close(closeCtx)} {
		if closeErr != nil {
			signals.Logger.Ctx(closeCtx).Warn("telemetry could not be flushed", zap.Error(closeErr))
		}
	}
}

// processID is unique for every start, so that a restarted container never
// takes over the requests of its predecessor.
func processID() string {
	host, hostErr := os.Hostname()
	if hostErr != nil {
		host = "unknown"
	}

	return fmt.Sprintf("%s-%s", host, rand.Text()[:8])
}
