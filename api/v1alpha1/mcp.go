package v1alpha1

import "time"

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
}

// ToolServerList is a list of MCP servers.
type ToolServerList struct {
	// Items are the servers the person may use.
	Items []ToolServer `json:"items"`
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
