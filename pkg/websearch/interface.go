// Package websearch searches the web for models whose provider can't.
//
//	interface.go  the Searcher and what it speaks
//	agentcore/    the web search tool of AWS Bedrock AgentCore
//	mock/         the local fake search service
//	mocks/        the hand-written mock for tests
//	intercept/    serves Anthropic's web search tool with a Searcher
//
// Queries and results are content. They never appear in an error, a log or
// a span.
package websearch

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Query is one search.
type Query struct {
	// Text is what to search for.
	Text string

	// MaxResults bounds the results. Zero leaves it to the service.
	MaxResults int
}

// Result is one page that was found.
type Result struct {
	// URL is the address of the page.
	URL string

	// Title is the title of the page. It can be empty.
	Title string

	// Text is the part of the page that fits the query.
	Text string

	// Published is the date of the page as the service wrote it. It can be
	// empty.
	Published string
}

// Searcher searches the web. It is safe for concurrent use.
type Searcher interface {
	// Search returns the results, the best one first. Finding nothing is not
	// an error.
	Search(ctx context.Context, query Query) ([]Result, humane.Error)
}
