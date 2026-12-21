package known_test

import (
	"slices"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// The spellings are from the providers' lists.
func TestKey(t *testing.T) {
	t.Parallel()

	cases := map[string][]string{
		"claude-opus-5-5": {
			"claude-opus-5-5", "Claude Opus 5.5", "Anthropic Claude Opus 5.5", "anthropic/claude-opus-5.5", "global.anthropic.claude-opus-5-5", "eu.anthropic.claude-opus-5-5",
			"arn:aws:bedrock:us-east-1:123456789012:inference-profile/global.anthropic.claude-opus-5-5",
		},
		"claude-haiku-4-5":         {"anthropic.claude-haiku-4-5-20251001-v1:0", "claude-haiku-4-5-20251001", "Claude Haiku 4.5"},
		"gpt-6-1-sol":              {"gpt-6.1-sol", "OpenAI GPT-6.1 Sol", "us.openai.gpt-6.1-sol", "openai/gpt-6.1-sol", "GPT-6.1 Sol"},
		"gpt-daybreak-blue-6-luna": {"gpt-daybreak-blue-6-luna", "OpenAI Daybreak Blue: GPT-6 Luna", "global.openai.gpt-daybreak-blue-6-luna"},
		"gpt-oss-120b":             {"openai.gpt-oss-120b-1:0", "gpt-oss-120b"},
		"ergo-1-0":                 {"ergo-1.0", "Amazon Ergo 1.0", "amazon/ergo-1.0", "global.amazon.ergo-1.0"},
		"kimi-k3":                  {"kimi-k3", "Moonshot AI Kimi K3", "moonshotai/kimi-k3", "global.moonshotai.kimi-k3"},
		"glm-5-3":                  {"glm-5.3", "Z.AI GLM 5.3", "zai/glm-5.3", "us.zai.glm-5.3"},
		"minimax-m2-5":             {"minimax-m2.5", "MiniMax M2.5", "minimax.minimax-m2.5", "minimax/minimax-m2.5"},
		"decision-1":               {"decision-1", "microsoft/microsoft-decision-1", "Microsoft-Decision-1"},
		"deepseek-v4-pro":          {"deepseek-v4-pro", "DeepSeek-V4-Pro", "deepseek/deepseek-v4-pro"},
		"grok-4-7":                 {"grok-4.7", "spacexai/grok-4.7"},
	}

	for want, names := range cases {
		for _, name := range names {
			if got := known.Key(name); got != want {
				t.Errorf("Key(%q) = %q, want %q", name, got, want)
			}
		}
	}
}

func TestScope(t *testing.T) {
	t.Parallel()

	cases := map[string][2]string{
		"global.openai.gpt-6.1-sol": {"global", "openai.gpt-6.1-sol"},
		"minimax.minimax-m2.5":      {"", "minimax.minimax-m2.5"},
		"gpt-6.1-sol":               {"", "gpt-6.1-sol"},
	}

	for id, want := range cases {
		if scope, bare := known.Scope(id), known.BareID(id); scope != want[0] || bare != want[1] {
			t.Errorf("%q is %q and %q", id, scope, bare)
		}
	}
}

func TestFormats(t *testing.T) {
	t.Parallel()

	cases := []struct {
		kind    config.UpstreamType
		model   string
		formats []string
		want    []protocol.Format
	}{
		{kind: config.UpstreamAnthropic, model: "claude-opus-5-5", want: []protocol.Format{protocol.FormatMessages}},
		{kind: config.UpstreamBedrock, model: "claude-opus-5-5", want: []protocol.Format{protocol.FormatMessages}},
		{kind: config.UpstreamBedrock, model: "gpt-6.1-sol", want: []protocol.Format{protocol.FormatResponses, protocol.FormatChat}},
		{kind: config.UpstreamBedrock, model: "gpt-oss-120b", want: []protocol.Format{protocol.FormatChat}},
		{kind: config.UpstreamBedrock, model: "kimi-k3", want: []protocol.Format{protocol.FormatResponses, protocol.FormatChat}},
		{kind: config.UpstreamBedrock, model: "minimax-m2.5", want: []protocol.Format{protocol.FormatChat}},
		{kind: config.UpstreamBedrock, model: "minimax-m2.5", formats: []string{"responses"}, want: []protocol.Format{protocol.FormatResponses}},
		{kind: config.UpstreamFoundry, model: "claude-opus-5-5", want: []protocol.Format{protocol.FormatMessages}},
		{kind: config.UpstreamFoundry, model: "deepseek-v4-pro", want: []protocol.Format{protocol.FormatChat}},
		{kind: config.UpstreamFoundry, model: "grok-4.7", want: []protocol.Format{protocol.FormatResponses, protocol.FormatChat}},
		{kind: config.UpstreamFoundry, model: "decision-1", want: []protocol.Format{protocol.FormatSystemOne}},
		{kind: config.UpstreamOracle, model: "grok-4.7", want: []protocol.Format{protocol.FormatChat}},
		{kind: "other", model: "grok-4.7"},
	}

	for _, tc := range cases {
		got := known.Formats(config.Upstream{Type: tc.kind}, config.UpstreamModel{Model: tc.model, Formats: tc.formats})
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s at %s has %v, want %v", tc.model, tc.kind, got, tc.want)
		}
	}

	if got := known.Formats(config.Upstream{Type: config.UpstreamVercel}, config.UpstreamModel{Model: "gpt-6-sol"}); len(got) != 3 || got[0] != protocol.FormatResponses {
		t.Errorf("GPT at Vercel has %v", got)
	}
}

func TestCapabilities(t *testing.T) {
	t.Parallel()

	yes, no := true, false
	cases := []struct {
		upstream config.Upstream
		entry    config.UpstreamModel
		want     string
	}{
		{upstream: config.Upstream{Type: config.UpstreamAnthropic}, entry: config.UpstreamModel{Model: "claude-opus-5-5"}, want: "yes"},
		{
			upstream: config.Upstream{Type: config.UpstreamAnthropic}, want: "no",
			entry: config.UpstreamModel{Model: "claude-opus-5-5", Capabilities: config.Capabilities{WebSearch: &no}},
		},
		{upstream: config.Upstream{Type: config.UpstreamBedrock, Region: "us-east-1"}, entry: config.UpstreamModel{Model: "gpt-6.1-sol"}, want: "no"},
		{
			upstream: config.Upstream{Type: config.UpstreamBedrock, Region: "us-east-1"}, want: "yes",
			entry: config.UpstreamModel{Model: "gpt-6.1-sol", Capabilities: config.Capabilities{WebSearch: &yes}},
		},
		{upstream: config.Upstream{Type: config.UpstreamBedrock, Region: "us-east-1"}, entry: config.UpstreamModel{Model: "claude-opus-5-5"}, want: "no"},
		{upstream: config.Upstream{Type: config.UpstreamBedrock, Region: "us-east-1"}, entry: config.UpstreamModel{Model: "kimi-k3"}, want: "no"},
		{upstream: config.Upstream{Type: config.UpstreamFoundry}, entry: config.UpstreamModel{Model: "gpt-6.1-sol"}, want: "unknown"},
	}

	for _, tc := range cases {
		got := "unknown"
		if search := known.Capabilities(tc.upstream, tc.entry).WebSearch; search != nil {
			got = map[bool]string{true: "yes", false: "no"}[*search]
		}

		if got != tc.want {
			t.Errorf("web search of %s at %s: %s, want %s", tc.entry.Model, tc.upstream.Type, got, tc.want)
		}
	}
}

func TestBedrockCard(t *testing.T) {
	t.Parallel()

	if card, exists := known.BedrockCard("Claude Opus 4.8"); !exists || card.OutputWeight != 15 || card.ID != "anthropic.claude-opus-4-8" {
		t.Errorf("card = %+v", card)
	}

	if _, exists := known.BedrockCard("claude-opus-9"); exists {
		t.Error("an unknown model has a card")
	}
}

func TestReasons(t *testing.T) {
	t.Parallel()

	yes, no := true, false

	cases := []struct {
		name  string
		model string
		says  *bool
		want  bool
	}{
		{name: "a current GPT", model: "gpt-6.1-sol", want: true},
		{name: "a current Claude", model: "claude-opus-5-5", want: true},
		{name: "GPT-4.1, whose page calls it non-reasoning", model: "gpt-4.1", want: false},
		{name: "a size of GPT-4.1", model: "gpt-4.1-mini", want: false},
		{name: "a GPT-4 that only starts the same", model: "gpt-4-1106-preview", want: true},
		// Their pages say nothing about reasoning, so the effort stays and
		// the provider answers.
		{name: "GPT-4o", model: "gpt-4o", want: true},
		{name: "GPT-4", model: "gpt-4", want: true},
		{name: "an old Claude", model: "claude-3-5-haiku", want: true},
		{name: "a model nobody wrote down", model: "llama-4", want: true},
		{name: "the configuration says no", model: "llama-4", says: &no, want: false},
		{name: "the configuration says yes", model: "gpt-4o", says: &yes, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			entry := config.UpstreamModel{Model: tc.model, Capabilities: config.Capabilities{Reasoning: tc.says}}
			if got := known.Reasons(entry); got != tc.want {
				t.Errorf("reasons = %v, want %v", got, tc.want)
			}
		})
	}
}
