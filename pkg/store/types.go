package store

import (
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/filter"
)

// Price is what a model costs at an upstream.
type Price struct {
	// Upstream is the configured name.
	Upstream string

	// Model is the name clients use.
	Model string

	// Price holds the rates.
	Price config.Price
}

// Grant is a grant with the start of its window.
type Grant struct {
	v1alpha1.Grant

	// WindowStart tells a restored Redis which window the money belongs to.
	WindowStart time.Time
}

// Scope limits what a question is about.
type Scope struct {
	// User is an exact user ID. Empty means everyone.
	User string

	// From is the first moment. Zero means from the beginning.
	From time.Time

	// To is not included. Zero means until now.
	To time.Time

	// Filter is what people typed into the search.
	Filter filter.Filter
}

// Decision is a request with the trace of how it was routed.
type Decision struct {
	// User is the ID of the caller, to decide who may read it.
	User string

	// RequestedModel is the name the client sent.
	RequestedModel string

	// Model is the model behind it.
	Model string

	// Tried are the calls as the event lists them. They stand in where
	// Trace is nil.
	Tried []state.Attempt

	// Trace is nil for a request from before traces were kept, and for one
	// whose replica died before it ended.
	Trace *state.Trace

	// Calls is how many calls to providers the event counted, and Last is
	// what the event itself says about the one that ended the request. It
	// stands in where neither Trace nor Tried knows the calls, as for
	// events an older gateway stored. Its duration is the whole request's.
	Calls int
	Last  state.TraceCall
}

// EventFilter selects usage events.
type EventFilter struct {
	Scope

	// Cursor continues after this event. 0 starts at the beginning, or at
	// the end for the descending order.
	Cursor int64

	// Descending returns the newest first.
	Descending bool

	// Limit is the most to return.
	Limit int
}

// Dimension is something usage can be grouped by.
type Dimension string

// The dimensions.
const (
	// DimensionUser groups by the caller.
	DimensionUser Dimension = "user"

	// DimensionGroup counts a request in each of the caller's groups.
	DimensionGroup Dimension = "group"

	// DimensionModel groups by the model behind the requested name.
	DimensionModel Dimension = "model"

	// DimensionUpstream groups by where it ran.
	DimensionUpstream Dimension = "upstream"

	// DimensionClient groups by program.
	DimensionClient Dimension = "client"

	// DimensionSession groups by conversation.
	DimensionSession Dimension = "session"

	// DimensionDay groups by day in UTC.
	DimensionDay Dimension = "day"

	// DimensionHour groups by hour in UTC.
	DimensionHour Dimension = "hour"
)

// Dimensions returns all of them.
func Dimensions() []Dimension {
	return []Dimension{
		DimensionUser, DimensionGroup, DimensionModel, DimensionUpstream,
		DimensionClient, DimensionSession, DimensionDay, DimensionHour,
	}
}

// SummaryFilter selects and groups usage.
type SummaryFilter struct {
	Scope

	// GroupBy lists the dimensions.
	GroupBy []Dimension
}

// HealthFilter selects a span of the providers' health.
type HealthFilter struct {
	// From is the first moment, a multiple of Step.
	From time.Time

	// To is not included.
	To time.Time

	// Step is the length of a bucket, in whole minutes.
	Step time.Duration

	// Now tells breaks that are over from those that still hold.
	Now time.Time
}

// SessionFilter selects sessions.
type SessionFilter struct {
	Scope

	// ByCost returns the most expensive first instead of the newest.
	ByCost bool

	// Page is the token of the page.
	Page string
}

// UserFilter selects users.
type UserFilter struct {
	// Text is part of the name, the ID, or what an identity provider sent
	// as user name, external ID or email.
	Text string

	// Page is the token of the page.
	Page string

	// Now is the end of the days EstimatedRequests counts.
	Now time.Time
}

// DirectoryUser is a user an identity provider sent by SCIM.
type DirectoryUser struct {
	// ID is the ID the gateway gave, which SCIM calls `id`.
	ID string

	// ExternalID is the ID the identity provider chose to send.
	ExternalID string

	// UserName is the SCIM user name. No two users have the same one,
	// whatever its case.
	UserName string

	// Email is the work address.
	Email string

	// DisplayName is for people.
	DisplayName string

	// Active is false when the identity provider disabled the user.
	Active bool

	// Linked is the ID of the user who sent requests, as `issuer:user`,
	// once the two are known to be the same person.
	Linked string

	// Resource is the SCIM resource as a JSON object, with every attribute
	// the identity provider sent, so that it gets back what it stored.
	Resource []byte

	// Created and Changed are the times of the first and the last write.
	Created, Changed time.Time
}

// DirectoryGroup is a group an identity provider sent by SCIM.
type DirectoryGroup struct {
	// ID is the ID the gateway gave.
	ID string

	// ExternalID is the ID the identity provider has for the group. It
	// stays when the group is renamed.
	ExternalID string

	// DisplayName is the name rules use. No two groups have the same one,
	// whatever its case.
	DisplayName string

	// Resource is the SCIM resource as a JSON object, without the members.
	Resource []byte

	// Members are the users in the group, if they were asked for.
	Members []DirectoryMember

	// MemberCount is how many there are, asked for or not.
	MemberCount int

	// Created and Changed are the times of the first and the last write.
	Created, Changed time.Time
}

// DirectoryMember is a user in a group.
type DirectoryMember struct {
	// ID is the DirectoryUser's ID.
	ID string

	// Name is their user name.
	Name string
}

// DirectoryFilter chooses users or groups. What is set has to match, all of
// it, without regard to case except for the IDs.
type DirectoryFilter struct {
	// ID is the gateway's ID.
	ID string

	// ExternalID is the identity provider's ID.
	ExternalID string

	// Name is the user name of a user or the display name of a group.
	Name string

	// Email is the work address of a user.
	Email string

	// Start is the place of the first result, counted from 1.
	Start int

	// Count is how many results to return at most.
	Count int
}

// MemberChange is what a request does to the members of a group.
type MemberChange struct {
	// Replace removes everyone first.
	Replace bool

	// Add and Remove are IDs of users, external IDs or user names. Adding a
	// member twice and removing one who isn't in the group change nothing.
	Add, Remove []string

	// Strict refuses to add a member the gateway doesn't know. Otherwise
	// such a member is kept as a placeholder, and becomes a user when the
	// identity provider sends one with that ID.
	Strict bool
}

// Empty reports whether the change changes nothing.
func (change MemberChange) Empty() bool {
	return !change.Replace && len(change.Add) == 0 && len(change.Remove) == 0
}

const (
	// MaxConnected is how many sign-ins Connected returns.
	MaxConnected = 5000

	// MaxCallSessions is how many sessions CallSessions returns.
	MaxCallSessions = 500
)

// Connected is one person's sign-in at an MCP server. It holds no secret.
type Connected struct {
	// User is the ID of the person, and UserName their name, where the
	// gateway knows one.
	User     string
	UserName string

	// Server is the key of the MCP server.
	Server string

	// Lost is true if the server no longer accepts the sign-in.
	Lost bool

	// ConnectedAt is when the person gave their consent, and RenewedAt
	// when the gateway last got new tokens.
	ConnectedAt time.Time
	RenewedAt   time.Time
}

// CallSession is a session of a client of an older revision of the
// protocol, as the calls made in it show it.
type CallSession struct {
	// Session is the session ID.
	Session string

	// User is the ID of the person, and UserName their name, where the
	// gateway knows one.
	User     string
	UserName string

	// Server is the key of the MCP server, and Client the program.
	Server string
	Client string

	// First and Last are when its first and its last call arrived.
	First time.Time
	Last  time.Time

	// Calls is how many calls it made, and Denied how many of them the
	// gateway refused.
	Calls  int
	Denied int
}

// CallFilter says which tool calls are asked for. An empty field is no
// condition.
type CallFilter struct {
	// User is the ID of the person.
	User string

	// Server is the key of an MCP server, and Tool the name of a tool.
	Server string
	Tool   string

	// Decision is one of the decisions of state.ToolCall.
	Decision string

	// Session is the ID of one session of a client. Clients of the
	// newest revision of the protocol have none.
	Session string

	// From and To bound the time a call arrived at. A zero time is no
	// bound.
	From, To time.Time

	// Page is NextPage of the page before, or empty.
	Page string
}

// ListedCall is a tool call in a list.
type ListedCall struct {
	state.ToolCall

	// UserName is the name of the person, where the gateway knows one.
	UserName string
}

// CallPage is a page of tool calls, the newest first.
type CallPage struct {
	// Items are the calls.
	Items []ListedCall

	// NextPage is empty at the end.
	NextPage string
}

// DenialFilter says which refused requests are asked for.
type DenialFilter struct {
	// User is the ID of the person, or empty for everybody.
	User string

	// From and To bound the time a request arrived at. A zero time is no
	// bound.
	From, To time.Time

	// Page is NextPage of the page before, or empty.
	Page string
}

// ListedDenial is a refused request in a list.
type ListedDenial struct {
	state.Denial

	// UserName is the name of the person, where the gateway knows one.
	UserName string
}

// DenialPage is a page of refused requests, the newest first.
type DenialPage struct {
	// Items are the requests.
	Items []ListedDenial

	// NextPage is empty at the end.
	NextPage string

	// More counts the refusals in the whole range that got no record,
	// because a replica records only a few of each person in a minute.
	More int64
}
