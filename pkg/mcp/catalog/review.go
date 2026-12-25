package catalog

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"maps"
	"slices"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// State is where a tool stands between its server and the people who
// would use it.
type State string

// The states of a tool.
const (
	// StateApproved is a tool people get, as the server lists it.
	StateApproved State = "approved"

	// StateNew is a tool the server lists that nobody approved yet.
	// People don't get it.
	StateNew State = "new"

	// StateChanged is an approved tool whose definition the server
	// changed. People keep the approved one.
	StateChanged State = "changed"

	// StateGone is an approved tool the server no longer lists. People
	// still see it, and a call fails at the server.
	StateGone State = "gone"

	// StateRevoked is a tool whose approval somebody took back. People
	// don't get it, and it doesn't wait for anyone.
	StateRevoked State = "revoked"
)

// Entry is one tool in a review.
type Entry struct {
	// Name is the tool's name, and State where it stands.
	Name  string
	State State

	// Offered is what the server lists, and Approved what people get.
	// Either can be missing.
	Offered  *Tool
	Approved *Tool

	// By is who approved it or took the approval back, and At when.
	// OfferedAt is when the server first listed it in this form.
	By        string
	At        time.Time
	OfferedAt time.Time
}

// Review is the tools of one server, for an administrator.
type Review struct {
	// Server is the key of the MCP server.
	Server string

	// Entries are its tools by name.
	Entries []Entry

	// Check is the last look at the server.
	Check store.ToolCheck
}

// Waiting returns how many tools wait for a decision.
func (review Review) Waiting() int {
	count := 0

	for _, entry := range review.Entries {
		if entry.State == StateNew || entry.State == StateChanged || entry.State == StateGone {
			count++
		}
	}

	return count
}

// Shelf is where documents are published. state.Admin is one.
type Shelf interface {
	// Publish shares a document with every replica.
	Publish(ctx context.Context, document state.Document) humane.Error

	// Published returns a published document and its version.
	Published(ctx context.Context, name string) (state.Document, humane.Error)
}

// Source is one server whose tools are pinned.
type Source struct {
	// Server is asked for the tools.
	Server Server

	// Personal is true for a server people sign in to. It is asked with
	// the sign-in of the person who looks.
	Personal bool

	// Named is true for a server that is told who calls by a token the
	// gateway signs. It is asked in the name of the person who looked
	// last.
	Named bool

	// Attended is true for a server whose token is exchanged for the one
	// a person came with. It can only be asked while that person asks:
	// the gateway keeps no token of theirs to come back with later.
	Attended bool
}

// UnknownError is a server whose tools aren't pinned, or that isn't
// configured at all.
type UnknownError struct {
	// Server is the key that was asked for.
	Server string
}

// Error implements error.
func (unknown *UnknownError) Error() string {
	return "There is no MCP server " + printable(unknown.Server) + " with pinned tools."
}

// Advice implements humane.Error.
func (unknown *UnknownError) Advice() []string {
	return []string{"Run `aigw mcp list` to see the servers.", "A server with `tools: open` passes its tools on as they are, and has nothing to approve."}
}

// Cause implements humane.Error.
func (unknown *UnknownError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (unknown *UnknownError) Display() string {
	return unknown.Error() + "\n\nAdvice:\n - " + unknown.Advice()[0] + "\n - " + unknown.Advice()[1]
}

// Reviewer is the admin role's side of the pinned tools: it looks at what
// the servers offer, records what administrators approve, and publishes
// the result for the replicas. It is safe for concurrent use.
type Reviewer struct {
	tools   store.Tools
	shelf   Shelf
	sources map[string]Source
	clock   func() time.Time
}

// ReviewerOption changes how a reviewer is built.
type ReviewerOption func(*Reviewer)

// WithClock sets the clock, for tests.
func WithClock(clock func() time.Time) ReviewerOption {
	return func(reviewer *Reviewer) { reviewer.clock = clock }
}

// NewReviewer returns a reviewer for the servers whose tools are pinned.
func NewReviewer(tools store.Tools, shelf Shelf, sources map[string]Source, options ...ReviewerOption) *Reviewer {
	reviewer := &Reviewer{tools: tools, shelf: shelf, sources: sources, clock: time.Now}

	for _, option := range options {
		option(reviewer)
	}

	return reviewer
}

// Servers returns the keys of the servers whose tools are pinned.
func (reviewer *Reviewer) Servers() []string {
	return slices.Sorted(maps.Keys(reviewer.sources))
}

// Summary is how a server's tools stand, in numbers.
type Summary struct {
	// Approved is how many tools people get, and Waiting how many wait
	// for a decision.
	Approved int
	Waiting  int
}

// Overview returns the numbers of every server whose tools are pinned.
func (reviewer *Reviewer) Overview(ctx context.Context) (map[string]Summary, humane.Error) {
	approved, readErr := reviewer.tools.ApprovedTools(ctx)
	if readErr != nil {
		return nil, readErr
	}

	_, waiting, checksErr := reviewer.tools.ToolChecks(ctx)
	if checksErr != nil {
		return nil, checksErr
	}

	overview := make(map[string]Summary, len(reviewer.sources))
	for server := range reviewer.sources {
		overview[server] = Summary{Waiting: waiting[server]}
	}

	for _, tool := range approved {
		if summary, pinned := overview[tool.Server]; pinned {
			summary.Approved++
			overview[tool.Server] = summary
		}
	}

	return overview, nil
}

// Review returns the tools of a server as they stand.
func (reviewer *Reviewer) Review(ctx context.Context, server string) (Review, humane.Error) {
	if _, pinned := reviewer.sources[server]; !pinned {
		return Review{}, &UnknownError{Server: server}
	}

	stored, check, readErr := reviewer.tools.Tools(ctx, server)
	if readErr != nil {
		return Review{}, readErr
	}

	review := Review{Server: server, Check: check, Entries: make([]Entry, 0, len(stored))}

	for _, tool := range stored {
		review.Entries = append(review.Entries, entryOf(tool))
	}

	return review, nil
}

func entryOf(stored store.PinnedTool) Entry {
	entry := Entry{Name: stored.Name, By: stored.ApprovedBy, At: stored.ApprovedAt, OfferedAt: stored.SeenAt}

	if stored.Seen != nil {
		offered := Restore(stored.Name, stored.Seen, stored.SeenHash, stored.Cleaned)
		entry.Offered = &offered
	}

	if stored.Approved != nil {
		approved := Restore(stored.Name, stored.Approved, stored.ApprovedHash, 0)
		entry.Approved = &approved
	}

	switch {
	case entry.Approved == nil && stored.ApprovedBy != "":
		entry.State = StateRevoked
	case entry.Approved == nil:
		entry.State = StateNew
	case entry.Offered == nil:
		entry.State = StateGone
	case stored.SeenHash != stored.ApprovedHash:
		entry.State = StateChanged
	default:
		entry.State = StateApproved
	}

	return entry
}

// Check asks a server for its tools and stores what it lists. Nothing is
// approved by this. A server people sign in to is asked as the user, who
// has to be connected to it. A look that fails is stored too, and what
// was seen before stays.
func (reviewer *Reviewer) Check(ctx context.Context, server, user string) (Review, humane.Error) {
	source, pinned := reviewer.sources[server]
	if !pinned {
		return Review{}, &UnknownError{Server: server}
	}

	check := store.ToolCheck{Server: server, At: reviewer.clock().UTC()}
	if source.Personal || source.Named || source.Attended {
		check.By = user
	}

	listing, fetchErr := Fetch(ctx, source.Server, "aigw-catalog:"+check.By, check.By)
	if fetchErr != nil {
		check.Problem = fetchErr.Error()

		// The look is remembered with what went wrong. That it could not
		// be remembered is the smaller problem of the two.
		_ = reviewer.tools.SeeTools(context.WithoutCancel(ctx), check, nil)

		return Review{}, humane.Wrap(fetchErr, "The tools of the MCP server "+server+" could not be read.", fetchErr.Advice()...)
	}

	seen := make([]store.PinnedTool, 0, len(listing.Tools))
	for _, tool := range listing.Tools {
		seen = append(seen, store.PinnedTool{Name: tool.Name, Seen: tool.Definition, SeenHash: tool.Hash, Cleaned: tool.Cleaned})
	}

	for _, skipped := range listing.Skipped {
		check.Skipped = append(check.Skipped, store.SkippedTool{Name: skipped.Name, Reason: skipped.Reason})
	}

	if seeErr := reviewer.tools.SeeTools(ctx, check, seen); seeErr != nil {
		return Review{}, seeErr
	}

	return reviewer.Review(ctx, server)
}

// CheckAll looks at every server, so that a change shows up without an
// administrator asking. A server people sign in to is asked as the person
// who looked last, and not at all before somebody did.
func (reviewer *Reviewer) CheckAll(ctx context.Context) humane.Error {
	checks, _, readErr := reviewer.tools.ToolChecks(ctx)
	if readErr != nil {
		return readErr
	}

	last := make(map[string]string, len(checks))
	for _, check := range checks {
		last[check.Server] = check.By
	}

	var problems []error

	for _, server := range reviewer.Servers() {
		if source := reviewer.sources[server]; source.Attended || (source.Personal || source.Named) && last[server] == "" {
			continue
		}

		if _, checkErr := reviewer.Check(ctx, server, last[server]); checkErr != nil {
			problems = append(problems, checkErr)
		}
	}

	if len(problems) > 0 {
		return humane.Wrap(errors.Join(problems...), "The tools of some MCP servers could not be read.",
			"The approved tools stay in use. Look at the server's page for what went wrong.")
	}

	return nil
}

// Approve approves the listed definition of each named tool, if it still
// has the given hash, and returns the names it approved. A tool the
// server dropped is named with an empty hash. The actor and the time of
// the entry are who approves, and when.
func (reviewer *Reviewer) Approve(ctx context.Context, server string, hashes map[string]string, entry v1alpha1.AuditEntry) ([]string, humane.Error) {
	if _, pinned := reviewer.sources[server]; !pinned {
		return nil, &UnknownError{Server: server}
	}

	approved, approveErr := reviewer.tools.ApproveTools(ctx, server, hashes, entry)
	if approveErr != nil || len(approved) == 0 {
		return approved, approveErr
	}

	return approved, reviewer.Publish(ctx)
}

// Revoke takes the approval of the named tools back, and returns the
// names that had one. The replicas stop offering them within seconds.
func (reviewer *Reviewer) Revoke(ctx context.Context, server string, names []string, entry v1alpha1.AuditEntry) ([]string, humane.Error) {
	if _, pinned := reviewer.sources[server]; !pinned {
		return nil, &UnknownError{Server: server}
	}

	revoked, revokeErr := reviewer.tools.RevokeTools(ctx, server, names, entry)
	if revokeErr != nil || len(revoked) == 0 {
		return revoked, revokeErr
	}

	return revoked, reviewer.Publish(ctx)
}

// Content returns the document with everything that is approved, for the
// servers whose tools are pinned. An approval for a server that left the
// configuration, or that passes its tools on now, is kept and not
// published.
func Content(ctx context.Context, tools store.Tools, pinned []string) ([]byte, humane.Error) {
	approved, readErr := tools.ApprovedTools(ctx)
	if readErr != nil {
		return nil, readErr
	}

	document := Document{Servers: map[string][]Tool{}}

	for _, stored := range approved {
		if slices.Contains(pinned, stored.Server) {
			document.Servers[stored.Server] = append(document.Servers[stored.Server], Restore(stored.Name, stored.Approved, stored.ApprovedHash, 0))
		}
	}

	return document.Encode(), nil
}

// Publish publishes what is approved, if it differs from what is
// published. The worker publishes the same content under the same
// version, so the two never disagree.
func (reviewer *Reviewer) Publish(ctx context.Context) humane.Error {
	content, contentErr := Content(ctx, reviewer.tools, reviewer.Servers())
	if contentErr != nil {
		return contentErr
	}

	sum := sha256.Sum256(content)
	document := state.Document{Name: state.DocumentTools, Version: hex.EncodeToString(sum[:8]), Content: content}

	current, currentErr := reviewer.shelf.Published(ctx, document.Name)
	if currentErr != nil {
		return currentErr
	}

	if current.Version == document.Version {
		return nil
	}

	return reviewer.shelf.Publish(ctx, document)
}
