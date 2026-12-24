package v1alpha1

import (
	"encoding/json"
	"time"
)

// The statuses of an MCP server for one person.
const (
	// ToolServerReady needs nothing from the person.
	ToolServerReady = "ready"

	// ToolServerConnected is a server the person has signed in to.
	ToolServerConnected = "connected"

	// ToolServerNotConnected waits for the person's sign-in.
	ToolServerNotConnected = "not_connected"

	// ToolServerExpired is a sign-in the server no longer accepts.
	ToolServerExpired = "expired"
)

// ToolServer is an MCP server behind the gateway, as the person who asks
// sees it.
type ToolServer struct {
	// Key names the server in addresses and commands.
	Key string `json:"key"`

	// Title is what people call it.
	Title string `json:"title"`

	// Description says in a sentence what it is for.
	Description string `json:"description,omitempty"`

	// URL is the address a client connects to.
	URL string `json:"url"`

	// CallsPerMinute is how many of the server's tools the person may
	// call within a minute. A server without a limit has none.
	CallsPerMinute int `json:"callsPerMinute,omitempty"`

	// SignIn is `personal` if every person signs in to the server
	// themselves, and `none` if there is nothing for them to do.
	SignIn string `json:"signIn"`

	// Status is `ready`, `connected`, `not_connected` or `expired`.
	Status string `json:"status"`

	// Scopes are the permissions the person gave the gateway.
	Scopes []string `json:"scopes,omitempty"`

	// ConnectedAt is when the person gave their consent.
	ConnectedAt *time.Time `json:"connectedAt,omitempty"`

	// RenewedAt is when the gateway last got new tokens from the server.
	RenewedAt *time.Time `json:"renewedAt,omitempty"`

	// Tools is `pinned` if people get the tools an administrator
	// approved, and `open` if they get whatever the server lists.
	Tools string `json:"tools"`

	// ToolCount is how many tools of a server with pinned tools are
	// approved.
	ToolCount *int `json:"toolCount,omitempty"`

	// Waiting is how many tools wait for an administrator: new ones,
	// changed ones and approved ones the server dropped. Only viewers
	// and administrators get it.
	Waiting *int `json:"waiting,omitempty"`

	// Off is set while nobody reaches the server, because an
	// administrator switched it or all of MCP off. Only viewers and
	// administrators are told who did.
	Off *ToolStop `json:"off,omitempty"`
}

// ToolServerList is a list of MCP servers.
type ToolServerList struct {
	// Items are the servers the person may use.
	Items []ToolServer `json:"items"`

	// Address is the one address at which a client finds the tools of
	// all of them. It is empty without servers.
	Address string `json:"address,omitempty"`
}

// ToolConnectionStart is where a person gives their consent.
type ToolConnectionStart struct {
	// URL is the consent page of the server. It works once, for ten
	// minutes, and only in the browser of the person it was made for.
	URL string `json:"url"`

	// ExpiresAt is when the link stops working.
	ExpiresAt time.Time `json:"expiresAt"`
}

// ToolConnectionEnd says what a disconnect did.
type ToolConnectionEnd struct {
	// Removed is true if there was a sign-in, which the gateway has now
	// deleted.
	Removed bool `json:"removed"`

	// Revoked is true if the server was told and took its tokens back.
	// Without that, the person's consent still stands at the server, and
	// only they can remove it there.
	Revoked bool `json:"revoked"`
}

// The states of a tool in a review.
const (
	// ToolApproved is a tool people get, as the server lists it.
	ToolApproved = "approved"

	// ToolNew is a tool the server lists that nobody approved yet.
	ToolNew = "new"

	// ToolChanged is an approved tool whose definition the server
	// changed. People keep the approved one.
	ToolChanged = "changed"

	// ToolGone is an approved tool the server no longer lists.
	ToolGone = "gone"

	// ToolRevoked is a tool whose approval somebody took back.
	ToolRevoked = "revoked"
)

// ToolReview is the tools of one MCP server, for the people who decide
// which of them everyone gets.
type ToolReview struct {
	// Server is the key of the MCP server.
	Server string `json:"server"`

	// CheckedAt is when the gateway last asked the server for its tools.
	// It is missing before the first look.
	CheckedAt *time.Time `json:"checkedAt,omitempty"`

	// CheckedBy is whose sign-in the gateway used, for a server every
	// person signs in to themselves.
	CheckedBy string `json:"checkedBy,omitempty"`

	// Problem is why the last look failed. The tools are then as they
	// were at the look before.
	Problem string `json:"problem,omitempty"`

	// Skipped are tools the server lists that can't be offered to anyone.
	Skipped []SkippedTool `json:"skipped,omitempty"`

	// Waiting is how many tools wait for a decision.
	Waiting int `json:"waiting"`

	// Tools are the tools by name.
	Tools []ReviewedTool `json:"tools"`
}

// SkippedTool is a tool that can't be offered to anyone.
type SkippedTool struct {
	// Name is the tool's name, as far as it can be shown.
	Name string `json:"name"`

	// Reason says why it was left out.
	Reason string `json:"reason"`
}

// ReviewedTool is one tool in a review.
type ReviewedTool struct {
	// Name is the tool's name.
	Name string `json:"name"`

	// State is `approved`, `new`, `changed`, `gone` or `revoked`.
	State string `json:"state"`

	// Offered is what the server lists now. It is missing for a tool the
	// server dropped.
	Offered *ToolDefinition `json:"offered,omitempty"`

	// Approved is what people get. It is missing for a tool nobody
	// approved.
	Approved *ToolDefinition `json:"approved,omitempty"`

	// By is who approved the tool or took the approval back, and At
	// when.
	By string     `json:"by,omitempty"`
	At *time.Time `json:"at,omitempty"`

	// OfferedAt is when the server first listed the tool in this form.
	OfferedAt *time.Time `json:"offeredAt,omitempty"`

	// Warnings are what a reviewer should know before approving.
	Warnings []string `json:"warnings,omitempty"`
}

// ToolDefinition is one definition of a tool.
type ToolDefinition struct {
	// Hash names the definition. An approval names the hash it is for.
	Hash string `json:"hash"`

	// Definition is the definition as a client gets it.
	Definition json.RawMessage `json:"definition"`

	// ReadOnly, Destructive, Idempotent and OpenWorld are the server's
	// own claims about the tool, with the protocol's defaults: a tool
	// that doesn't say it only reads may change and destroy things.
	ReadOnly    bool `json:"readOnly"`
	Destructive bool `json:"destructive"`
	Idempotent  bool `json:"idempotent"`
	OpenWorld   bool `json:"openWorld"`

	// Cleaned is how many invisible characters the gateway removed.
	Cleaned int `json:"cleaned,omitempty"`
}

// ToolApproval approves tools of a server.
type ToolApproval struct {
	// Tools are the tools to approve.
	Tools []ToolApprovalItem `json:"tools"`
}

// ToolApprovalItem names one definition.
type ToolApprovalItem struct {
	// Name is the tool's name.
	Name string `json:"name"`

	// Hash is the hash of the offered definition the reviewer read. It is
	// empty for a tool the server dropped, which is then taken away.
	Hash string `json:"hash"`
}

// ToolApprovalResult says what an approval did.
type ToolApprovalResult struct {
	// Approved are the tools that are approved now.
	Approved []string `json:"approved"`

	// Changed are the tools whose definition is no longer the one that
	// was named. They are as they were.
	Changed []string `json:"changed"`

	// Review is the server's tools after the approval.
	Review ToolReview `json:"review"`
}

// ToolRevocation says what taking an approval back did.
type ToolRevocation struct {
	// Revoked is true if the tool had an approval.
	Revoked bool `json:"revoked"`
}

// ToolCall is the record of one call of a tool of an MCP server. It has
// no arguments and no result.
type ToolCall struct {
	// ID names the call.
	ID string `json:"id"`

	// At is when the call arrived.
	At time.Time `json:"at"`

	// User is the ID of who called, and UserName their name, where the
	// gateway knows one.
	User     string `json:"user"`
	UserName string `json:"userName,omitempty"`

	// Client and ClientVersion are the program that called, as far as its
	// headers say.
	Client        string `json:"client,omitempty"`
	ClientVersion string `json:"clientVersion,omitempty"`

	// Session is the session of a client of an older revision of the
	// protocol. The current revision has none.
	Session string `json:"session,omitempty"`

	// Revision is the revision of the protocol the client spoke.
	Revision string `json:"revision,omitempty"`

	// Server is the key of the MCP server, and Tool the name of the tool.
	Server string `json:"server"`
	Tool   string `json:"tool"`

	// Decision is `allowed`, `flagged`, `redacted` or `denied`.
	Decision string `json:"decision"`

	// Reason is the code of the rule or check that decided: `not_approved`,
	// `secret_found`, or the reason a rule gave. Rule is the file and line
	// of that rule, such as `tool/main.sigil:6`.
	Reason string `json:"reason,omitempty"`
	Rule   string `json:"rule,omitempty"`

	// Why says the same in a sentence. A call nothing objected to has
	// none.
	Why string `json:"why,omitempty"`

	// Secrets are the kinds of secrets found in the arguments, never the
	// secrets themselves.
	Secrets []string `json:"secrets,omitempty"`

	// Status is the HTTP status the client got. A call the gateway refuses
	// has 200, because the refusal is a tool result.
	Status int `json:"status"`

	// DurationMillis is how long the call took.
	DurationMillis int64 `json:"durationMillis"`

	// ArgumentBytes is the size of the arguments.
	ArgumentBytes int `json:"argumentBytes"`
}

// ToolCallList is a page of tool calls, the newest first.
type ToolCallList struct {
	// Items are the calls.
	Items []ToolCall `json:"items"`

	// NextPage is the `page` of the next request, or empty at the end.
	NextPage string `json:"nextPage,omitempty"`
}

// ToolStop is one switch an administrator pulled.
type ToolStop struct {
	// At is when.
	At time.Time `json:"at"`

	// By is the ID of the administrator.
	By string `json:"by,omitempty"`

	// ByName is their name, where the gateway knows one.
	ByName string `json:"byName,omitempty"`

	// Reason is what they wrote. People whose requests are refused are
	// told it.
	Reason string `json:"reason,omitempty"`
}

// ToolControl is what is switched off about MCP, and the servers.
type ToolControl struct {
	// Off is set while every MCP request is refused.
	Off *ToolStop `json:"off,omitempty"`

	// Servers are the MCP servers, sorted by key.
	Servers []ControlledServer `json:"servers"`

	// Disconnected is how many sign-ins the request that got this answer
	// removed.
	Disconnected int `json:"disconnected,omitempty"`
}

// ControlledServer is an MCP server as an administrator switches it.
type ControlledServer struct {
	// Key is the key in the configuration, and Title what people see.
	Key   string `json:"key"`
	Title string `json:"title"`

	// SignIn is `personal` for a server every person signs in to
	// themselves, and `shared` for the others.
	SignIn string `json:"signIn"`

	// Disabled is set while nobody reaches the server.
	Disabled *ToolStop `json:"disabled,omitempty"`

	// Connected is how many people have a sign-in at the server.
	Connected int `json:"connected"`
}

// ToolStopOrder switches MCP, or one server, off.
type ToolStopOrder struct {
	// Reason is why. People whose requests are refused are told it.
	Reason string `json:"reason"`

	// Disconnect also removes the sign-in of everyone at the server, for
	// a server that is switched off.
	Disconnect bool `json:"disconnect,omitempty"`
}

// PersonConnection is one person's sign-in at an MCP server.
type PersonConnection struct {
	// User is the ID of the person, and UserName their name, where the
	// gateway knows one.
	User     string `json:"user"`
	UserName string `json:"userName,omitempty"`

	// Server is the key of the MCP server.
	Server string `json:"server"`

	// Lost is true if the server no longer accepts the sign-in.
	Lost bool `json:"lost,omitempty"`

	// ConnectedAt is when the person gave their consent, and RenewedAt
	// when the gateway last got new tokens.
	ConnectedAt time.Time `json:"connectedAt"`
	RenewedAt   time.Time `json:"renewedAt"`
}

// PersonConnectionList is the sign-ins people have at MCP servers.
type PersonConnectionList struct {
	// Items are sorted by server and person.
	Items []PersonConnection `json:"items"`

	// Truncated is true if there are more than the list holds.
	Truncated bool `json:"truncated,omitempty"`
}

// ToolDisconnectionOrder cuts a person off from MCP servers.
type ToolDisconnectionOrder struct {
	// User is the ID of the person.
	User string `json:"user"`

	// Server is the key of one MCP server. Empty means all of them.
	Server string `json:"server,omitempty"`

	// Reason is why, for the audit log.
	Reason string `json:"reason,omitempty"`
}

// ToolDisconnection says what cutting a person off did.
type ToolDisconnection struct {
	// Removed are the sign-ins the gateway deleted.
	Removed []RemovedConnection `json:"removed"`
}

// RemovedConnection is a sign-in the gateway deleted.
type RemovedConnection struct {
	// Server is the key of the MCP server.
	Server string `json:"server"`

	// Revoked is true if the server confirmed that it no longer accepts
	// the tokens. Without that, the person's consent still stands there.
	Revoked bool `json:"revoked"`
}

// ToolSession is a session of a client of an older revision of the
// protocol, as the calls made in it show it.
type ToolSession struct {
	// Session is the session ID.
	Session string `json:"session"`

	// User is the ID of the person, and UserName their name, where the
	// gateway knows one.
	User     string `json:"user"`
	UserName string `json:"userName,omitempty"`

	// Server is the key of the MCP server, and Client the program.
	Server string `json:"server"`
	Client string `json:"client,omitempty"`

	// First and Last are when its first and its last call arrived.
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`

	// Calls is how many calls it made, and Denied how many of them the
	// gateway refused.
	Calls  int `json:"calls"`
	Denied int `json:"denied"`

	// Ended is set for a session an administrator ended.
	Ended *ToolStop `json:"ended,omitempty"`
}

// ToolSessionList is the sessions of the last day, the one with the
// newest call first.
type ToolSessionList struct {
	// Items are the sessions.
	Items []ToolSession `json:"items"`
}

// ToolSessionEndOrder ends a session.
type ToolSessionEndOrder struct {
	// Session is the session ID.
	Session string `json:"session"`

	// Reason is why, for the audit log.
	Reason string `json:"reason,omitempty"`
}

// ClientAuthorization is what a program asks a person to allow: its
// access to one MCP server in their name. The consent page shows it.
type ClientAuthorization struct {
	// ID identifies the request.
	ID string `json:"id"`

	// Problem says why the request can't be answered at all, such as a
	// program the gateway doesn't know. Everything else is empty then.
	Problem string `json:"problem,omitempty"`

	// Client is the program's name, and ClientID what it calls itself.
	Client   string `json:"client,omitempty"`
	ClientID string `json:"clientId,omitempty"`

	// Known says how the gateway knows the program: `entered` by an
	// administrator, `document` for one that describes itself at the
	// address that is its ID, or `registered` for one that registered
	// itself, whose name is only what it said.
	Known string `json:"known,omitempty"`

	// RedirectTo is where the browser goes afterwards: a host name,
	// `this computer`, or the app that registered a scheme.
	RedirectTo string `json:"redirectTo,omitempty"`

	// Server is the key of the MCP server and ServerTitle its name.
	Server      string `json:"server,omitempty"`
	ServerTitle string `json:"serverTitle,omitempty"`

	// Allowed is false if the caller may not use the server, so that a
	// yes would be refused.
	Allowed bool `json:"allowed"`

	// Days is how long a yes lasts before the program asks again, in
	// days, and Hours the same for less than two days.
	Days  int `json:"days,omitempty"`
	Hours int `json:"hours,omitempty"`
}

// ClientDecision is a person's answer to a ClientAuthorization.
type ClientDecision struct {
	// Allow is the yes or the no.
	Allow bool `json:"allow"`
}

// ClientRedirect is where the browser goes with the answer.
type ClientRedirect struct {
	// Redirect is the address of the program, with the answer.
	Redirect string `json:"redirect"`
}

// ClientGrant is a program a person allowed to use one MCP server.
type ClientGrant struct {
	// ID identifies it.
	ID string `json:"id"`

	// User is the person and UserName their name.
	User     string `json:"user"`
	UserName string `json:"userName,omitempty"`

	// Client is the program's name, and ClientID what it calls itself.
	Client   string `json:"client"`
	ClientID string `json:"clientId"`

	// Server is the key of the MCP server and ServerTitle its name.
	Server      string `json:"server"`
	ServerTitle string `json:"serverTitle,omitempty"`

	// CreatedAt is when the person said yes, UsedAt when the program
	// last renewed its token, and ExpiresAt when it has to ask again.
	CreatedAt time.Time `json:"createdAt"`
	UsedAt    time.Time `json:"usedAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// ClientGrantList is the programs a person allowed.
type ClientGrantList struct {
	// Items are the most recently used first.
	Items []ClientGrant `json:"items"`

	// Enabled is false on a gateway where programs can't sign in this
	// way, so that a page can leave the list out.
	Enabled bool `json:"enabled"`
}
