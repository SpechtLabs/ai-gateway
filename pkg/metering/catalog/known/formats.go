package known

import (
	"slices"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// webSearchRegions are where Bedrock runs the web search tool itself.
// https://docs.aws.amazon.com/bedrock/latest/userguide/web-search.html
var webSearchRegions = []string{"us-east-1", "us-east-2", "us-west-2"}

// beforeWebSearch are the GPT models on Bedrock without the tool, which came
// with GPT-5.4.
var beforeWebSearch = []string{"gpt-5", "gpt-5-1", "gpt-5-2", "gpt-5-3"}

// Formats returns the API formats a model has at an upstream, the native one
// first. Formats in the configuration win. Nothing means that the gateway
// doesn't know the provider.
func Formats(upstream config.Upstream, entry config.UpstreamModel) []protocol.Format {
	if len(entry.Formats) > 0 {
		formats := make([]protocol.Format, 0, len(entry.Formats))
		for _, format := range entry.Formats {
			formats = append(formats, protocol.Format(format))
		}

		return formats
	}

	switch upstream.Type {
	case config.UpstreamAnthropic, config.UpstreamMock:
		return []protocol.Format{protocol.FormatMessages}
	case config.UpstreamVercel:
		return vercelFormats(entry.Model)
	case config.UpstreamBedrock:
		return bedrockFormats(entry.Model)
	case config.UpstreamFoundry:
		return foundryFormats(entry.Model)
	case config.UpstreamOracle:
		// Oracle has both APIs, but which model has Responses differs by
		// region, so the configuration has to add it.
		// https://docs.oracle.com/en-us/iaas/Content/generative-ai/chat-completions-api.htm
		return []protocol.Format{protocol.FormatChat}
	default:
		return nil
	}
}

// vercelFormats are the same for every model: Vercel converts. Its docs don't
// say what a conversion loses, so the vendor's own format comes first.
// https://vercel.com/docs/ai-gateway/sdks-and-apis
func vercelFormats(model string) []protocol.Format {
	switch {
	case IsClaude(model):
		return []protocol.Format{protocol.FormatMessages, protocol.FormatChat, protocol.FormatResponses}
	case IsGPT(model):
		return []protocol.Format{protocol.FormatResponses, protocol.FormatChat, protocol.FormatMessages}
	default:
		return []protocol.Format{protocol.FormatChat, protocol.FormatResponses, protocol.FormatMessages}
	}
}

// bedrockFormats are for the runtime endpoint.
// https://docs.aws.amazon.com/bedrock/latest/userguide/models-api-compatibility.html
func bedrockFormats(model string) []protocol.Format {
	key := Key(model)

	switch {
	case IsClaude(model):
		return []protocol.Format{protocol.FormatMessages}
	case IsGPT(model), strings.HasPrefix(key, "ergo-"), key == "kimi-k3", key == "glm-5-3":
		return []protocol.Format{protocol.FormatResponses, protocol.FormatChat}
	default:
		return []protocol.Format{protocol.FormatChat}
	}
}

// foundryFormats follow the model list. It names Responses for GPT and Grok
// 4.7 only, and `chat-completion` for DeepSeek and Kimi.
// https://learn.microsoft.com/en-us/azure/foundry/foundry-models/concepts/models-sold-directly-by-azure
func foundryFormats(model string) []protocol.Format {
	key := Key(model)

	switch {
	case IsClaude(model):
		return []protocol.Format{protocol.FormatMessages}
	case strings.HasPrefix(key, "decision-"):
		return []protocol.Format{protocol.FormatSystemOne}
	case IsGPT(model), key == "grok-4-7":
		return []protocol.Format{protocol.FormatResponses, protocol.FormatChat}
	default:
		return []protocol.Format{protocol.FormatChat}
	}
}

// unreasoning are the keys of models whose own page calls them
// non-reasoning, which also stand for their sizes such as `-mini`. It is short on purpose: what a model takes comes from
// the catalog, which asks the providers, and from `capabilities.reasoning`
// in the configuration. Only a model that neither of them knows is looked
// up here, and one that isn't here either keeps its effort.
//
// Read on 2026-12-20: the pages of GPT-4.1 and GPT-4.1 mini say "Smartest
// non-reasoning model" and "low latency without a reasoning step". The
// pages of GPT-4o, GPT-4, GPT-3.5 and of Claude before 3.7 say nothing
// about reasoning, so they aren't listed, although they were here once.
// https://developers.openai.com/api/docs/models/gpt-4.1
// https://developers.openai.com/api/docs/models/gpt-4.1-mini
func unreasoning() []string {
	return []string{"gpt-4-1"}
}

// Reasons says whether a model takes a reasoning effort at an upstream. The
// configuration wins, and it holds what the catalog found. For a model
// nobody wrote down the answer is yes: the effort goes on, and the provider
// says if it doesn't want it. Its 400 is better than a request that was
// changed on a guess.
func Reasons(entry config.UpstreamModel) bool {
	if entry.Capabilities.Reasoning != nil {
		return *entry.Capabilities.Reasoning
	}

	key := Key(entry.Model)

	return !slices.ContainsFunc(unreasoning(), func(family string) bool { return key == family || strings.HasPrefix(key, family+"-") })
}

// Capabilities returns the features a model has at an upstream. Values in the
// configuration win. Nil means that the documentation doesn't say, which
// counts as no.
func Capabilities(upstream config.Upstream, entry config.UpstreamModel) config.Capabilities {
	if entry.Capabilities.WebSearch != nil {
		return entry.Capabilities
	}

	switch upstream.Type {
	case config.UpstreamAnthropic:
		// https://platform.claude.com/docs/en/agents-and-tools/tool-use/web-search-tool
		return webSearch(true)
	case config.UpstreamBedrock:
		return webSearch(bedrockSearches(upstream.Region, entry.Model))
	case config.UpstreamFoundry:
		// Deployments hosted on Azure only have the basic version of the
		// tool. For GPT the pages that were read don't say.
		// https://platform.claude.com/docs/en/build-with-claude/claude-in-microsoft-foundry
		if IsClaude(entry.Model) {
			return webSearch(true)
		}

		return config.Capabilities{}
	case config.UpstreamVercel:
		// https://vercel.com/docs/ai-gateway/models-and-providers/web-search
		if IsClaude(entry.Model) || IsGPT(entry.Model) {
			return webSearch(true)
		}

		return config.Capabilities{}
	case config.UpstreamMock:
		return webSearch(false)
	default:
		return config.Capabilities{}
	}
}

// bedrockSearches reports whether Bedrock runs web searches, which it does in
// the Responses API only. Claude has no server tools there.
func bedrockSearches(region, model string) bool {
	key := Key(model)
	offered := (IsGPT(model) && !slices.Contains(beforeWebSearch, key)) || key == "ergo-1-0"

	return offered && slices.Contains(webSearchRegions, region)
}

func webSearch(supported bool) config.Capabilities {
	return config.Capabilities{WebSearch: &supported}
}

// Abilities are what a model can do, for the model lists that client tools
// read. Nil means that nobody knows, and a list then says nothing.
type Abilities struct {
	// Vision is set for a model that reads images.
	Vision *bool

	// PDF is set for a model that reads PDF files.
	PDF *bool

	// Tools is set for a model that calls tools.
	Tools *bool

	// Reasoning is set for a model that takes a reasoning effort.
	Reasoning *bool
}

// AbilitiesOf returns what a model can do at an upstream, for the model
// lists. It is what the configuration says, which holds what the catalog
// found at the providers. The gateway adds nothing of its own, except that
// a model from the list above doesn't reason: a field it can't vouch for
// stays out of the lists.
func AbilitiesOf(entry config.UpstreamModel) Abilities {
	found := Abilities{
		Vision: entry.Capabilities.Vision, PDF: entry.Capabilities.PDF, Tools: entry.Capabilities.Tools, Reasoning: entry.Capabilities.Reasoning,
	}

	if found.Reasoning == nil && !Reasons(entry) {
		no := false
		found.Reasoning = &no
	}

	return found
}

// With returns what holds for both: an ability only if both have it, and
// nothing where it isn't known for one of them.
func (abilities Abilities) With(other Abilities) Abilities {
	both := func(left, right *bool) *bool {
		if left == nil || right == nil {
			return nil
		}

		held := *left && *right

		return &held
	}

	return Abilities{
		Vision: both(abilities.Vision, other.Vision), PDF: both(abilities.PDF, other.PDF),
		Tools: both(abilities.Tools, other.Tools), Reasoning: both(abilities.Reasoning, other.Reasoning),
	}
}
