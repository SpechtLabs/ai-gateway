// Package snapshot keeps a replica informed about what workers and admins
// publish: proofs, blocked users, spend, and documents such as the limits
// file. Every replica notices a change within seconds.
package snapshot

import (
	"context"
	"maps"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Interval is how often a replica should look.
const Interval = 2 * time.Second

// Load takes in a new version of a document. When it fails, the old version
// stays in use.
type Load func(content []byte) humane.Error

// Watcher holds the last snapshot.
type Watcher struct {
	source   state.Replica
	gate     *retention.Gate
	loaders  map[string]Load
	required []string
	loaded   map[string]string
	failed   map[string]string
	missing  atomic.Int64
	complete atomic.Bool
	last     atomic.Pointer[state.Snapshot]
	logger   *otelzap.Logger
}

// New returns a watcher that updates the gate.
func New(source state.Replica, gate *retention.Gate, logger *otelzap.Logger) *Watcher {
	return &Watcher{source: source, gate: gate, loaders: map[string]Load{}, loaded: map[string]string{}, failed: map[string]string{}, logger: logger}
}

// Handle loads new versions of a document. Call it before the first
// Refresh.
func (watcher *Watcher) Handle(document string, load Load) {
	watcher.loaders[document] = load
}

// Require loads a document like Handle, and keeps the replica from being
// informed before there is a valid version. Without its policies, a replica
// would let everything through.
func (watcher *Watcher) Require(document string, load Load) {
	watcher.Handle(document, load)
	watcher.required = append(watcher.required, document)
	watcher.missing.Add(1)
}

// Refresh looks for changes. When Redis is away, everything stays as it is.
// Proofs then expire by themselves. Only one goroutine may call it.
func (watcher *Watcher) Refresh(ctx context.Context) humane.Error {
	current, snapshotErr := watcher.source.Snapshot(ctx)
	if snapshotErr != nil {
		return humane.Wrap(snapshotErr, "The replica could not look for news.", "See the cause.")
	}

	for name, load := range watcher.loaders {
		version := current.Versions[name]
		if version == "" || version == watcher.loaded[name] || version == watcher.failed[name] {
			continue
		}

		if loadErr := watcher.load(ctx, name, load); loadErr != nil {
			return loadErr
		}
	}

	missing := int64(0)

	for _, name := range watcher.required {
		if watcher.loaded[name] == "" {
			missing++
		}
	}

	watcher.missing.Store(missing)
	watcher.gate.Update(current.Proofs)
	watcher.complete.Store(!current.Incomplete)

	// An empty Redis knows of no blocked user. The ones from before stay
	// blocked, and a replica that never saw any waits for a worker.
	if current.Incomplete {
		previous := watcher.last.Load()
		if previous == nil {
			return humane.New("Redis is empty, and no worker has filled it yet.", "Check that a worker runs and reaches Postgres.")
		}

		current.Blocked, current.Totals = previous.Blocked, previous.Totals
	}

	watcher.last.Store(&current)

	return nil
}

// Complete reports whether the last look found everything a worker restores.
func (watcher *Watcher) Complete() bool {
	return watcher.complete.Load()
}

func (watcher *Watcher) load(ctx context.Context, name string, load Load) humane.Error {
	document, documentErr := watcher.source.Published(ctx, name)
	if documentErr != nil {
		return humane.Wrap(documentErr, "A published document could not be read.", "See the cause.")
	}

	if loadErr := load(document.Content); loadErr != nil {
		// Trying the same version again would fail again.
		watcher.failed[name] = document.Version
		watcher.logger.Ctx(ctx).Error("a published document can't be used: the replica decides with the version it had, and one that has none stays not ready", zap.String("document", name),
			zap.String("version", document.Version), zap.Error(loadErr))

		return nil
	}

	watcher.loaded[name] = document.Version
	watcher.logger.Ctx(ctx).Info("loaded a published document", zap.String("document", name), zap.String("version", document.Version))

	return nil
}

// Informed reports whether there was a complete look that found every
// required document.
func (watcher *Watcher) Informed() bool {
	return watcher.last.Load() != nil && watcher.missing.Load() == 0
}

// Blocked returns the blocked users with the reasons.
func (watcher *Watcher) Blocked() map[string]string {
	if last := watcher.last.Load(); last != nil {
		return maps.Clone(last.Blocked)
	}

	return nil
}
