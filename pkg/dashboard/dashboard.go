// Package dashboard describes the gateway's dashboard once, as rows of
// panels with queries, and writes it for the tools that show it. Grafana
// is the first of them.
//
// The description lives next to the metrics on purpose: a metric that is
// renamed breaks a test here, and not a panel in production.
package dashboard

import "slices"

// Kind is how a panel shows its numbers.
type Kind string

// The kinds of panels.
const (
	// KindStat is one number.
	KindStat Kind = "stat"

	// KindSeries is lines over time.
	KindSeries Kind = "series"

	// KindBars is one bar for each result, for rankings.
	KindBars Kind = "bars"

	// KindLogs is a list of log lines.
	KindLogs Kind = "logs"

	// KindTraces is a list of traces.
	KindTraces Kind = "traces"

	// KindText is an explanation in Markdown.
	KindText Kind = "text"
)

// The units of panels.
const (
	UnitRate    = "reqps"
	UnitShare   = "percentunit"
	UnitDollars = "currencyUSD"
	UnitSeconds = "s"
	UnitCount   = "short"
	UnitTokens  = "locale"
)

// Board is a dashboard.
type Board struct {
	// ID identifies the board where it is installed.
	ID string

	// Title is its name.
	Title string

	// Description says what it is for.
	Description string

	// Rows are its sections from top to bottom.
	Rows []Row
}

// Row is a section of a board.
type Row struct {
	// Title names the section.
	Title string

	// Collapsed hides the panels until someone opens the section.
	Collapsed bool

	// Panels are laid out from left to right and wrap at 24 columns.
	Panels []Panel
}

// Panel is one chart.
type Panel struct {
	// Title says what the panel shows.
	Title string

	// Description says how to read it. It is the tooltip of the title.
	Description string

	// Kind is the form.
	Kind Kind

	// Unit is one of the Unit constants.
	Unit string

	// Width is the number of columns out of 24, and Height the number of
	// rows. 0 uses the usual size of the kind.
	Width, Height int

	// Queries are what the panel asks. A logs panel asks in LogQL, a traces
	// panel in TraceQL, every other one in PromQL.
	Queries []Query

	// Stacked draws the series on top of each other.
	Stacked bool

	// Bad and Worse color a number from these values on. 0 leaves it out.
	// With Falling, small numbers are the bad ones.
	Bad, Worse float64

	// Falling says that less is worse, as for a success rate.
	Falling bool

	// Text is the content of a text panel.
	Text string
}

// Query is one question of a panel.
type Query struct {
	// Ask is the query.
	Ask string

	// Name labels the result. `{{model}}` stands for the value of a label.
	Name string
}

// Metrics lists the metric names the board's queries read, for a test that
// compares them with what the gateway exports.
func (board Board) Metrics() []string {
	var names []string

	for _, row := range board.Rows {
		for _, panel := range row.Panels {
			names = append(names, panel.metrics()...)
		}
	}

	slices.Sort(names)

	return slices.Compact(names)
}

// metrics lists the metric names in the queries of a panel.
func (panel Panel) metrics() []string {
	if panel.Kind == KindLogs || panel.Kind == KindTraces || panel.Kind == KindText {
		return nil
	}

	var names []string

	for _, query := range panel.Queries {
		names = append(names, metricName.FindAllString(query.Ask, -1)...)
	}

	return names
}
