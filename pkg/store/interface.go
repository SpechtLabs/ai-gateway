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
	"fmt"
	"maps"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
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

	// Restore returns what an empty Redis has to know. waiting are the
	// usage events that are still in Redis: what they charged is in the
	// answer once, whether they were stored already or not.
	Restore(ctx context.Context, now time.Time, waiting []state.Charged) (state.Restored, humane.Error)

	// SaveContent stores what requests carried, until the given moment.
	// Nothing calls it while `store.content` is `none`.
	SaveContent(ctx context.Context, contents []state.Content, now, until time.Time) humane.Error

	// SaveDenials stores why requests were refused before they started.
	SaveDenials(ctx context.Context, denials []state.Denial) humane.Error

	// SaveVault stores changed entries of the vault for MCP sign-ins. An
	// entry only replaces an older version of itself.
	SaveVault(ctx context.Context, entries []state.Vaulted) humane.Error

	// Vault returns every entry of the vault, the removed ones included.
	Vault(ctx context.Context) ([]state.Vaulted, humane.Error)

	// SaveCalls stores the records of calls of MCP tools.
	SaveCalls(ctx context.Context, calls []state.ToolCall) humane.Error

	// ExpireCalls deletes the records of tool calls from before the given
	// moment.
	ExpireCalls(ctx context.Context, before time.Time) humane.Error

	// ExpireStops deletes the MCP switches that ended by the given moment.
	ExpireStops(ctx context.Context, now time.Time) humane.Error

	// ExpireClientGrants deletes the grants of MCP clients that ended by
	// the given moment, and the registered clients nobody uses.
	ExpireClientGrants(ctx context.Context, now time.Time) humane.Error

	// ExpireDenials deletes the refusals from before the given moment.
	ExpireDenials(ctx context.Context, before time.Time) humane.Error

	// ExpireContent deletes the content whose time has ended.
	ExpireContent(ctx context.Context, now time.Time) humane.Error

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

// PinnedTool is one tool of an MCP server: what the server offers, and
// what an administrator approved.
type PinnedTool struct {
	// Server is the key of the MCP server, and Name the tool's name.
	Server string
	Name   string

	// Seen is the definition the server listed when the gateway last
	// looked, with its hash, and empty for a tool it no longer lists.
	// SeenAt is when it was first listed in this form. Cleaned is how
	// many hidden characters were removed from it.
	Seen     []byte
	SeenHash string
	SeenAt   time.Time
	Cleaned  int

	// Approved is the definition people get, with its hash, and empty for
	// a tool nobody approved. ApprovedBy and ApprovedAt say who did, and
	// when. A tool without an approved definition that names somebody is
	// one whose approval that person took back.
	Approved     []byte
	ApprovedHash string
	ApprovedBy   string
	ApprovedAt   time.Time
}

// namedTools is how many tools an entry of the audit log names.
const namedTools = 50

// NamingTools returns the entry with the names of the tools it is about
// among its details. A long list ends with how many more there are.
func NamingTools(entry v1alpha1.AuditEntry, names []string) v1alpha1.AuditEntry {
	details := maps.Clone(entry.Details)
	if details == nil {
		details = map[string]string{}
	}

	listed := strings.Join(names[:min(len(names), namedTools)], ", ")
	if len(names) > namedTools {
		listed += fmt.Sprintf(" and %d more", len(names)-namedTools)
	}

	details["tools"] = listed
	entry.Details = details

	return entry
}

// SkippedTool is a tool of a server that can't be offered to anyone.
type SkippedTool struct {
	// Name is the tool's name, and Reason why it was left out.
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

// ToolCheck is one look at the tools of an MCP server.
type ToolCheck struct {
	// Server is the key of the MCP server.
	Server string

	// At is when the gateway asked, and By the person whose sign-in it
	// used. By is empty for a server everyone reaches the same way.
	At time.Time
	By string

	// Problem is why the server's tools could not be read. Empty means
	// that they were.
	Problem string

	// Skipped are the tools the server listed that nobody can be offered.
	Skipped []SkippedTool
}

// Tools keeps what MCP servers offer and what was approved of it.
type Tools interface {
	// SeeTools stores a look at a server's tools. Tools that are missing
	// from seen are no longer listed. A look with a problem only stores
	// the check, and leaves what was seen before as it is.
	SeeTools(ctx context.Context, check ToolCheck, seen []PinnedTool) humane.Error

	// Tools returns the tools of a server by name, and the last look at
	// it. A server nobody looked at has a zero check.
	Tools(ctx context.Context, server string) ([]PinnedTool, ToolCheck, humane.Error)

	// ApprovedTools returns every tool with an approved definition.
	ApprovedTools(ctx context.Context) ([]PinnedTool, humane.Error)

	// ToolChecks returns the last look at every server, with the number
	// of tools that wait for an approval: new ones, changed ones and
	// approved ones the server no longer lists. A tool whose approval
	// somebody took back doesn't wait.
	ToolChecks(ctx context.Context) ([]ToolCheck, map[string]int, humane.Error)

	// ApproveTools approves the listed definition of each named tool, if
	// its hash is still the given one, and returns the names it approved.
	// A tool the server no longer lists is named with an empty hash, and
	// approving that takes it away from people. The entry is stored if
	// anything changed, with the names of those tools among its details.
	ApproveTools(ctx context.Context, server string, hashes map[string]string, entry v1alpha1.AuditEntry) ([]string, humane.Error)

	// RevokeTools takes the approval of the named tools back, and returns
	// the names that had one. The entry is stored like that of an
	// approval.
	RevokeTools(ctx context.Context, server string, names []string, entry v1alpha1.AuditEntry) ([]string, humane.Error)
}

// Vaults lists the vault for MCP sign-ins as the database has it.
type Vaults interface {
	// Vault returns every entry of the vault, the removed ones included.
	Vault(ctx context.Context) ([]state.Vaulted, humane.Error)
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

	// Users returns a page of users: people who sent a request, and people
	// an identity provider sent by SCIM who never did.
	Users(ctx context.Context, filter UserFilter) (v1alpha1.UserList, humane.Error)

	// User returns one user, or NotFoundError. Now is the end of the days
	// EstimatedRequests counts.
	User(ctx context.Context, identifier string, now time.Time) (v1alpha1.User, humane.Error)

	// Strangers returns those of the names that belong to no known user. A
	// name is an ID, an ID without its issuer, or a sign-in name.
	Strangers(ctx context.Context, names []string) ([]string, humane.Error)

	// Groups returns every group, sorted by name: those an identity
	// provider sent by SCIM, and those of the tokens of people who signed
	// in. UsedBy is left to the caller, who knows the configuration.
	Groups(ctx context.Context) ([]v1alpha1.Group, humane.Error)

	// Denial returns why a request was refused before it started, or
	// NotFoundError.
	Denial(ctx context.Context, requestID string) (state.Denial, humane.Error)

	// Connected lists the sign-ins people have at one MCP server, or at
	// all of them for an empty key, sorted by server and person. It
	// returns at most MaxConnected.
	Connected(ctx context.Context, server string) ([]Connected, humane.Error)

	// CallSessions lists the sessions in which a tool was called since the
	// given moment, the one with the newest call first. It returns at
	// most MaxCallSessions.
	CallSessions(ctx context.Context, since time.Time) ([]CallSession, humane.Error)

	// Calls lists calls of MCP tools, the newest first.
	Calls(ctx context.Context, filter CallFilter) (CallPage, humane.Error)

	// Denials lists refused requests, the newest first.
	Denials(ctx context.Context, filter DenialFilter) (DenialPage, humane.Error)

	// StoredContent says for which of the requests content is stored.
	StoredContent(ctx context.Context, requestIDs []string, now time.Time) (map[string]bool, humane.Error)

	// Decision returns why a request went where it went, or NotFoundError.
	Decision(ctx context.Context, requestID string) (Decision, humane.Error)

	// Group returns one group with the people in it, or NotFoundError. The
	// identifier is an ID of Groups, the ID an identity provider has for
	// the group, or its name.
	Group(ctx context.Context, identifier string) (v1alpha1.GroupDetail, humane.Error)

	// UnusedGroups returns those of the names that are no group anyone
	// has: no provisioned group by name or ID, and in nobody's last token.
	UnusedGroups(ctx context.Context, names []string) ([]string, humane.Error)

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

	// ReadContent returns what a request carried, or NotFoundError, and
	// writes the entry to the audit log in the same step: no read without
	// its record.
	ReadContent(ctx context.Context, requestID string, now time.Time, entry v1alpha1.AuditEntry) (state.Content, humane.Error)

	// Record stores an entry of the audit log for something that changed
	// nothing in the database, such as a person's sign-in at an MCP
	// server, which Redis keeps.
	Record(ctx context.Context, entry v1alpha1.AuditEntry) humane.Error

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

// Directory keeps the users and groups an identity provider sends by SCIM.
// Every change is stored together with its entry in the audit log, or not at
// all. The errors are NotFoundError, ConflictError and InvalidError where a
// caller can do something about them.
type Directory interface {
	// CreateDirectoryUser stores a user and returns it with its ID. A
	// deleted user or a placeholder with the same user name or external ID
	// comes back as this user.
	CreateDirectoryUser(ctx context.Context, user DirectoryUser, entry v1alpha1.AuditEntry) (DirectoryUser, humane.Error)

	// DirectoryUser returns one user. Deleted users and placeholders don't
	// exist for it.
	DirectoryUser(ctx context.Context, identifier string) (DirectoryUser, humane.Error)

	// DirectoryUsers returns the users a filter chooses, in a stable order,
	// and how many there are in all.
	DirectoryUsers(ctx context.Context, filter DirectoryFilter) ([]DirectoryUser, int, humane.Error)

	// ChangeDirectoryUser reads a user, lets change work on it and stores
	// the result, while nobody else can change the user. A change that
	// returns no entry stores nothing.
	ChangeDirectoryUser(ctx context.Context, identifier string, change func(DirectoryUser) (DirectoryUser, *v1alpha1.AuditEntry, humane.Error)) (DirectoryUser, humane.Error)

	// DeleteDirectoryUser takes a user out of every group and marks them as
	// deleted.
	DeleteDirectoryUser(ctx context.Context, identifier string, entry v1alpha1.AuditEntry) humane.Error

	// CreateDirectoryGroup stores a group with the members a change adds. If
	// one of them can't be added, there is no group either.
	CreateDirectoryGroup(ctx context.Context, group DirectoryGroup, members MemberChange, entry v1alpha1.AuditEntry) (DirectoryGroup, humane.Error)

	// DirectoryGroup returns one group, with its members if asked.
	DirectoryGroup(ctx context.Context, identifier string, members bool) (DirectoryGroup, humane.Error)

	// DirectoryGroups is DirectoryUsers for groups.
	DirectoryGroups(ctx context.Context, filter DirectoryFilter, members bool) ([]DirectoryGroup, int, humane.Error)

	// ChangeDirectoryGroup is ChangeDirectoryUser for a group. The group
	// comes without members, and what happens to them is the MemberChange.
	ChangeDirectoryGroup(ctx context.Context, identifier string, change func(DirectoryGroup) (DirectoryGroup, MemberChange, *v1alpha1.AuditEntry, humane.Error)) (DirectoryGroup, humane.Error)

	// DeleteDirectoryGroup removes a group and its memberships.
	DeleteDirectoryGroup(ctx context.Context, identifier string, entry v1alpha1.AuditEntry) humane.Error

	// LinkDirectory finds out which provisioned users are people of that
	// issuer who sent requests, and remembers it. PublishedDirectory does
	// the same before it reads. A list of users asks for it too, so that
	// someone who just sent their first request is one user and not two.
	LinkDirectory(ctx context.Context, issuer string) humane.Error

	// RecordDirectoryAccess stores an entry of the audit log for something
	// that changed no user and no group, such as a token for the SCIM
	// server that was handed out or refused.
	RecordDirectoryAccess(ctx context.Context, entry v1alpha1.AuditEntry) humane.Error

	// PublishedDirectory returns everything, in the form replicas load.
	// Before that it links provisioned users to the users of that issuer
	// who sent requests.
	PublishedDirectory(ctx context.Context, issuer string) (directory.Document, humane.Error)
}
