package postgres

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// maxRows bounds a summary. It is refused instead of cut off, because a sum
// over a part would look like the whole.
const maxRows = 50_000

// Every source gives the same columns.
const (
	sourceColumns = `requests, errors, upstream_errors, failovers, input_tokens, output_tokens, cache_read_tokens,
		cache_write_tokens, cache_write_1h_tokens, cost_micros, duration_ms, first_byte_ms`

	// fromPersonal reads usage_hourly or usage_daily.
	fromPersonal = `
		SELECT %s AS at, user_id, groups, client, '' AS session, model, upstream, ` + sourceColumns + `
		FROM %s `

	fromModels = `
		SELECT hour AS at, '' AS user_id, '{}'::text[] AS groups, client, '' AS session, model, upstream, ` + sourceColumns + `
		FROM usage_hourly_models `

	fromEvents = `
		SELECT started_at AS at, user_id, groups, client, session, model, upstream, 1 AS requests,
		       (status >= 400)::integer AS errors,
		       (status >= 400 AND starts_with(error, '` + upstreamError + `'))::integer AS upstream_errors,
		       (attempts > 1)::integer AS failovers, input_tokens, output_tokens, cache_read_tokens,
		       cache_write_tokens, cache_write_1h_tokens, cost_micros, duration_ms, first_byte_ms
		FROM usage_events `
)

// column returns the expression of a dimension.
func column(dimension store.Dimension) (string, bool) {
	switch dimension {
	case store.DimensionUser:
		return userColumn, true
	case store.DimensionGroup:
		return "unnest(CASE WHEN groups = '{}' THEN ARRAY[''] ELSE groups END)", true
	case store.DimensionModel:
		return "model", true
	case store.DimensionUpstream:
		return "upstream", true
	case store.DimensionClient:
		return clientColumn, true
	case store.DimensionSession:
		return "session", true
	case store.DimensionDay:
		return "to_char(at AT TIME ZONE 'UTC', 'YYYY-MM-DD')", true
	case store.DimensionHour:
		return `to_char(at AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24":00:00Z"')`, true
	default:
		return "", false
	}
}

// Summary implements store.Reader.
func (database *Database) Summary(ctx context.Context, filter store.SummaryFilter) ([]v1alpha1.UsageSummaryRow, humane.Error) {
	columns := make([]string, len(filter.GroupBy))

	for index, dimension := range filter.GroupBy {
		expression, known := column(dimension)
		if !known || slices.Contains(filter.GroupBy[:index], dimension) {
			return nil, invalid(fmt.Sprintf("Usage can't be grouped by %q.", dimension), "Use each of user, group, model, upstream, client, session and day at most once.")
		}

		columns[index] = fmt.Sprintf("%s AS dimension_%d", expression, index)
	}

	source, where, filterErr := sourceOf(filter)
	if filterErr != nil {
		return nil, filterErr
	}

	rows, queryErr := database.pool.Query(ctx, summarySQL(filter.GroupBy, columns, source), where.arguments...)
	if queryErr != nil {
		return nil, humane.Wrap(queryErr, "The usage could not be summed up.", advice)
	}

	summary, collectErr := pgx.CollectRows(rows, func(found pgx.CollectableRow) (v1alpha1.UsageSummaryRow, error) {
		return scanSummary(found, filter.GroupBy)
	})
	if collectErr != nil {
		return nil, humane.Wrap(collectErr, "The usage could not be summed up.", advice)
	}

	if len(summary) > maxRows {
		return nil, invalid(fmt.Sprintf("The summary has more than %d rows.", maxRows), "Choose a shorter time or fewer dimensions.")
	}

	return summary, nil
}

// summarySQL groups the source by the dimensions and adds the user's name.
func summarySQL(dimensions []store.Dimension, columns []string, source string) string {
	positions := make([]string, len(columns))
	names := make([]string, len(columns))

	for index := range columns {
		positions[index] = fmt.Sprint(index + 1)
		names[index] = fmt.Sprintf("dimension_%d", index)
	}

	userName, join, grouping := "''", "", ""
	if position := slices.Index(dimensions, store.DimensionUser); position >= 0 {
		userName = "coalesce(users.name, '')"
		join = fmt.Sprintf("LEFT JOIN users ON users.id = dimension_%d", position)
	}

	if len(columns) > 0 {
		grouping = "GROUP BY " + strings.Join(positions, ", ")
	}

	order := append([]string{"cost DESC"}, names...)
	if len(dimensions) > 0 && (dimensions[0] == store.DimensionDay || dimensions[0] == store.DimensionHour) {
		order = append([]string{names[0]}, order...)
	}

	return fmt.Sprintf(`
		SELECT %s requests, errors, upstream_errors, failovers, input, output, cache_read, cache_write, cache_write_1h, cost, duration, first_byte, %s
		FROM (
			SELECT %s sum(requests)::bigint AS requests, sum(errors)::bigint AS errors, sum(upstream_errors)::bigint AS upstream_errors,
			       sum(failovers)::bigint AS failovers, sum(input_tokens)::bigint AS input,
			       sum(output_tokens)::bigint AS output, sum(cache_read_tokens)::bigint AS cache_read,
			       sum(cache_write_tokens)::bigint AS cache_write, sum(cache_write_1h_tokens)::bigint AS cache_write_1h,
			       sum(cost_micros)::bigint AS cost, sum(duration_ms)::bigint AS duration, sum(first_byte_ms)::bigint AS first_byte
			FROM (%s) AS source
			%s
			HAVING sum(requests) <> 0
		) AS grouped
		%s
		ORDER BY %s
		LIMIT %d`,
		list(names), userName, list(columns), source, grouping, join, strings.Join(order, ", "), maxRows+1)
}

// list joins columns that come before others.
func list(columns []string) string {
	if len(columns) == 0 {
		return ""
	}

	return strings.Join(columns, ", ") + ","
}

func scanSummary(found pgx.CollectableRow, dimensions []store.Dimension) (v1alpha1.UsageSummaryRow, error) {
	var (
		summary  v1alpha1.UsageSummaryRow
		userName string
	)

	values := make([]string, len(dimensions))
	targets := make([]any, 0, len(dimensions)+13)

	for index := range values {
		targets = append(targets, &values[index])
	}

	targets = append(targets, &summary.Requests, &summary.Errors, &summary.UpstreamErrors, &summary.Failovers, &summary.Usage.Input, &summary.Usage.Output, &summary.Usage.CacheRead,
		&summary.Usage.CacheWrite, &summary.Usage.CacheWrite1h, &summary.CostMicros, &summary.DurationMillis, &summary.FirstByteMillis, &userName)

	scanErr := found.Scan(targets...)

	summary.Key = make(map[string]string, len(dimensions)+1)
	for index, dimension := range dimensions {
		summary.Key[string(dimension)] = values[index]
	}

	if userName != "" {
		summary.Key["userName"] = userName
	}

	return summary, scanErr
}

// sourceOf picks what answers a summary: the coarsest totals that keep apart
// everything the question asks about, and the events themselves only when no
// totals can answer. The totals are much smaller than the events, and stay
// when old events are gone.
func sourceOf(filter store.SummaryFilter) (string, *conditions, humane.Error) {
	hours := slices.Contains(filter.GroupBy, store.DimensionHour)

	switch {
	case slices.Contains(filter.GroupBy, store.DimensionSession), !whole(filter.From, time.Hour), !whole(filter.To, time.Hour), !filter.Filter.Only(hourColumns()):
		where, filterErr := eventConditions(filter.Scope)

		return fromEvents + where.sql(), where, filterErr
	case !personal(filter):
		return totalsOf(fromModels, rollupModels.time, filter.Scope)
	case !hours && whole(filter.From, rollupDaily.span) && whole(filter.To, rollupDaily.span):
		return totalsOf(fmt.Sprintf(fromPersonal, rollupDaily.time, rollupDaily.table), rollupDaily.time, filter.Scope)
	default:
		return totalsOf(fmt.Sprintf(fromPersonal, rollupHourly.time, rollupHourly.table), rollupHourly.time, filter.Scope)
	}
}

// personal reports whether a summary asks about single people or groups.
func personal(filter store.SummaryFilter) bool {
	if filter.User != "" || slices.Contains(filter.GroupBy, store.DimensionUser) || slices.Contains(filter.GroupBy, store.DimensionGroup) {
		return true
	}

	return slices.Contains(filter.Filter.Uses(), "user") || slices.Contains(filter.Filter.Uses(), "groups")
}

// whole reports whether a time is on the boundary of a span, in UTC.
func whole(at time.Time, span time.Duration) bool {
	return at.UTC().Truncate(span).Equal(at)
}

func totalsOf(source, moment string, scope store.Scope) (string, *conditions, humane.Error) {
	where := &conditions{}

	if scope.User != "" {
		where.add("user_id = %s", scope.User)
	}

	where.addRange(moment, scope)

	filterErr := where.addFilter(scope.Filter, hourColumns())

	return source + where.sql(), where, filterErr
}
