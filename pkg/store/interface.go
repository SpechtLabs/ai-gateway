// Package store defines what the gateway keeps for good, in Postgres. Only
// the `admin` and `worker` roles use it. The request path never does.
//
//	interface.go  the interfaces, one per role
//	types.go      the types they speak
//	errors.go     the problems callers tell apart
//	filter/       the filter language of the search, filt-rs
//	postgres/     all of them in Postgres
//	mocks/        a hand-written mock
package store

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Schema changes the tables.
type Schema interface {
	// Migrate brings the tables up to date. Several may run it at once.
	Migrate(ctx context.Context) humane.Error

	// Current fails when the tables are older than this binary needs.
	Current(ctx context.Context) humane.Error
}

// Worker is what the background jobs need.
type Worker interface {
	// Ingest stores usage events, all or none. Delivering one twice changes
	// nothing. Each event gets a cursor. Cursors become visible in their own
	// order, so a program that reads page by page can't skip an event.
	Ingest(ctx context.Context, events []state.Charged) humane.Error

	// Restore returns what an empty Redis has to know.
	Restore(ctx context.Context, now time.Time) (state.Restored, humane.Error)

	// Maintain creates the partitions of the next days and removes usage
	// events older than keep.
	Maintain(ctx context.Context, now time.Time, keep time.Duration) humane.Error

	// SaveBreaks stores times a model was taken out at an upstream. Storing
	// one twice changes nothing.
	SaveBreaks(ctx context.Context, breaks []state.Break) humane.Error

	// SaveRefusals stores how many requests replicas refused before they
	// started. A count is a total, so storing one twice changes nothing.
	SaveRefusals(ctx context.Context, refusals []state.Refusal) humane.Error

	// SavePrices stores the current prices. One that changed ends the
	// validity of the previous one. Models that are missing keep theirs.
	SavePrices(ctx context.Context, prices []Price, now time.Time) humane.Error
}

// Documents keeps the last valid version of what workers publish.
type Documents interface {
	// SaveDocument replaces the document of that name.
	SaveDocument(ctx context.Context, document state.Document, now time.Time) humane.Error

	// Document returns a document. An unknown one has no version.
	Document(ctx context.Context, name string) (state.Document, humane.Error)
}

// Reader answers the questions of the admin API.
type Reader interface {
	// Events returns usage events in the order of their cursors.
	Events(ctx context.Context, filter EventFilter) ([]v1alpha1.UsageEvent, humane.Error)

	// Summary returns totals.
	Summary(ctx context.Context, filter SummaryFilter) ([]v1alpha1.UsageSummaryRow, humane.Error)

	// Health returns how the providers did, in steps.
	Health(ctx context.Context, filter HealthFilter) (v1alpha1.HealthReport, humane.Error)

	// Sessions returns a page of sessions.
	Sessions(ctx context.Context, filter SessionFilter) (v1alpha1.SessionList, humane.Error)

	// Session returns a session with its requests. Clients choose the IDs,
	// so two people can have the same one. The user decides, if set.
	// The error is NotFoundError if there is none.
	Session(ctx context.Context, user, identifier string) (v1alpha1.SessionDetail, humane.Error)

	// Users returns a page of users.
	Users(ctx context.Context, filter UserFilter) (v1alpha1.UserList, humane.Error)

	// User returns one user, or NotFoundError. Now is the end of the days
	// EstimatedRequests counts.
	User(ctx context.Context, identifier string, now time.Time) (v1alpha1.User, humane.Error)

	// Strangers returns those of the names that belong to no known user. A
	// name is an ID, an ID without its issuer, or a sign-in name.
	Strangers(ctx context.Context, names []string) ([]string, humane.Error)

	// Grants returns the newest grants that weren't taken back.
	Grants(ctx context.Context) ([]v1alpha1.Grant, humane.Error)

	// Audit returns a page of the audit log.
	Audit(ctx context.Context, page string) (v1alpha1.AuditList, humane.Error)

	// ShadowReports returns the newest shadow runs with their numbers.
	ShadowReports(ctx context.Context) ([]v1alpha1.ShadowReport, humane.Error)
}

// Writer changes things for admins. Every change is stored together with its
// entry in the audit log, or not at all.
type Writer interface {
	// Block records that a user is blocked.
	Block(ctx context.Context, user, reason string, entry v1alpha1.AuditEntry) humane.Error

	// Unblock records that a user isn't blocked anymore.
	Unblock(ctx context.Context, user string, entry v1alpha1.AuditEntry) humane.Error

	// AddGrant stores a grant.
	AddGrant(ctx context.Context, grant Grant, entry v1alpha1.AuditEntry) humane.Error

	// RevokeGrant takes a grant back, once. It calls apply before it
	// commits. When apply fails, nothing changes and its error comes back
	// as it is. The error is
	// NotFoundError if there is no such grant.
	RevokeGrant(ctx context.Context, identifier string, entry v1alpha1.AuditEntry, apply func(Grant) humane.Error) humane.Error

	// SaveShadowReport stores a run with its numbers. Only a change by an
	// admin has an entry for the audit log.
	SaveShadowReport(ctx context.Context, report v1alpha1.ShadowReport, entry *v1alpha1.AuditEntry) humane.Error
}
