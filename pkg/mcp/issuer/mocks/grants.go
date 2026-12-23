// Package mocks has hand-written stand-ins for what pkg/mcp/issuer needs
// from others.
package mocks

import (
	"context"
	"slices"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
)

var _ issuer.Grants = (*Grants)(nil)

// Grants keeps grants in memory, the way the database does.
type Grants struct {
	// Problem is returned by every method, if set.
	Problem humane.Error

	// Limit is how many clients may register. Zero means any number.
	Limit int

	mutex    sync.Mutex
	grants   map[string]issuer.Grant
	renewals map[string]string
	tokens   map[string]issuer.Renewal
	clients  map[string]issuer.Client
}

// NewGrants returns an empty store.
func NewGrants() *Grants {
	return &Grants{grants: map[string]issuer.Grant{}, renewals: map[string]string{}, tokens: map[string]issuer.Renewal{}, clients: map[string]issuer.Client{}}
}

// StartGrant implements issuer.Grants.
func (grants *Grants) StartGrant(_ context.Context, grant issuer.Grant, first issuer.Renewal) humane.Error {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	if grants.Problem != nil {
		return grants.Problem
	}

	grants.grants[grant.ID] = grant
	grants.renewals[first.Refresh], grants.tokens[first.Refresh] = grant.ID, first

	return nil
}

// Renewal implements issuer.Grants.
func (grants *Grants) Renewal(_ context.Context, refresh string) (issuer.Grant, issuer.Renewal, bool, humane.Error) {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	if grants.Problem != nil {
		return issuer.Grant{}, issuer.Renewal{}, false, grants.Problem
	}

	id, found := grants.renewals[refresh]

	return grants.grants[id], grants.tokens[refresh], found, nil
}

// Renew implements issuer.Grants.
func (grants *Grants) Renew(_ context.Context, grant, used string, next issuer.Renewal) humane.Error {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	if grants.Problem != nil {
		return grants.Problem
	}

	if before := grants.tokens[used]; before.SupersededAt.IsZero() {
		before.SupersededAt = next.CreatedAt
		grants.tokens[used] = before
	}

	grants.renewals[next.Refresh], grants.tokens[next.Refresh] = grant, next

	kept := grants.grants[grant]
	kept.UsedAt = next.CreatedAt
	grants.grants[grant] = kept

	return nil
}

// GrantsOf implements issuer.Grants.
func (grants *Grants) GrantsOf(_ context.Context, user string, now time.Time) ([]issuer.Grant, humane.Error) {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	var found []issuer.Grant

	for _, grant := range grants.grants {
		if grant.Person.ID == user && now.Before(grant.ExpiresAt) {
			found = append(found, grant)
		}
	}

	slices.SortFunc(found, func(left, right issuer.Grant) int { return right.UsedAt.Compare(left.UsedAt) })

	return found, grants.Problem
}

// EndGrant implements issuer.Grants.
func (grants *Grants) EndGrant(_ context.Context, id, user string) (issuer.Grant, []string, bool, humane.Error) {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	grant, found := grants.grants[id]
	if grants.Problem != nil || !found || (user != "" && grant.Person.ID != user) {
		return issuer.Grant{}, nil, false, grants.Problem
	}

	var access []string

	for refresh, owner := range grants.renewals {
		if owner == id {
			access = append(access, grants.tokens[refresh].Access)

			delete(grants.renewals, refresh)
			delete(grants.tokens, refresh)
		}
	}

	delete(grants.grants, id)

	return grant, access, true, nil
}

// GrantOfAccess implements issuer.Grants.
func (grants *Grants) GrantOfAccess(_ context.Context, access string) (string, bool, humane.Error) {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	for refresh, renewal := range grants.tokens {
		if renewal.Access == access {
			return grants.renewals[refresh], true, grants.Problem
		}
	}

	return "", false, grants.Problem
}

// RegisterClient implements issuer.Grants.
func (grants *Grants) RegisterClient(_ context.Context, client issuer.Client, _ time.Time) (bool, humane.Error) {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	if grants.Problem != nil || (grants.Limit > 0 && len(grants.clients) >= grants.Limit) {
		return false, grants.Problem
	}

	grants.clients[client.ID] = client

	return true, nil
}

// RegisteredClient implements issuer.Grants.
func (grants *Grants) RegisteredClient(_ context.Context, id string) (issuer.Client, bool, humane.Error) {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	client, found := grants.clients[id]

	return client, found, grants.Problem
}

// Count is how many grants there are.
func (grants *Grants) Count() int {
	grants.mutex.Lock()
	defer grants.mutex.Unlock()

	return len(grants.grants)
}
