package store

import (
	"time"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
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
	// Text is part of the name or the ID.
	Text string

	// Page is the token of the page.
	Page string

	// Now is the end of the days EstimatedRequests counts.
	Now time.Time
}
