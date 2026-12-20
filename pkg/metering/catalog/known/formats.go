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

// unreasoning are the starts of the keys of models that refuse a reasoning
// effort. OpenAI's models before GPT-5 that aren't o-series answer a request
// with `reasoning.effort` with "Unsupported parameter", and Claude before
// 3.7 knows no thinking. This list was written from memory of these pages
// and not read off them on the date above; `capabilities.reasoning` in the
// configuration corrects it.
// https://platform.openai.com/docs/guides/reasoning
// https://platform.claude.com/docs/en/build-with-claude/extended-thinking
func unreasoning() []string {
	return []string{"gpt-3.5", "gpt-4-", "gpt-4o", "gpt-4.1", "gpt-4.5", "claude-3-haiku", "claude-3-opus", "claude-3-sonnet", "claude-3-5-"}
}

// Reasons says whether a model takes a reasoning effort at an upstream. The
// configuration wins. For a model nobody wrote down the answer is yes: the
// effort goes on, and the provider says if it doesn't want it.
func Reasons(entry config.UpstreamModel) bool {
	if entry.Capabilities.Reasoning != nil {
		return *entry.Capabilities.Reasoning
	}

	key := Key(entry.Model)
	if key == "gpt-4" {
		return false
	}

	for _, start := range unreasoning() {
		if strings.HasPrefix(key, start) {
			return false
		}
	}

	return true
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

// beforePDF lists the Claude models from before PDF input.
func beforePDF() []string {
	return []string{"claude-3-haiku", "claude-3-opus", "claude-3-sonnet"}
}

// AbilitiesOf returns what a model can do at an upstream. The configuration
// wins. Beyond it the gateway only speaks for Claude and for OpenAI's GPT
// models, whose pages say it: every Claude model since 3 reads images and
// calls tools, PDF input came with 3.5, and GPT reads images since 4o.
// These lines were written from memory of those pages, as the list of
// models that don't reason was. `capabilities` in the configuration corrects
// them.
// https://platform.claude.com/docs/en/build-with-claude/vision
// https://platform.claude.com/docs/en/build-with-claude/pdf-support
// https://platform.openai.com/docs/guides/images-vision
func AbilitiesOf(entry config.UpstreamModel) Abilities {
	yes, key := true, Key(entry.Model)

	var found Abilities

	switch {
	case IsClaude(entry.Model):
		found = Abilities{Vision: &yes, Tools: &yes}
		if !slices.ContainsFunc(beforePDF(), func(start string) bool { return strings.HasPrefix(key, start) }) {
			found.PDF = &yes
		}
	case IsGPT(entry.Model):
		found = Abilities{Tools: &yes}
		if key != "gpt-4" && !strings.HasPrefix(key, "gpt-3.5") && !strings.HasPrefix(key, "gpt-4-") {
			found.Vision = &yes
		}
	}

	if found.Tools != nil || entry.Capabilities.Reasoning != nil {
		reasons := Reasons(entry)
		found.Reasoning = &reasons
	}

	for _, set := range []struct{ configured, known **bool }{
		{&entry.Capabilities.Vision, &found.Vision}, {&entry.Capabilities.PDF, &found.PDF}, {&entry.Capabilities.Tools, &found.Tools},
	} {
		if *set.configured != nil {
			*set.known = *set.configured
		}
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
