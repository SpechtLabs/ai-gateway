// Package known holds what providers only write down for people: which API
// formats a model has where, how much quota its output uses, and how the same
// model is called at different providers.
//
//	names.go    compares names of models across providers
//	formats.go  formats and capabilities by upstream and model
//	bedrock.go  the facts on AWS's model cards
//
// Every table was read from public documentation on 2026-12-17. The address
// is next to it. The configuration overrides all of it.
package known

import (
	"regexp"
	"slices"
	"strings"
)

// scopes are the prefixes of cross-region inference profiles.
// https://docs.aws.amazon.com/bedrock/latest/userguide/inference-profiles-support.html
var scopes = []string{"global", "us", "eu", "apac", "jp", "au", "in", "ca", "us-gov"}

// vendors are words providers put in front of a model's own name.
var vendors = []string{
	"anthropic", "openai", "amazon", "moonshotai", "moonshot-ai", "moonshot", "zai", "z-ai", "minimax-ai", "minimax", "microsoft", "xai", "spacexai",
	"deepseek-ai",
}

var (
	separators = regexp.MustCompile(`[^a-z0-9]+`)

	// version is the end of some model IDs on Bedrock, such as `-v1:0`.
	version = regexp.MustCompile(`(-v\d+(:\d+)*|-\d+:\d+)$`)

	// snapshot is the date at the end of a dated Claude model.
	snapshot = regexp.MustCompile(`^(claude-.*)-20\d{6}$`)

	// daybreak is how AWS's price list writes `gpt-daybreak-blue-6-luna`.
	daybreak = regexp.MustCompile(`^daybreak-([a-z]+)-gpt-(.+)$`)
)

// Key reduces a name to what all providers agree on. Two names with the same
// key mean the same model: `claude-opus-5-5`, `Claude Opus 5.5` and
// `global.anthropic.claude-opus-5-5` for example. Never show or send a key.
func Key(name string) string {
	key := strings.ToLower(strings.TrimSpace(name))

	if slash := strings.LastIndex(key, "/"); slash >= 0 {
		key = key[slash+1:]
	}

	key = strings.Trim(separators.ReplaceAllString(version.ReplaceAllString(BareID(key), ""), "-"), "-")

	for _, vendor := range vendors {
		rest, found := strings.CutPrefix(key, vendor+"-")

		// `minimax-m2.5` is the model's whole name.
		if found && rest != "" && vendor != "minimax" {
			key = rest

			break
		}

		if found && strings.HasPrefix(rest, "minimax-") {
			key = rest

			break
		}
	}

	if parts := daybreak.FindStringSubmatch(key); parts != nil {
		key = "gpt-daybreak-" + parts[1] + "-" + parts[2]
	}

	return snapshot.ReplaceAllString(key, "$1")
}

// BareID removes the scope of an inference profile:
// `global.openai.gpt-6-sol` becomes `openai.gpt-6-sol`.
func BareID(id string) string {
	if prefix, rest, found := strings.Cut(id, "."); found && slices.Contains(scopes, prefix) {
		return rest
	}

	return id
}

// Scope returns the prefix of an inference profile ID, or nothing.
func Scope(id string) string {
	if bare := BareID(id); bare != id {
		return strings.TrimSuffix(strings.TrimSuffix(id, bare), ".")
	}

	return ""
}

// IsClaude reports whether the name belongs to one of Anthropic's models.
func IsClaude(name string) bool {
	return strings.HasPrefix(Key(name), "claude-")
}

// IsGPT reports whether the name belongs to one of OpenAI's closed models.
// The open gpt-oss models behave like those of other vendors.
func IsGPT(name string) bool {
	key := Key(name)

	return strings.HasPrefix(key, "gpt-") && !strings.HasPrefix(key, "gpt-oss")
}

const openAI = "OpenAI"

// makers maps the start of a model's key to who made it, the longest first.
var makers = []struct{ prefix, vendor string }{
	{"claude-", "Anthropic"}, {"gpt-", openAI}, {"o1", openAI}, {"o3", openAI}, {"o4", openAI},
	{"gemini-", "Google"}, {"gemma-", "Google"}, {"grok-", "xAI"}, {"deepseek-", "DeepSeek"},
	{"kimi-", "Moonshot AI"}, {"glm-", "Z.ai"}, {"minimax-", "MiniMax"}, {"llama-", "Meta"},
	{"mistral-", "Mistral AI"}, {"codestral-", "Mistral AI"}, {"qwen-", "Alibaba"}, {"nova-", "Amazon"},
	{"command-", "Cohere"}, {"phi-", "Microsoft"},
}

// Vendor guesses who made a model from its name. It returns nothing for a
// name it doesn't know, and the configuration can say it instead.
func Vendor(name string) string {
	key := Key(name)

	for _, maker := range makers {
		if strings.HasPrefix(key, maker.prefix) {
			return maker.vendor
		}
	}

	return ""
}
