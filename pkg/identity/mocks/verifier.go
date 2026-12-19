// Package mocks holds a hand-written verifier for tests.
package mocks

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// Verifier accepts the tokens in its map.
type Verifier struct {
	// Principals maps tokens to callers.
	Principals map[string]identity.Principal

	// Problem refuses every token, if set.
	Problem humane.Error
}

var _ identity.Verifier = (*Verifier)(nil)

// Verify implements identity.Verifier.
func (mock *Verifier) Verify(_ context.Context, token string) (identity.Principal, humane.Error) {
	if mock.Problem != nil {
		return identity.Principal{}, mock.Problem
	}

	principal, known := mock.Principals[token]
	if !known {
		return identity.Principal{}, humane.New("Your token could not be verified.", "Use a token the test knows.")
	}

	return principal, nil
}
