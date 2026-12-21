package directory

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// publishPause is the shortest time between two publications. A first
	// sync sends thousands of changes, and the directory is read in full
	// for each publication.
	publishPause = time.Second

	// publishInterval is how often the directory is published without a
	// change, which brings it back after Redis lost its data.
	publishInterval = time.Minute

	// publishTimeout bounds one publication.
	publishTimeout = 30 * time.Second

	// maxDisguised is how many groups one line of the log names.
	maxDisguised = 20
)

// Read returns the directory as the bytes to publish.
func Read(ctx context.Context, source Source, issuer string) ([]byte, humane.Error) {
	document, readErr := source.PublishedDirectory(ctx, issuer)
	if readErr != nil {
		return nil, readErr
	}

	return document.Encode()
}

// Publisher brings the directory to the replicas soon after it changed.
type Publisher struct {
	source  Source
	shelf   Shelf
	issuer  string
	logger  *otelzap.Logger
	pending chan struct{}

	// named is the last version whose display names were looked at.
	named atomic.Pointer[string]
}

// NewPublisher returns a publisher for the users of one issuer.
func NewPublisher(source Source, shelf Shelf, issuer string, logger *otelzap.Logger) *Publisher {
	return &Publisher{source: source, shelf: shelf, issuer: issuer, logger: logger, pending: make(chan struct{}, 1)}
}

// Changed says that the directory changed. It never waits.
func (publisher *Publisher) Changed() {
	select {
	case publisher.pending <- struct{}{}:
	default:
	}
}

// Publish publishes the directory if it differs from what is published.
func (publisher *Publisher) Publish(ctx context.Context) humane.Error {
	known, readErr := publisher.source.PublishedDirectory(ctx, publisher.issuer)
	if readErr != nil {
		return readErr
	}

	content, encodeErr := known.Encode()
	if encodeErr != nil {
		return encodeErr
	}

	// The worker publishes the same content under the same version.
	sum := sha256.Sum256(content)
	document := state.Document{Name: state.DocumentDirectory, Version: hex.EncodeToString(sum[:8]), Content: content}

	publisher.checkNames(ctx, known, document.Version)

	current, currentErr := publisher.shelf.Published(ctx, document.Name)
	if currentErr != nil {
		return currentErr
	}

	if current.Version == document.Version {
		return nil
	}

	if publishErr := publisher.shelf.Publish(ctx, document); publishErr != nil {
		return publishErr
	}

	publisher.logger.Ctx(ctx).Info("published a document", zap.String("document", document.Name), zap.String("version", document.Version), zap.Int("bytes", len(content)))

	// Two processes can publish at once, and the one that read first may
	// write last. Each looks again after its publication, so the newest
	// content wins within a second or two.
	publisher.Changed()

	return nil
}

// checkNames says once for each version which groups have a display name that
// looks like an object ID. Such a name is ignored, and nobody would find out
// why a rule for it does nothing. The worker may publish a version first, so
// this doesn't wait for a publication of its own.
func (publisher *Publisher) checkNames(ctx context.Context, document Document, version string) {
	if last := publisher.named.Swap(&version); last != nil && *last == version {
		return
	}

	if disguised := document.Disguised(); len(disguised) > 0 {
		publisher.logger.Ctx(ctx).Warn("the display names of some groups look like object IDs and are ignored, rules can name these groups by their ID",
			zap.Int("groups", len(disguised)), zap.Strings("ids", disguised[:min(len(disguised), maxDisguised)]))
	}
}

// Follow publishes after every change, and once a minute, until ctx ends. A
// publication that fails is tried again a second later: the change is
// stored, so nothing is lost.
func (publisher *Publisher) Follow(ctx context.Context) {
	regular := time.NewTicker(publishInterval) //nolint:golint-sl,nolintlint // A pause between two publications. Nothing depends on when it ends.
	defer regular.Stop()

	publisher.Changed()

	for {
		select {
		case <-ctx.Done():
			return
		case <-regular.C:
		case <-publisher.pending:
		}

		publishCtx, cancel := context.WithTimeout(ctx, publishTimeout)

		if publishErr := publisher.Publish(publishCtx); publishErr != nil && ctx.Err() == nil {
			publisher.logger.Ctx(ctx).Error("the directory could not be published, replicas keep the last one", zap.Error(publishErr))

			// Someone who was disabled must not wait for the next change.
			publisher.Changed()
		}

		cancel()

		pause := time.NewTimer(publishPause) //nolint:golint-sl,nolintlint // A pause between two publications. Nothing depends on when it ends.

		select {
		case <-ctx.Done():
			pause.Stop()

			return
		case <-pause.C:
		}
	}
}
