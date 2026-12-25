// Package route finds the upstreams that can run a model.
package route

import (
	"slices"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/match"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// The shares of a quota that may be used where the configuration sets none.
const (
	defaultNewUntil     = 80
	defaultRunningUntil = 95
)

// Target is a model at an upstream.
type Target struct {
	// Upstream is the configured name of the upstream.
	Upstream string

	// ModelID is the string the provider receives.
	ModelID string

	// Endpoint is `runtime` or `mantle` on Bedrock.
	Endpoint string

	// Formats are the API formats the model has here, the best first.
	Formats []protocol.Format

	// Price is what the upstream charges for the model.
	Price cost.Price

	// Origin goes into sealed content from here.
	Origin envelope.Origin

	// MaxOutput is the most the model can write. 0 means unknown.
	MaxOutput int64

	// ContextWindow is the most input and output together. 0 means unknown.
	ContextWindow int64

	// WebSearch is set when the provider runs Anthropic's web search.
	WebSearch bool

	// Abilities are what the model can do, for the model lists. The
	// request path doesn't read them.
	Abilities known.Abilities

	// BetasInBody is set when the upstream reads Anthropic's betas from the
	// field `anthropic_beta` of the body instead of from the header.
	BetasInBody bool

	// Resold is set when somebody else than the model's vendor runs it, with
	// rules of its own. What it refuses, another provider may take.
	Resold bool

	// LimitsMetadata is set when the upstream takes the metadata of a
	// request for its own, which allows few characters.
	LimitsMetadata bool

	// NoAdvisor is set when the upstream doesn't have Anthropic's advisor
	// tool.
	NoAdvisor bool

	// NoFallback is set when the upstream doesn't ask the next model of a
	// request's `fallbacks` after a refusal. Only Anthropic's own API does.
	NoFallback bool

	// NoAutoCache is set when the upstream refuses the field that asks it
	// to place the cache markers itself.
	NoAutoCache bool

	// MissingTools start the types of Anthropic's server tools that the
	// upstream doesn't run, besides the advisor and the web search.
	MissingTools []string

	// BasicSearch is set when the upstream runs only the first version of
	// Anthropic's web search.
	BasicSearch bool

	// GPT is set for OpenAI's closed models. They have rules of their own at
	// every provider: they know Codex's collaboration tools and refuse any
	// other definition of them, and the newer ones do less in Chat
	// Completions than in Responses.
	GPT bool

	// CachePoints is set when requests in the Messages format that set no
	// cache markers get them here.
	CachePoints bool

	// NoReasoning is set when the model refuses a reasoning effort here.
	NoReasoning bool

	// Quota is nil when the upstream isn't routed by quota.
	Quota *Quota

	// NoFailover sends errors straight to the client.
	NoFailover bool

	drops []config.DropRule
}

// Quota is the token quota of a model at an upstream.
type Quota struct {
	// TokensPerMinute is the size of the pool.
	TokensPerMinute int64

	// OutputWeight is what one token of output uses.
	OutputWeight int64

	// Reserves is set when the provider deducts the output limit at the
	// start of a request.
	Reserves bool

	// CountsCacheReads is set when cached input uses quota.
	CountsCacheReads bool

	// NewUntil is the share new sessions may fill, from 0 to 1.
	NewUntil float64

	// RunningUntil is the share running sessions may fill.
	RunningUntil float64
}

// effortFields are the fields that ask a model to reason, in each format.
// Responses also asks for the reasoning itself in an entry of `include`,
// which the executor takes out.
func effortFields(format protocol.Format) []string {
	switch format {
	case protocol.FormatMessages:
		return []string{"thinking", "output_config.effort"}
	case protocol.FormatResponses:
		return []string{"reasoning"}
	case protocol.FormatChat:
		return []string{"reasoning_effort"}
	default:
		return nil
	}
}

// Drops returns the parameters to remove for a client from a request in the
// given format: what the configuration lists, and the reasoning effort for
// a model that doesn't reason. LiteLLM's `drop_params` did the same, so a
// client that sends an effort with every request keeps working when its
// model changes.
func (target Target) Drops(client string, format protocol.Format) []string {
	var params []string

	if target.NoReasoning {
		params = effortFields(format)
	}

	for _, rule := range target.drops {
		if len(rule.Clients) == 0 || slices.Contains(rule.Clients, client) {
			params = append(params, rule.Params...)
		}
	}

	return params
}

// Table holds the routes and the models of every upstream.
type Table struct {
	routes  []config.Route
	targets map[string]map[string]Target
}

// New returns the routing table of the configuration.
func New(routes []config.Route, upstreams map[string]config.Upstream) *Table {
	table := &Table{routes: routes, targets: map[string]map[string]Target{}}

	for name, upstream := range upstreams {
		table.targets[name] = map[string]Target{}

		for _, entry := range upstream.Models {
			table.targets[name][entry.Model] = newTarget(name, upstream, entry)
		}
	}

	return table
}

// missingTools lists what Anthropic's page about Bedrock names as not
// available there, read on 2026-12-23: "Server-side tools (code execution,
// web search, web fetch, advisor)". The web search and the advisor have
// rules of their own, and the gateway refuses code execution everywhere,
// because it has no price for it.
// https://platform.claude.com/docs/en/build-with-claude/claude-in-amazon-bedrock
func missingTools(kind config.UpstreamType) []string {
	if kind == config.UpstreamBedrock {
		return []string{"web_fetch_"}
	}

	return nil
}

func newTarget(name string, upstream config.Upstream, entry config.UpstreamModel) Target {
	target := Target{
		Upstream: name, ModelID: entry.ID, Endpoint: entry.Endpoint, Price: cost.NewPrice(entry.Price), MaxOutput: entry.Limits.MaxOutput,
		ContextWindow: entry.Limits.ContextWindow,
		WebSearch:     searches(upstream, entry), NoFailover: upstream.Failover == "off", NoReasoning: !known.Reasons(entry),
		Abilities: known.AbilitiesOf(entry), CachePoints: injects(upstream, entry),
		BetasInBody: betasInBody(upstream, entry),
		Resold:      upstream.Type != config.UpstreamAnthropic && upstream.Type != config.UpstreamMock,
		// The mantle endpoint was seen to take what the runtime refuses.
		// https://github.com/can1357/oh-my-pi/pull/13311
		LimitsMetadata: upstream.Type == config.UpstreamBedrock && entry.Endpoint != known.EndpointMantle,
		// https://platform.claude.com/docs/en/agents-and-tools/tool-use/advisor-tool
		NoAdvisor: upstream.Type == config.UpstreamBedrock || upstream.Type == config.UpstreamFoundry,
		// https://platform.claude.com/docs/en/build-with-claude/refusals-and-fallback/server-side-fallback
		NoFallback: upstream.Type != config.UpstreamAnthropic,
		GPT:        known.IsGPT(entry.Model),
		// "Web search and web fetch versions later than
		// `web_search_20250305` and `web_fetch_20250910`" are missing on
		// deployments hosted on Azure, read on 2026-12-23.
		// https://platform.claude.com/docs/en/build-with-claude/claude-in-microsoft-foundry
		BasicSearch: upstream.Type == config.UpstreamFoundry,
		// "Automatic caching is available on every platform except Amazon
		// Bedrock (`bedrock-runtime`)", read on 2026-12-23.
		// https://platform.claude.com/docs/en/build-with-claude/prompt-caching
		NoAutoCache:  upstream.Type == config.UpstreamBedrock && entry.Endpoint != known.EndpointMantle,
		MissingTools: missingTools(upstream.Type),
	}
	if target.ModelID == "" {
		target.ModelID = entry.Model
	}

	target.Origin = envelope.Origin{Upstream: name, Region: upstream.Region, Model: target.ModelID, Boundary: entry.ReasoningBoundary}

	for _, format := range entry.Formats {
		target.Formats = append(target.Formats, protocol.Format(format))
	}

	if len(target.Formats) == 0 {
		target.Formats = []protocol.Format{protocol.FormatMessages}
	}

	for _, rule := range upstream.DropParams {
		if len(rule.Models) == 0 || match.Any(rule.Models, entry.Model) {
			target.drops = append(target.drops, rule)
		}
	}

	if upstream.Quota.Source != "" && entry.Quota.TokensPerMinute > 0 {
		target.Quota = newQuota(upstream, entry.Quota)
	}

	return target
}

func newQuota(upstream config.Upstream, model config.ModelQuota) *Quota {
	counting := upstream.Quota.Counting
	if counting == "" {
		counting = string(upstream.Type)
	}

	share := func(configured config.Percent, otherwise float64) float64 {
		if configured == 0 {
			return otherwise / 100
		}

		return float64(configured) / 100
	}
	bedrock := counting == string(config.UpstreamBedrock)

	return &Quota{
		TokensPerMinute: model.TokensPerMinute, OutputWeight: max(1, model.OutputWeight), Reserves: bedrock,
		// Whether Foundry counts them is open (S16). Counting them can only
		// move traffic too early.
		CountsCacheReads: !bedrock,
		NewUntil:         share(upstream.Quota.NewSessionsUntil, defaultNewUntil),
		RunningUntil:     share(upstream.Quota.RunningSessionsUntil, defaultRunningUntil),
	}
}

// Tokens returns what a finished request used of the quota.
func (quota *Quota) Tokens(usage cost.Usage) int64 {
	if quota == nil {
		return 0
	}

	tokens := usage.Input + usage.CacheWrite + usage.CacheWrite1h + usage.Output*quota.OutputWeight
	if quota.CountsCacheReads {
		tokens += usage.CacheRead
	}

	return tokens
}

// Get returns a model at an upstream.
func (table *Table) Get(upstream, model string) (Target, bool) {
	target, exists := table.targets[upstream][model]

	return target, exists
}

// Candidates returns the model's upstreams in order of preference, from the
// first route that matches.
func (table *Table) Candidates(principal identity.Principal, model string) []Target {
	for _, candidate := range table.routes {
		if !match.Any(candidate.Models, model) {
			continue
		}

		if len(candidate.Groups) > 0 && !principal.InAny(candidate.Groups) {
			continue
		}

		var targets []Target

		for _, name := range candidate.Upstreams {
			if target, offered := table.targets[name][model]; offered {
				targets = append(targets, target)
			}
		}

		return targets
	}

	return nil
}

// searches reports whether the provider runs web searches itself. If nobody
// knows, the request goes there unchanged.
// betasInBody says where an upstream reads Anthropic's betas. Bedrock's
// runtime endpoint documents the body, and everything else the header.
// `betas` of the upstream overrides that.
func betasInBody(upstream config.Upstream, entry config.UpstreamModel) bool {
	switch upstream.Betas {
	case config.BetasBody:
		return true
	case config.BetasHeader:
		return false
	default:
		return upstream.Type == config.UpstreamBedrock && entry.Endpoint != known.EndpointMantle
	}
}

// injects says whether cache markers are added for a model at an upstream.
// The model's own setting wins over the upstream's.
func injects(upstream config.Upstream, entry config.UpstreamModel) bool {
	if entry.PromptCache.Inject != nil {
		return *entry.PromptCache.Inject
	}

	return upstream.PromptCache.Inject != nil && *upstream.PromptCache.Inject
}

func searches(upstream config.Upstream, entry config.UpstreamModel) bool {
	offered := known.Capabilities(upstream, entry).WebSearch

	return offered == nil || *offered
}
