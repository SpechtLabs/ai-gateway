// Package mocks holds a hand-written searcher for tests.
package mocks

import (
	"context"
	"slices"
	"sync"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

// Searcher remembers its queries. Without SearchFunc it finds nothing.
type Searcher struct {
	// SearchFunc answers the queries.
	SearchFunc func(ctx context.Context, query websearch.Query) ([]websearch.Result, humane.Error)

	lock    sync.Mutex
	queries []websearch.Query
}

var _ websearch.Searcher = (*Searcher)(nil)

// Search implements websearch.Searcher.
func (mock *Searcher) Search(ctx context.Context, query websearch.Query) ([]websearch.Result, humane.Error) {
	mock.lock.Lock()
	mock.queries = append(mock.queries, query)
	mock.lock.Unlock()

	if mock.SearchFunc == nil {
		return nil, nil
	}

	return mock.SearchFunc(ctx, query)
}

// Queries returns the queries so far. Parallel ones come in any order.
func (mock *Searcher) Queries() []websearch.Query {
	mock.lock.Lock()
	defer mock.lock.Unlock()

	return slices.Clone(mock.queries)
}
