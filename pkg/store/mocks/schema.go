package mocks

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Schema is always up to date.
type Schema struct {
	// Problem fails every method, if set.
	Problem humane.Error
}

var _ store.Schema = (*Schema)(nil)

// Migrate implements store.Schema.
func (schema *Schema) Migrate(context.Context) humane.Error {
	return schema.Problem
}

// Current implements store.Schema.
func (schema *Schema) Current(context.Context) humane.Error {
	return schema.Problem
}
