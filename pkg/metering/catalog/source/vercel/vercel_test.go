package vercel_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/vercel"
)

// The fixture has some entries of the real list, read on 2026-12-17.
func TestLookup(t *testing.T) {
	t.Parallel()

	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++

		http.ServeFile(writer, request, "testdata/models.json")
	}))
	t.Cleanup(server.Close)

	source := vercel.New(vercel.WithURL(server.URL))
	own, eu := config.Upstream{Type: config.UpstreamVercel}, config.Upstream{Type: config.UpstreamBedrock, ProfileScope: "eu"}

	cases := []struct {
		name                                 string
		question                             catalog.Question
		id                                   string
		input, output, cacheRead, cacheWrite float64
		above                                int64
		longInput, longOutput                float64
		window                               int64
		searches                             bool
	}{
		{
			name: "opus", question: catalog.Question{Upstream: own, Model: "claude-opus-5-5"}, id: "anthropic/claude-opus-5.5",
			input: 4, output: 20, cacheRead: 0.2, cacheWrite: 5, window: 1_000_000, searches: true,
		},
		{
			name: "tiers", question: catalog.Question{Upstream: own, Model: "gpt-6.1-sol"}, id: "openai/gpt-6.1-sol",
			input: 2, output: 10, cacheRead: 0.1, cacheWrite: 2.5, above: 272_000, longInput: 4, longOutput: 15, window: 1_050_000, searches: true,
		},
		{
			name: "haiku's tiers", question: catalog.Question{Upstream: own, Model: "claude-haiku-5-5"}, id: "anthropic/claude-haiku-5.5",
			input: 0.1, output: 0.5, cacheRead: 0.01, cacheWrite: 0.125, above: 100_000, longInput: 0.5, longOutput: 2.5, window: 1_000_000, searches: true,
		},
		{
			name: "regional", question: catalog.Question{Upstream: eu, Model: "claude-opus-5-5", ID: "eu.anthropic.claude-opus-5-5"}, id: "anthropic/claude-opus-5.5",
			input: 4.4, output: 22, cacheRead: 0.22, cacheWrite: 5.5, window: 1_000_000, searches: true,
		},
	}

	for _, tc := range cases {
		facts, lookupErr := source.Lookup(t.Context(), tc.question)
		if lookupErr != nil {
			t.Fatal(lookupErr.Display())
		}

		price := facts.Price
		if facts.ID != tc.id || *price.Input != tc.input || *price.Output != tc.output || *price.CacheRead != tc.cacheRead || *price.CacheWrite != tc.cacheWrite {
			t.Errorf("%s: facts = %+v", tc.name, facts)
		}

		if facts.Limits.ContextWindow != tc.window || *facts.Capabilities.WebSearch != tc.searches || (len(price.Tiers) > 0) != (tc.above > 0) {
			t.Errorf("%s: facts = %+v", tc.name, facts)
		}

		if tc.above > 0 && (price.Tiers[0].AboveInputTokens != tc.above || *price.Tiers[0].Input != tc.longInput || *price.Tiers[0].Output != tc.longOutput) {
			t.Errorf("%s: tiers = %+v", tc.name, price.Tiers)
		}
	}

	if calls != 1 {
		t.Errorf("the list was read %d times", calls)
	}
}

func TestMissingStaysMissing(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.ServeFile(writer, request, "testdata/models.json")
	}))
	t.Cleanup(server.Close)

	source := vercel.New(vercel.WithURL(server.URL))

	for model, wantsInput := range map[string]bool{"claude-opus-9": false, "minimax-m2.5": true, "flux-3-image": false} {
		facts, lookupErr := source.Lookup(t.Context(), catalog.Question{Model: model})
		if lookupErr != nil || facts.Price.CacheRead != nil || (facts.Price.Input != nil) != wantsInput {
			t.Errorf("%s: facts = %+v, error %v", model, facts, lookupErr)
		}
	}

	// A tag that is missing from a model with tags is a no. A model without
	// tags says nothing, so nothing is taken out of a request to it.
	abilities := func(model string) config.Capabilities {
		facts, _ := source.Lookup(t.Context(), catalog.Question{Model: model})

		return facts.Capabilities
	}

	if tagged := abilities("minimax-m2.5"); !*tagged.Reasoning || !*tagged.Tools || *tagged.Vision {
		t.Errorf("minimax can %+v", tagged)
	}

	if bare := abilities("microsoft-decision-1"); bare.Reasoning != nil || bare.Tools != nil || bare.Vision != nil {
		t.Errorf("a model without tags can %+v", bare)
	}

	broken := vercel.New(vercel.WithURL(server.URL + "/\x00"))
	if _, lookupErr := broken.Lookup(t.Context(), catalog.Question{Model: "claude-opus-5-5"}); lookupErr == nil {
		t.Error("an unreachable list is no error")
	}
}
