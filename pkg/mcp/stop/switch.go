package stop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Stored keeps the stops and their audit entries. store.Stops is one.
type Stored interface {
	// Stops returns the stops that have not ended by now.
	Stops(ctx context.Context, now time.Time) ([]Stop, humane.Error)

	// SetStop stores a stop in place of one about the same thing, with
	// its audit entry.
	SetStop(ctx context.Context, stop Stop, entry v1alpha1.AuditEntry) humane.Error

	// LiftStop removes a stop, with its audit entry, and reports whether
	// there was one.
	LiftStop(ctx context.Context, stop Stop, entry v1alpha1.AuditEntry) (bool, humane.Error)
}

// Shelf is where published documents are. state.Admin is one.
type Shelf interface {
	// Publish shares a document with every replica.
	Publish(ctx context.Context, document state.Document) humane.Error

	// Published returns a published document and its version.
	Published(ctx context.Context, name string) (state.Document, humane.Error)
}

// NotStoredError says that a switch is in effect and not written down.
// Whoever pulled it has to know: a worker publishes what the database
// says once a minute, and that would take the switch back.
type NotStoredError struct {
	cause humane.Error
}

// Error implements error.
func (failed *NotStoredError) Error() string {
	return "It is in effect on every replica, but the database did not store it."
}

// Advice implements humane.Error.
func (failed *NotStoredError) Advice() []string {
	return []string{
		"Do it again once Postgres answers. Until then a worker that reaches Postgres takes it back within a minute.",
		"Check that the dashboard reaches Postgres.",
	}
}

// Cause implements humane.Error.
func (failed *NotStoredError) Cause() error { return failed.cause } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (failed *NotStoredError) Display() string {
	return humane.New(failed.Error(), failed.Advice()...).Display()
}

// Switch pulls the levers. It tells the replicas first and writes down
// second: a lever is for the moment something is wrong, and that moment
// may be one in which the database is too.
type Switch struct {
	stored Stored
	shelf  Shelf
	clock  func() time.Time
}

// NewSwitch returns a switch.
func NewSwitch(stored Stored, shelf Shelf, clock func() time.Time) *Switch {
	return &Switch{stored: stored, shelf: shelf, clock: clock}
}

// Content is the document with what the database says is stopped.
func Content(ctx context.Context, stored Stored, now time.Time) ([]byte, humane.Error) {
	items, readErr := stored.Stops(ctx, now)
	if readErr != nil {
		return nil, readErr
	}

	return Stops{Items: items}.Encode(), nil
}

// Current returns what is stopped, as the database says.
func (lever *Switch) Current(ctx context.Context) (Stops, humane.Error) {
	items, readErr := lever.stored.Stops(ctx, lever.clock())
	if readErr != nil {
		return Stops{}, readErr
	}

	return Stops{Items: items}, nil
}

// Publish shares what the database says with the replicas, if it differs
// from what they have.
func (lever *Switch) Publish(ctx context.Context) humane.Error {
	content, contentErr := Content(ctx, lever.stored, lever.clock())
	if contentErr != nil {
		return contentErr
	}

	return lever.share(ctx, content)
}

func (lever *Switch) share(ctx context.Context, content []byte) humane.Error {
	sum := sha256.Sum256(content)
	document := state.Document{Name: state.DocumentStops, Version: hex.EncodeToString(sum[:8]), Content: content}

	current, currentErr := lever.shelf.Published(ctx, document.Name)
	if currentErr != nil {
		return currentErr
	}

	if current.Version == document.Version {
		return nil
	}

	return lever.shelf.Publish(ctx, document)
}

// published is what the replicas have now.
func (lever *Switch) published(ctx context.Context) (Stops, humane.Error) {
	current, currentErr := lever.shelf.Published(ctx, state.DocumentStops)
	if currentErr != nil {
		return Stops{}, currentErr
	}

	stops, parseErr := Parse(current.Content)
	if parseErr != nil {
		// A document nobody can read stops nothing, so it is replaced.
		return Stops{}, nil //nolint:nilerr // see above
	}

	return stops.At(lever.clock()), nil
}

// Set switches something off. A *NotStoredError means that it is off and
// not written down.
func (lever *Switch) Set(ctx context.Context, stop Stop, entry v1alpha1.AuditEntry) humane.Error {
	before, readErr := lever.published(ctx)
	if readErr != nil {
		return humane.Wrap(readErr, "Nothing was switched: the replicas could not be told.", "Check that the dashboard reaches Redis, and try again.")
	}

	if shareErr := lever.share(ctx, before.With(stop).Encode()); shareErr != nil {
		return humane.Wrap(shareErr, "Nothing was switched: the replicas could not be told.", "Check that the dashboard reaches Redis, and try again.")
	}

	if storeErr := lever.stored.SetStop(ctx, stop, entry); storeErr != nil {
		return &NotStoredError{cause: storeErr}
	}

	lever.settle(ctx)

	return nil
}

// settle publishes what the database says, now that it has the change. A
// worker that read the database a moment before the change may have
// published the document without it in between, and would only put that
// right a minute later. A failure costs nothing: the change is stored, and
// the worker publishes it.
func (lever *Switch) settle(ctx context.Context) {
	_ = lever.Publish(ctx) //nolint:errcheck,golint-sl,nolintlint // see above
}

// Lift switches something on again and reports whether it was off. A
// *NotStoredError means that it is on again and not written down.
func (lever *Switch) Lift(ctx context.Context, stop Stop, entry v1alpha1.AuditEntry) (bool, humane.Error) {
	before, readErr := lever.published(ctx)
	if readErr != nil {
		return false, humane.Wrap(readErr, "Nothing was switched: the replicas could not be told.", "Check that the dashboard reaches Redis, and try again.")
	}

	_, wasOff := before.Find(stop.Kind, stop.Subject, stop.Scope)

	if shareErr := lever.share(ctx, before.Without(stop).Encode()); shareErr != nil {
		return false, humane.Wrap(shareErr, "Nothing was switched: the replicas could not be told.", "Check that the dashboard reaches Redis, and try again.")
	}

	stored, storeErr := lever.stored.LiftStop(ctx, stop, entry)
	if storeErr != nil {
		return wasOff, &NotStoredError{cause: storeErr}
	}

	lever.settle(ctx)

	return wasOff || stored, nil
}
