package dashboard

import (
	"fmt"
	"regexp"
)

// metricName finds the gateway's metrics in a query.
var metricName = regexp.MustCompile(`aigw_[a-z_]+`)

// The filters of the board's variables. Not every metric has every label.
const (
	byRoute  = `model=~"$model", upstream=~"$upstream"`
	byClient = byRoute + `, client=~"$client"`
	window   = `[$__rate_interval]`
	span     = `[$__range]`
)

// The names of results that are one value of a label.
const (
	nameModel    = "{{model}}"
	nameUpstream = "{{upstream}}"
)

// Gateway returns the dashboard of the gateway.
func Gateway() Board {
	return Board{
		ID:          "aigw-gateway",
		Title:       "AI gateway",
		Description: "Traffic, latency, tokens, spend and the health of the providers behind the gateway.",
		Rows: []Row{
			{Title: "Now", Panels: now()},
			{Title: "Traffic", Panels: traffic()},
			{Title: "Latency", Panels: latency()},
			{Title: "Tokens and spend", Panels: spend()},
			{Title: "Providers and failover", Panels: providers()},
			{Title: "Refusals", Panels: refusals()},
			{Title: "Workers and budgets", Collapsed: true, Panels: workers()},
			{Title: "Logs and traces", Panels: evidence()},
		},
	}
}

func now() []Panel {
	return []Panel{
		{Title: "Requests", Kind: KindStat, Unit: UnitRate, Width: 3, Description: "Finished requests a second, over the last five minutes.",
			Queries: []Query{{Ask: `sum(rate(aigw_requests_total{` + byClient + `}[5m]))`}}},
		{Title: "Answered", Kind: KindStat, Unit: UnitShare, Width: 3, Falling: true, Bad: 0.99, Worse: 0.95,
			Description: "Share of requests that got an answer from a provider without an error status.",
			Queries:     []Query{{Ask: `sum(rate(aigw_requests_total{` + byClient + `, status=~"2.."}[5m])) / sum(rate(aigw_requests_total{` + byClient + `}[5m]))`}}},
		{Title: "First byte, p95", Kind: KindStat, Unit: UnitSeconds, Width: 3, Bad: 10, Worse: 30,
			Description: "Time until a provider starts to answer. 95 of 100 requests are faster.",
			Queries:     []Query{{Ask: quantile(0.95, "aigw_first_byte_seconds", byRoute, "")}}},
		{Title: "Gateway adds, p95", Kind: KindStat, Unit: UnitSeconds, Width: 3, Bad: 0.015, Worse: 0.05,
			Description: "Time the gateway spends before it calls a provider: sign-in, access, budgets and routing.",
			Queries:     []Query{{Ask: quantile(0.95, "aigw_request_overhead_seconds", "", "")}}},
		{Title: "In flight", Kind: KindStat, Unit: UnitCount, Width: 3, Description: "Requests open right now, on all replicas together.",
			Queries: []Query{{Ask: `sum(aigw_open_requests)`}}},
		{Title: "Spend", Kind: KindStat, Unit: UnitDollars, Width: 3, Description: "Spend in the time range of the board.",
			Queries: []Query{{Ask: `sum(increase(aigw_cost_micros_total{` + byClient + `}` + span + `)) / 1e6`}}},
		{Title: "Tokens", Kind: KindStat, Unit: UnitTokens, Width: 3, Description: "Tokens in the time range of the board: read, written and cached.",
			Queries: []Query{{Ask: `sum(increase(aigw_tokens_total{` + byClient + `}` + span + `))`}}},
		{Title: "Failovers", Kind: KindStat, Unit: UnitCount, Width: 3, Bad: 1, Worse: 50,
			Description: "Requests that moved to another provider in the time range. The person behind them noticed nothing.",
			Queries:     []Query{{Ask: `sum(increase(aigw_failovers_total` + span + `)) or vector(0)`}}},
	}
}

func traffic() []Panel {
	return []Panel{
		{Title: "Requests by model", Kind: KindSeries, Unit: UnitRate, Stacked: true, Width: 12,
			Queries: []Query{{Ask: `sum by (model) (rate(aigw_requests_total{` + byClient + `}` + window + `))`, Name: nameModel}}},
		{Title: "Requests by program", Kind: KindSeries, Unit: UnitRate, Stacked: true, Width: 6,
			Description: "`other` is every program the gateway has no name for, such as scripts and SDKs.",
			Queries:     []Query{{Ask: `sum by (client) (rate(aigw_requests_total{` + byClient + `}` + window + `))`, Name: "{{client}}"}}},
		{Title: "Requests by provider", Kind: KindSeries, Unit: UnitRate, Stacked: true, Width: 6,
			Queries: []Query{{Ask: `sum by (upstream) (rate(aigw_requests_total{` + byClient + `}` + window + `))`, Name: nameUpstream}}},
		{Title: "Answers by status", Kind: KindSeries, Unit: UnitRate, Stacked: true, Width: 12,
			Description: "The status the client got. A request that failed over and then succeeded counts as 200.",
			Queries:     []Query{{Ask: `sum by (status) (rate(aigw_requests_total{` + byClient + `}` + window + `))`, Name: "{{status}}"}}},
		{Title: "Busiest models", Kind: KindBars, Unit: UnitCount, Width: 6, Description: "Requests in the time range of the board.",
			Queries: []Query{{Ask: `topk(10, sum by (model) (increase(aigw_requests_total{` + byClient + `}` + span + `)))`, Name: nameModel}}},
		{Title: "In flight by replica", Kind: KindSeries, Unit: UnitCount, Width: 6, Description: "Uneven lines mean the load balancer doesn't spread the requests.",
			Queries: []Query{{Ask: `sum by (instance) (aigw_open_requests)`, Name: "{{instance}}"}}},
	}
}

func latency() []Panel {
	return []Panel{
		{Title: "First byte by model, p95", Kind: KindSeries, Unit: UnitSeconds, Width: 8,
			Description: "Time until the provider starts to answer. With thinking models this includes the thinking.",
			Queries:     []Query{{Ask: quantile(0.95, "aigw_first_byte_seconds", byRoute, "model"), Name: nameModel}}},
		{Title: "First byte by provider, p50 and p95", Kind: KindSeries, Unit: UnitSeconds, Width: 8,
			Queries: []Query{
				{Ask: quantile(0.5, "aigw_first_byte_seconds", byRoute, "upstream"), Name: "{{upstream}} p50"},
				{Ask: quantile(0.95, "aigw_first_byte_seconds", byRoute, "upstream"), Name: "{{upstream}} p95"},
			}},
		{Title: "Whole answer by model, p95", Kind: KindSeries, Unit: UnitSeconds, Width: 8, Description: "Time until the last byte of an answer.",
			Queries: []Query{{Ask: quantile(0.95, "aigw_request_duration_seconds", byRoute, "model"), Name: nameModel}}},
		{Title: "Writing speed by model", Kind: KindSeries, Unit: UnitTokens, Width: 12,
			Description: "Output tokens a second while the model writes: the output of all requests, divided by the time between their first and their last byte.",
			Queries: []Query{{Name: nameModel, Ask: `sum by (model) (rate(aigw_tokens_total{` + byRoute + `, kind="output"}` + window + `)) / (sum by (model) (rate(aigw_request_duration_seconds_sum{` + byRoute + `}` + window +
				`)) - sum by (model) (rate(aigw_first_byte_seconds_sum{` + byRoute + `}` + window + `)))`}}},
		{Title: "What the gateway adds", Kind: KindSeries, Unit: UnitSeconds, Width: 12,
			Description: "Time before the first call to a provider. This is the price of the gateway in latency.",
			Queries: []Query{
				{Ask: quantile(0.5, "aigw_request_overhead_seconds", "", ""), Name: "p50"},
				{Ask: quantile(0.95, "aigw_request_overhead_seconds", "", ""), Name: "p95"},
				{Ask: quantile(0.99, "aigw_request_overhead_seconds", "", ""), Name: "p99"},
			}},
	}
}

func spend() []Panel {
	return []Panel{
		{Title: "Spend by model", Kind: KindSeries, Unit: UnitDollars, Stacked: true, Width: 8, Description: "US dollars an hour at the current pace.",
			Queries: []Query{{Ask: `sum by (model) (rate(aigw_cost_micros_total{` + byClient + `}` + window + `)) * 3600 / 1e6`, Name: nameModel}}},
		{Title: "Spend by program", Kind: KindSeries, Unit: UnitDollars, Stacked: true, Width: 8, Description: "US dollars an hour at the current pace.",
			Queries: []Query{{Ask: `sum by (client) (rate(aigw_cost_micros_total{` + byClient + `}` + window + `)) * 3600 / 1e6`, Name: "{{client}}"}}},
		{Title: "Spend by provider and model", Kind: KindBars, Unit: UnitDollars, Width: 8, Description: "US dollars in the time range of the board.",
			Queries: []Query{{Ask: `topk(12, sum by (upstream, model) (increase(aigw_cost_micros_total{` + byClient + `}` + span + `)) / 1e6)`, Name: "{{upstream}} · {{model}}"}}},
		{Title: "Tokens by kind", Kind: KindSeries, Unit: UnitTokens, Stacked: true, Width: 8, Description: "Tokens a second.",
			Queries: []Query{{Ask: `sum by (kind) (rate(aigw_tokens_total{` + byClient + `}` + window + `))`, Name: "{{kind}}"}}},
		{Title: "Input from the cache", Kind: KindSeries, Unit: UnitShare, Width: 8,
			Description: "Share of the input that the provider had cached. Cached input costs about a tenth, so a falling line means rising cost.",
			Queries: []Query{{Name: nameModel, Ask: `sum by (model) (rate(aigw_tokens_total{` + byClient + `, kind="cache_read"}` + window + `)) / sum by (model) (rate(aigw_tokens_total{` + byClient +
				`, kind=~"input|cache_read|cache_write"}` + window + `))`}}},
		{Title: "Price of a request by model", Kind: KindBars, Unit: UnitDollars, Width: 8, Description: "Average spend for one request in the time range of the board.",
			Queries: []Query{{Name: nameModel, Ask: `sum by (model) (increase(aigw_cost_micros_total{` + byClient + `}` + span + `)) / 1e6 / sum by (model) (increase(aigw_requests_total{` + byClient + `}` + span + `))`}}},
	}
}

func providers() []Panel {
	return []Panel{
		{Title: "Failed calls by provider and kind", Kind: KindSeries, Unit: UnitRate, Stacked: true, Width: 8,
			Description: "Calls to providers that failed. One request can have several, and most of them end in a failover and not in an error for the person.",
			Queries:     []Query{{Ask: `sum by (upstream, kind) (rate(aigw_upstream_errors_total{upstream=~"$upstream"}` + window + `))`, Name: "{{upstream}} · {{kind}}"}}},
		{Title: "Failovers", Kind: KindBars, Unit: UnitCount, Width: 8, Description: "Requests that moved from one provider to the next in the time range, with the reason.",
			Queries: []Query{{Ask: `sum by (from, to, reason) (increase(aigw_failovers_total` + span + `))`, Name: "{{from}} → {{to}} · {{reason}}"}}},
		{Title: "Quota in use", Kind: KindSeries, Unit: UnitShare, Width: 8, Bad: 0.8, Worse: 0.95,
			Description: "Share of a provider's quota used in the last minute. The gateway moves new sessions to the next provider before the line reaches the top.",
			Queries:     []Query{{Ask: `max by (upstream, model) (aigw_quota_used_ratio{` + byRoute + `})`, Name: "{{upstream}} · {{model}}"}}},
		{Title: "Share of calls that failed, by provider", Kind: KindSeries, Unit: UnitShare, Width: 8, Bad: 0.01, Worse: 0.05,
			Queries: []Query{{Name: nameUpstream, Ask: `sum by (upstream) (rate(aigw_upstream_errors_total{upstream=~"$upstream"}` + window + `)) / (sum by (upstream) (rate(aigw_upstream_errors_total{upstream=~"$upstream"}` + window +
				`)) + sum by (upstream) (rate(aigw_requests_total{upstream=~"$upstream"}` + window + `)))`}}},
		{Title: "Proof that nothing is stored", Kind: KindBars, Unit: UnitCount, Width: 8, Falling: true, Bad: 1, Worse: 0.5,
			Description: "1 while a provider is proven to keep no prompts. At 0 the gateway stops sending it requests that need this.",
			Queries:     []Query{{Ask: `max by (upstream) (aigw_proof_valid{upstream=~"$upstream"})`, Name: nameUpstream}}},
		{Title: "Encrypted reasoning a provider refused", Kind: KindSeries, Unit: UnitRate, Width: 8, Bad: 0.001, Worse: 0.01,
			Description: "Should stay empty. A line here means a provider rejected content the gateway had checked, which breaks the session it belongs to.",
			Queries:     []Query{{Ask: `sum by (upstream) (rate(aigw_encrypted_content_rejected_total{upstream=~"$upstream"}` + window + `))`, Name: nameUpstream}}},
	}
}

func refusals() []Panel {
	return []Panel{
		{Title: "Refused by reason", Kind: KindSeries, Unit: UnitRate, Stacked: true, Width: 8,
			Description: "Requests the gateway answered itself. `budget` is a used-up budget, `access` a model or rule that doesn't allow it, `sign_in` a missing or expired token, `limit` a full provider.",
			Queries:     []Query{{Ask: `sum by (reason) (rate(aigw_requests_refused_total` + window + `))`, Name: "{{reason}}"}}},
		{Title: "Refused in the time range", Kind: KindBars, Unit: UnitCount, Width: 8,
			Queries: []Query{{Ask: `sum by (reason, status) (increase(aigw_requests_refused_total` + span + `))`, Name: "{{reason}} · {{status}}"}}},
		{Title: "Decided without the shared state", Kind: KindSeries, Unit: UnitRate, Width: 4, Bad: 0.001, Worse: 1,
			Description: "Requests the gateway let through while Redis was unreachable. Budgets are then checked late.",
			Queries:     []Query{{Ask: `sum(rate(aigw_requests_degraded_total` + window + `))`, Name: "requests"}}},
		{Title: "Policies that failed", Kind: KindSeries, Unit: UnitRate, Width: 4, Bad: 0.001, Worse: 0.1,
			Description: "Policies that could not be evaluated. Those requests are refused.",
			Queries:     []Query{{Ask: `sum(rate(aigw_policy_errors_total` + window + `))`, Name: "errors"}}},
	}
}

func workers() []Panel {
	return []Panel{
		{Title: "Usage events that wait", Kind: KindSeries, Unit: UnitCount, Width: 6, Bad: 1000, Worse: 10000,
			Description: "Finished requests the workers have not written to the database yet.",
			Queries:     []Query{{Ask: `max(aigw_events_pending)`, Name: "events"}}},
		{Title: "Age of the oldest event", Kind: KindSeries, Unit: UnitSeconds, Width: 6, Bad: 60, Worse: 300,
			Description: "How far the usage pages are behind.",
			Queries:     []Query{{Ask: `max(aigw_events_oldest_seconds)`, Name: "age"}}},
		{Title: "Spend of everyone", Kind: KindSeries, Unit: UnitDollars, Width: 6, Description: "Spend in the running day, week and month, as the budgets count it.",
			Queries: []Query{{Ask: `max by (window) (aigw_spend_micros) / 1e6`, Name: "{{window}}"}}},
		{Title: "Alerts and documents", Kind: KindBars, Unit: UnitCount, Width: 6, Bad: 1, Worse: 1,
			Description: "1 while a spend alert is on, or while the limits or policies can't be read and an older version is in use.",
			Queries: []Query{
				{Ask: `max by (window, level) (aigw_spend_alert)`, Name: "spend {{window}} · {{level}}"},
				{Ask: `max by (document) (aigw_document_invalid)`, Name: "{{document}} can't be read"},
			}},
	}
}

func evidence() []Panel {
	return []Panel{
		{Title: "Warnings and errors", Kind: KindLogs, Width: 12, Height: 10,
			Description: "The gateway's own log. It holds who asked for which model and what happened, and never a prompt or an answer.",
			Queries:     []Query{{Ask: `{service_name=~"aigw.*"} | detected_level=~"warn|error"`}}},
		{Title: "Slowest requests", Kind: KindTraces, Width: 12, Height: 10,
			Description: "Open one to see where its time went: the checks of the gateway, each call to a provider, and the failovers between them.",
			Queries:     []Query{{Ask: `{resource.service.name=~"aigw.*" && name=~"POST .*"} | select(span.aigw.model, span.aigw.upstream, span.http.response.status_code)`}}},
		{Title: "Every request", Kind: KindLogs, Width: 24, Height: 10,
			Description: "One line for each request. Filter by a request ID from an error message to find what happened to it.",
			Queries:     []Query{{Ask: `{service_name=~"aigw.*"} |= "request"`}}},
	}
}

// quantile asks for a percentile of a histogram, for each value of by.
func quantile(share float64, histogram, filter, by string) string {
	group := "le"
	if by != "" {
		group += ", " + by
	}

	return fmt.Sprintf(`histogram_quantile(%g, sum by (%s) (rate(%s_bucket{%s}%s)))`, share, group, histogram, filter, window)
}
