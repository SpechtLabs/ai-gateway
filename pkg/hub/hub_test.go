package hub_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/hub"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

func settings() *config.Config {
	return &config.Config{
		Upstreams: map[string]config.Upstream{
			"bedrock": {Type: "bedrock", Residency: "eu", Models: []config.UpstreamModel{
				{
					Model: "claude-opus-5-5", ID: "eu.anthropic.claude-opus-5-5", Formats: []string{"messages"}, Retires: "2027-06-30",
					Limits: config.Limits{ContextWindow: 1_000_000, MaxOutput: 128_000},
					Price: config.Price{
						Input: new(4.0), Output: new(20.0), CacheRead: new(0.4),
						Tiers: []config.Tier{{AboveInputTokens: 200_000, Input: new(8.0), Output: new(30.0)}},
					},
				},
				{Model: "claude-fable-5-2", Price: config.Price{Input: new(8.0), Output: new(40.0)}},
			}},
			"foundry": {Type: "foundry", Residency: "global", Models: []config.UpstreamModel{
				{Model: "claude-opus-5-5", Limits: config.Limits{ContextWindow: 200_000}, Price: config.Price{Input: new(5.0), Output: new(25.0)}},
				{Model: "gpt-6.2-sol", Formats: []string{"responses", "chat"}, Price: config.Price{Free: true}},
				{Model: "unpriced"},
			}},
		},
		Routes: []config.Route{
			{Models: []string{"claude-*"}, Upstreams: []string{"bedrock", "foundry"}},
			{Models: []string{"*"}, Upstreams: []string{"foundry"}},
		},
		ModelGroups: map[string][]string{"fable": {"claude-fable-*"}, "claude": {"claude-*"}, "general": {"*"}},
		ModelAccess: config.ModelAccess{
			Restricted: []string{"fable"},
			Default:    []string{"general"},
			Grants: []config.Grant{
				{Group: "research", Models: []string{"general", "fable"}},
				{Group: "sales", Models: []string{"claude"}},
				{User: "eva@example.com", Models: []string{"fable"}},
			},
		},
		Aliases: map[string]config.Alias{
			"opus": {Model: "claude-opus-5-5"}, "best": {Model: "claude-opus-5-5"},
			"opus-long":   {Model: "claude-opus-5-5", DisplayName: "Opus for long sessions", Metadata: map[string]any{"context": "1m"}},
			"secret-plan": {Model: "claude-fable-5-2", DisplayName: "The plan"},
		},
		Models: []config.Model{
			{Name: "claude-opus-5-5", DisplayName: "Claude Opus 5.5", Description: "For hard problems."},
			{Name: "claude-fable-5-2", Vendor: "Anthropic PBC"},
			{Name: "gpt-6.2-sol"},
			{Name: "unpriced"},
			{Name: "unrouted-9"},
			{Name: "auto", Auto: &config.AutoModel{Default: "gpt-6.2-sol", Rules: []config.AutoRule{{Model: "claude-opus-5-5", Effort: []string{"high"}}}}},
		},
	}
}

func names(entries []hub.Entry) string {
	listed := make([]string, 0, len(entries))
	for _, entry := range entries {
		listed = append(listed, entry.Model.Name)
	}

	return strings.Join(listed, " ")
}

func TestWhoSeesWhat(t *testing.T) {
	t.Parallel()

	catalog := hub.New(settings())

	cases := []struct {
		name       string
		principal  identity.Principal
		everything bool
		want       string
	}{
		// An alias with a display name is listed after the models, for the
		// people who see its model.
		{name: "the default is everything that isn't restricted", want: "claude-opus-5-5 gpt-6.2-sol unpriced unrouted-9 auto opus-long"},
		{name: "a restricted model stays hidden from people outside", everything: true, want: "claude-opus-5-5 gpt-6.2-sol unpriced unrouted-9 auto opus-long"},
		{name: "research has it", principal: identity.Principal{Groups: []string{"research"}}, want: "claude-opus-5-5 claude-fable-5-2 gpt-6.2-sol unpriced unrouted-9 auto opus-long secret-plan"},
		{name: "sales may use less", principal: identity.Principal{Groups: []string{"sales"}}, want: "claude-opus-5-5 opus-long"},
		{name: "and sees what it could ask for", principal: identity.Principal{Groups: []string{"sales"}}, everything: true, want: "claude-opus-5-5 gpt-6.2-sol unpriced unrouted-9 auto opus-long"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := names(catalog.Models(tc.principal, tc.everything)); got != tc.want {
				t.Errorf("got  %s\nwant %s", got, tc.want)
			}
		})
	}
}

func TestEntries(t *testing.T) {
	t.Parallel()

	entries := hub.New(settings()).Models(identity.Principal{Groups: []string{"research"}}, true)

	cases := []struct {
		model string
		want  string
	}{
		{model: "claude-opus-5-5", want: `{"name":"claude-opus-5-5","displayName":"Claude Opus 5.5","description":"For hard problems.","vendor":"Anthropic",` +
			`"aliases":["best","opus","opus-long"],"groups":["claude"],"allowed":true,"everyone":true,"grantedTo":["research","sales"],` +
			`"contextWindow":200000,"maxOutput":128000,` +
			`"price":{"input":4,"output":20,"cacheRead":0.4,"cacheWrite":4,"tiers":[{"aboveInputTokens":200000,"input":8,"output":30,"cacheRead":8,"cacheWrite":8}]},` +
			`"formats":["messages"],"retires":"2027-06-30","route":[` +
			`{"upstream":"bedrock","type":"bedrock","residency":"eu","retention":"","formats":["messages"],"price":{"input":4,"output":20,"cacheRead":0.4,"cacheWrite":4,"tiers":[{"aboveInputTokens":200000,"input":8,"output":30,"cacheRead":8,"cacheWrite":8}]},"modelId":"eu.anthropic.claude-opus-5-5"},` +
			`{"upstream":"foundry","type":"foundry","residency":"global","retention":"","formats":["messages"],"price":{"input":5,"output":25,"cacheRead":5,"cacheWrite":5},"modelId":"claude-opus-5-5"}]}`},
		{model: "claude-fable-5-2", want: `"vendor":"Anthropic PBC","aliases":["secret-plan"],"groups":["claude","fable"],"allowed":true,"grantedTo":["research"],`},
		{model: "gpt-6.2-sol", want: `"vendor":"OpenAI","allowed":true,"everyone":true,"grantedTo":["research"],"price":{"free":true,"input":0,"output":0,"cacheRead":0,"cacheWrite":0},"formats":["responses","chat"]`},
		{model: "unpriced", want: `"allowed":true,"everyone":true,"grantedTo":["research"],"formats":["messages"],"webSearch":true,"route":[{"upstream":"foundry","type":"foundry","residency":"global","retention":"","formats":["messages"],"modelId":"unpriced"}]}`},
		{model: "unrouted-9", want: `{"name":"unrouted-9","displayName":"","allowed":true,"everyone":true,"grantedTo":["research"]}`},
		{model: "BEST", want: `"name":"claude-opus-5-5"`},
		// A listed alias is its model's entry under another name.
		{model: "opus-long", want: `{"name":"opus-long","displayName":"Opus for long sessions","description":"For hard problems.","vendor":"Anthropic",` +
			`"aliasOf":"claude-opus-5-5","groups":["claude"],"allowed":true,"everyone":true,"grantedTo":["research","sales"],` +
			`"contextWindow":200000,"maxOutput":128000,`},
		{model: "opus-long", want: `"metadata":{"context":"1m"}`},
		// The smallest limit of the models an auto model can stand for.
		{model: "auto", want: `"auto":{"rules":[{"model":"claude-opus-5-5","effort":["high"]}],"default":"gpt-6.2-sol"},"contextWindow":200000,"maxOutput":128000,"price":{"free":true`},
	}

	for _, tc := range cases {
		t.Run(tc.model, func(t *testing.T) {
			t.Parallel()

			entry, found := hub.Find(entries, tc.model)
			if !found {
				t.Fatal("the model is missing")
			}

			encoded, encodeErr := json.Marshal(entry.Model)
			if encodeErr != nil {
				t.Fatal(encodeErr)
			}

			if !strings.Contains(string(encoded), tc.want) {
				t.Errorf("got  %s\nwant %s", encoded, tc.want)
			}

			if len(entry.Targets) != len(entry.Model.Route) {
				t.Errorf("%d targets for %d steps", len(entry.Targets), len(entry.Model.Route))
			}
		})
	}

	if _, found := hub.Find(entries, "nothing"); found {
		t.Error("found a model that doesn't exist")
	}
}
