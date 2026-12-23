package state

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// The kinds of entries in the vault.
const (
	// KindGrant is what an MCP server gave one person: their tokens.
	KindGrant = "grant"

	// KindClient is how the gateway is registered at the authorization
	// server of an MCP server. Its User is empty.
	KindClient = "client"
)

// The states of a grant.
const (
	// GrantConnected is a grant that works.
	GrantConnected = "connected"

	// GrantLost is a grant the authorization server no longer accepts.
	// The person has to connect again.
	GrantLost = "lost"
)

// Vaulted is one entry of the vault. The secret part is sealed before it gets
// here, so Redis, Postgres and their backups never hold a token in the
// clear. What stays readable is what lists and audits need.
type Vaulted struct {
	// Kind is KindGrant or KindClient.
	Kind string `json:"kind"`

	// User is the person a grant belongs to, as `issuer:user`.
	User string `json:"user,omitempty"`

	// Server is the key of the MCP server.
	Server string `json:"server"`

	// Issuer is the authorization server that issued it.
	Issuer string `json:"issuer,omitempty"`

	// Scopes are what was granted.
	Scopes []string `json:"scopes,omitempty"`

	// State is GrantConnected or GrantLost.
	State string `json:"state,omitempty"`

	// ConnectedAt is when the person gave their consent, UpdatedAt when
	// the entry last changed, and ExpiresAt when the access token ends.
	// ExpiresAt is zero for a token without an end.
	ConnectedAt time.Time `json:"connectedAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
	ExpiresAt   time.Time `json:"expiresAt,omitzero"`

	// Version counts the changes. A higher one wins everywhere.
	Version int64 `json:"version"`

	// Sealed is the secret part.
	Sealed string `json:"sealed,omitempty"`

	// Deleted marks an entry that was removed. It travels to Postgres like
	// a change, so that a restore doesn't bring the entry back.
	Deleted bool `json:"deleted,omitempty"`
}

// WaitingVaulted is a change of the vault that waits in Redis for a worker.
type WaitingVaulted struct {
	// ID is the entry in Redis, for ForgetVaulted.
	ID string

	// Vaulted is the entry as it was after the change.
	Vaulted Vaulted
}

// Vault keeps the sealed tokens of MCP servers where every replica reaches
// them. Postgres has the record, and a worker copies every change there.
type Vault interface {
	// Vaulted returns an entry. A missing one is reported as false. One
	// that was removed is missing too, and comes with the version of its
	// removal, which the next write has to expect.
	Vaulted(ctx context.Context, kind, user, server string) (Vaulted, bool, humane.Error)

	// VaultedOf returns the grants of a person.
	VaultedOf(ctx context.Context, user string) ([]Vaulted, humane.Error)

	// Vault writes an entry if its version in Redis is still expected, and
	// reports whether it did. Zero expects that there is none. The entry is
	// stored with the next version, and handed to the workers in the same
	// step.
	Vault(ctx context.Context, kept Vaulted, expected int64) (bool, humane.Error)

	// Drop removes an entry and tells the workers. What stays is a mark
	// with a version, so that a restore from the database can't bring
	// back an entry that was removed a moment ago.
	Drop(ctx context.Context, kind, user, server string, now time.Time) humane.Error

	// Hold takes or renews the right to refresh a grant, and reports
	// whether the owner has it.
	Hold(ctx context.Context, user, server, owner string, lease time.Duration) (bool, humane.Error)

	// Release gives the right back, if the owner still has it.
	Release(ctx context.Context, user, server, owner string) humane.Error
}

// VaultJobs is what the workers do with the vault.
type VaultJobs interface {
	// WaitingVaulted returns up to count changes, the oldest first, and
	// leaves them there.
	WaitingVaulted(ctx context.Context, count int64) ([]WaitingVaulted, humane.Error)

	// ForgetVaulted removes changes a worker has stored.
	ForgetVaulted(ctx context.Context, identifiers []string) humane.Error

	// RestoreVaulted puts entries back that Redis has lost. An entry Redis
	// has in the same or a newer version stays as it is.
	RestoreVaulted(ctx context.Context, entries []Vaulted) humane.Error
}
