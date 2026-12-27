// Package filter reads the filters people type into the search, such as
// `model contains "opus" && cost > 1 && error`. The language is filt-rs,
// parsed by github.com/spechtlabs/filtrs-go. This package doesn't match
// anything itself: it turns the parsed filter into a condition for Postgres,
// with every value as a parameter.
//
//	filter.go      Parse, and the properties a filter can name
//	compile.go     walks the tree
//	compare.go     comparisons, text search and lists
//	values.go      literals, functions and arithmetic
package filter

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	filtrs "github.com/spechtlabs/filtrs-go"
)

// maxLength bounds a filter. Nobody types more.
const maxLength = 2000

// Kind is the type of a value in a filter.
type Kind string

// The kinds.
const (
	// KindBool is true or false.
	KindBool Kind = "bool"

	// KindNumber is a number.
	KindNumber Kind = "number"

	// KindText is a string. Comparisons ignore case unless the operator
	// ends in `_cs`.
	KindText Kind = "text"

	// KindTime is a moment.
	KindTime Kind = "time"

	// KindDuration is a length of time, such as `90s`. In SQL it is a
	// number of milliseconds.
	KindDuration Kind = "duration"

	// KindList is a list of strings.
	KindList Kind = "list"

	// kindNull is the literal `null`.
	kindNull Kind = "null"

	// kindTuple is a list written in the filter, such as `["a", "b"]`.
	kindTuple Kind = "tuple"
)

// Property is something a filter can name.
type Property struct {
	// Name is what people type.
	Name string `json:"name"`

	// Kind is its type.
	Kind Kind `json:"kind"`

	// Description is one line for the completion in the web UI.
	Description string `json:"description"`

	// Example is a filter that uses it.
	Example string `json:"example"`
}

// entry is a property with where it is in the tables. The SQL here is the
// only SQL that names columns, and none of it comes from what people type.
type entry struct {
	Property

	// request is the expression in a query over requests, with `{}` where
	// the alias of the events goes.
	request string

	// session is the expression in the list of sessions.
	session string

	// hourly is set if the hourly totals keep the property apart.
	hourly bool

	// exact is set for an ID. `==` compares it as it is written, case
	// included, because only then Postgres can look it up in an index.
	exact bool

	// uuid and moment are set for the ID of a request: the column with the
	// UUID, and the column with the time the UUID starts with.
	uuid, moment string
}

// catalog is everything a filter can name, in the order the web UI offers
// it. The names with `session.` are totals of a conversation and only work
// in the list of sessions.
func catalog() []entry {
	return []entry{
		{Name: "model", Kind: KindText, Description: "The model that answered", Example: `model contains "opus"`, request: "{}model", hourly: true},
		{Name: "requested_model", Kind: KindText, Description: "The name the client sent, such as an alias", Example: `requested_model == "sonnet"`, request: "{}requested_model"},
		{Name: "upstream", Kind: KindText, Description: "The provider that ran it", Example: `upstream == "bedrock"`, request: "{}upstream", hourly: true},
		{Name: "client", Kind: KindText, Description: "The program that sent it", Example: `client in ["codex", "claude-code"]`, request: "{}client", session: "session.client", hourly: true},
		{Name: "client_version", Kind: KindText, Description: "The version of that program", Example: `client_version startswith "2.1"`, request: "{}client_version"},
		{Name: "user", Kind: KindText, Description: "The ID of the person", Example: `user == "entra:1f0c"`, request: "{}user_id", session: "session.user_id", hourly: true, exact: true},
		{Name: "user_name", Kind: KindText, Description: "The sign-in name of the person", Example: `user_name contains "eva"`, request: "{}user_name", session: "session.user_name"},
		{Name: "groups", Kind: KindList, Description: "The groups of the person", Example: `"engineering" in groups`, request: "{}groups", hourly: true},
		{Name: "session", Kind: KindText, Description: "The ID of the conversation", Example: `session startswith "0199"`, request: "{}session", session: "session.id", exact: true},
		{Name: "request", Kind: KindText, Description: "The ID of the request", Example: `request == "019b76da-a800-79dd-84e4-61268c8034f5"`, request: "{}request_id::text", exact: true, uuid: "{}request_id", moment: "{}started_at"},
		{Name: "endpoint", Kind: KindText, Description: "The path the program called, such as /v1/messages", Example: `endpoint == "/v1/responses"`, request: "{}endpoint"},
		{Name: "status", Kind: KindNumber, Description: "The HTTP status of the answer", Example: `status == 429`, request: "{}status"},
		{Name: "error", Kind: KindBool, Description: "Whether the request failed", Example: `error && upstream == "foundry"`, request: "({}status >= 400)"},
		{Name: "error_code", Kind: KindText, Description: "The short code of a failure", Example: `error_code == "upstream_timeout"`, request: "{}error"},
		{Name: "side", Kind: KindText, Description: "Whose failure it was: provider, gateway, rule or request", Example: `side == "provider"`, request: "{}side"},
		{Name: "attempts", Kind: KindNumber, Description: "How many calls to providers it took", Example: `attempts > 1`, request: "{}attempts"},
		{Name: "tried", Kind: KindList, Description: "The providers that were called", Example: `"bedrock" in tried`, request: "{}tried_upstreams"},
		{Name: "tags", Kind: KindList, Description: "The tags the program put on the request", Example: `"ci" in tags`, request: "{}tags"},
		{Name: "cost", Kind: KindNumber, Description: "The cost of the request in US dollars", Example: `cost > 0.5`, request: "({}cost_micros / 1000000.0)"},
		{Name: "duration", Kind: KindDuration, Description: "How long the request took", Example: `duration > 2m`, request: "{}duration_ms"},
		{Name: "first_byte", Kind: KindDuration, Description: "How long the provider took to start answering", Example: `first_byte > 10s`, request: "{}first_byte_ms"},
		{Name: "started", Kind: KindTime, Description: "When the request started", Example: `started > ago(1h)`, request: "{}started_at"},
		{Name: "input", Kind: KindNumber, Description: "Input tokens that were not read from the cache", Example: `input > 100000`, request: "{}input_tokens"},
		{Name: "output", Kind: KindNumber, Description: "Output tokens", Example: `output > 8000`, request: "{}output_tokens"},
		{Name: "cache_read", Kind: KindNumber, Description: "Input tokens read from the cache", Example: `cache_read == 0`, request: "{}cache_read_tokens"},
		{Name: "cache_write", Kind: KindNumber, Description: "Input tokens written to the cache", Example: `cache_write > 50000`, request: "({}cache_write_tokens + {}cache_write_1h_tokens)"},
		{Name: "searches", Kind: KindNumber, Description: "Web searches of the request", Example: `searches > 0`, request: "{}web_searches"},
		{Name: "session.cost", Kind: KindNumber, Description: "The cost of the whole conversation", Example: `session.cost > 5`, session: "(session.cost_micros / 1000000.0)"},
		{Name: "session.duration", Kind: KindDuration, Description: "From its first to its last request", Example: `session.duration > 1h`, session: "(extract(epoch FROM session.ended_at - session.started_at) * 1000)"},
		{Name: "session.requests", Kind: KindNumber, Description: "The requests of the conversation", Example: `session.requests > 100`, session: "session.requests"},
		{Name: "session.errors", Kind: KindNumber, Description: "Its failed requests", Example: `session.errors > 0`, session: "session.errors"},
		{Name: "session.started", Kind: KindTime, Description: "When the conversation started", Example: `session.started > ago(24h)`, session: "session.started_at"},
	}
}

// Properties returns everything a filter can name.
func Properties() []Property {
	entries := catalog()
	properties := make([]Property, 0, len(entries))

	for _, known := range entries {
		properties = append(properties, known.Property)
	}

	return properties
}

// RequestColumns are the properties that one request answers. The alias is
// the name of the events in the query with its dot, or empty.
func RequestColumns(alias string) Columns {
	columns := Columns{}

	for _, known := range catalog() {
		if known.request != "" {
			columns[known.Name] = Column{
				SQL: strings.ReplaceAll(known.request, "{}", alias), Kind: known.Kind, Exact: known.exact,
				UUID: strings.ReplaceAll(known.uuid, "{}", alias), Moment: strings.ReplaceAll(known.moment, "{}", alias),
			}
		}
	}

	return columns
}

// SessionColumns are the properties the list of sessions answers without
// looking at requests: the totals of a session, and what all its requests
// share. The sessions are called `session` in the query.
func SessionColumns() Columns {
	columns := Columns{}

	for _, known := range catalog() {
		if known.session != "" {
			columns[known.Name] = Column{SQL: known.session, Kind: known.Kind, Exact: known.exact}
		}
	}

	return columns
}

// HourlyColumns are the properties the hourly totals keep apart.
func HourlyColumns() Columns {
	columns := Columns{}

	for _, known := range catalog() {
		if known.hourly {
			columns[known.Name] = Column{SQL: strings.ReplaceAll(known.request, "{}", ""), Kind: known.Kind, Exact: known.exact}
		}
	}

	return columns
}

// Filter is a parsed filter. The zero value matches everything.
type Filter struct {
	text string
	root filtrs.Node
	uses []string
}

// Parse reads a filter. The error is for the person who typed it, and for a
// mistake in the syntax it is the text of filt-rs itself, which names the
// column.
func Parse(text string) (Filter, humane.Error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Filter{}, nil
	}

	if len(text) > maxLength {
		return Filter{}, humane.New("The filter is too long.", fmt.Sprintf("Use at most %d characters.", maxLength))
	}

	parsed, parseErr := filtrs.Parse(text)
	if parseErr != nil {
		return Filter{}, syntaxError(parseErr)
	}

	root, treeErr := parsed.Tree()
	if treeErr != nil {
		return Filter{}, humane.Wrap(treeErr, "The filter could not be read.", "Try again. If it keeps failing, report the filter you typed.")
	}

	filter := Filter{text: text, root: root, uses: parsed.Properties()}

	// A filter that can't become a condition fails here, before it reaches
	// the database.
	if _, _, checkErr := filter.SQL(allColumns(), nil); checkErr != nil {
		return Filter{}, checkErr
	}

	return filter, nil
}

// syntaxError splits the message of filt-rs into what is wrong and how to
// fix it.
func syntaxError(parseErr error) humane.Error {
	var typed *filtrs.Error
	if !errors.As(parseErr, &typed) {
		return humane.Wrap(parseErr, "The filter could not be read.", "Try again. If it keeps failing, report the filter you typed.")
	}

	problem, rest, _ := strings.Cut(typed.Message, "\n")
	problem = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(strings.TrimPrefix(problem, "Oops! ")), "(User error)"))

	advice := make([]string, 0, 2)

	for line := range strings.SplitSeq(rest, "\n") {
		hint, isHint := strings.CutPrefix(strings.TrimSpace(line), "- ")

		// filt-rs writes for Rust programmers here.
		if isHint && strings.Contains(hint, "Filter::") {
			hint = "Use `now()`, `ago(1h)`, `datetime(\"2026-12-01\")` or `trim(text)`."
		}

		if isHint {
			advice = append(advice, hint)
		}
	}

	if len(advice) == 0 {
		advice = append(advice, "Write a filter such as `"+example+"`.")
	}

	return humane.New(problem, advice...)
}

// example is in every piece of advice about filters.
const example = `model contains "opus" && cost > 1`

// Empty reports whether the filter matches everything.
func (filter Filter) Empty() bool {
	return filter.root == nil
}

// String returns the filter as typed.
func (filter Filter) String() string {
	return filter.text
}

// Uses returns the properties the filter names.
func (filter Filter) Uses() []string {
	return slices.Clone(filter.uses)
}

// Only reports whether these columns answer the whole filter.
func (filter Filter) Only(columns Columns) bool {
	return !slices.ContainsFunc(filter.uses, func(name string) bool {
		_, known := columns[name]

		return !known
	})
}

// UsesSessions reports whether the filter names a total of a conversation.
func (filter Filter) UsesSessions() bool {
	return slices.ContainsFunc(filter.uses, func(name string) bool { return strings.HasPrefix(name, sessionPrefix) })
}

// sessionPrefix starts the names that are totals of a conversation.
const sessionPrefix = "session."

// Column is how a property reads in one query.
type Column struct {
	// SQL is a constant expression of the query. It is never built from
	// what people type.
	SQL string

	// Kind is the type of the expression.
	Kind Kind

	// Exact is set for an ID. `==` compares it as it is written, case
	// included, so that Postgres can use an index.
	Exact bool

	// UUID is the column of a request's ID, which is a UUID that starts
	// with its time. Moment is the column with that time. With both, `==`
	// looks into the one partition the request is in.
	UUID, Moment string
}

// Columns maps the properties a query can answer to its expressions.
type Columns map[string]Column

// allColumns has every property with its kind, for the check in Parse. Its
// SQL is never run.
func allColumns() Columns {
	all := Columns{}
	for _, property := range Properties() {
		all[property.Name] = Column{SQL: "x", Kind: property.Kind}
	}

	return all
}
