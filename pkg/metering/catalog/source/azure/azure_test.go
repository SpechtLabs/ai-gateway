package azure_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/azure"
)

type key string

func (key key) Token(context.Context) (string, humane.Error) { return string(key), nil }

const base = "/subscriptions/sub/resourceGroups/group/providers/Microsoft.CognitiveServices/accounts/resource"

// deployments has the documented shape with invented names.
const deployments = `{"value":[
	{"name":"sol-global","sku":{"name":"GlobalStandard","capacity":10},"properties":{"model":{"format":"OpenAI","name":"gpt-6.1-sol"},
		"rateLimits":[{"key":"request","renewalPeriod":10,"count":100},{"key":"token","renewalPeriod":60,"count":10000}]}},
	{"name":"sol-zone","sku":{"name":"DataZoneStandard","capacity":10},"properties":{"model":{"format":"OpenAI","name":"gpt-6.1-sol"}}},
	{"name":"deep","sku":{"name":"GlobalStandard"},"properties":{"model":{"format":"DeepSeek","name":"DeepSeek-V4-Pro"}}},
	{"name":"opus","sku":{"name":"DataZoneStandard"},"properties":{"model":{"format":"Anthropic","name":"claude-opus-5-5"}}},
	{"name":"reserved","sku":{"name":"GlobalProvisionedManaged"},"properties":{"model":{"format":"OpenAI","name":"gpt-6-sol"}}}]}`

func lookup(t *testing.T, name, model, id string) catalog.Facts {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		query := request.URL.Query()

		switch {
		case request.URL.Path == "/api/retail/prices" && query.Get("$skip") == "1000":
			http.ServeFile(writer, request, "testdata/prices-2.json")
		case request.URL.Path == "/api/retail/prices" && strings.Contains(query.Get("$filter"), "armRegionName eq "):
			http.ServeFile(writer, request, "testdata/prices-1.json")
		case request.Header.Get("Authorization") != "Bearer management" || query.Get("api-version") == "":
			writer.WriteHeader(http.StatusForbidden)
		case request.URL.Path == base:
			_, _ = io.WriteString(writer, `{"location":"Sweden Central","properties":{}}`)
		case request.URL.Path == base+"/deployments":
			_, _ = io.WriteString(writer, deployments)
		}
	}))
	defer server.Close()

	source := azure.New(azure.WithPricesURL(server.URL), azure.WithManagementURL(server.URL), azure.WithLogins(func(upstream string) credential.Login {
		if upstream == "public" {
			return nil
		}

		return credential.NewBearer(key("management"))
	}))

	facts, lookupErr := source.Lookup(t.Context(), catalog.Question{Name: name, Model: model, ID: id, Upstream: config.Upstream{
		Type: config.UpstreamFoundry, Subscription: "sub", ResourceGroup: "group", Resource: "resource",
	}})
	if lookupErr != nil {
		t.Fatal(lookupErr.Display())
	}

	return facts
}

func rates(rates config.Rates) []float64 {
	var found []float64

	for _, rate := range []*float64{rates.Input, rates.Output, rates.CacheRead, rates.CacheWrite} {
		if rate != nil {
			found = append(found, *rate)
		}
	}

	return found
}

// The rows are cut from the real price list, read on 2026-12-17.
func TestPublicPrices(t *testing.T) {
	t.Parallel()

	cases := []struct {
		model      string
		want, long []float64
		above      int64
		ambiguous  bool
	}{
		{model: "gpt-6.1-sol", want: []float64{2, 10, 0.1, 2.5}, long: []float64{4, 15, 0.2, 5}, above: 272_000},
		{model: "gpt-6-sol", want: []float64{2, 10, 0.2, 2.5}, long: []float64{4, 15, 0.4, 5}, above: 272_000},
		{model: "deepseek-v4-pro", want: []float64{1.74, 3.48, 0.145}},
		{model: "grok-4.7", want: []float64{2, 6, 0.5}, long: []float64{4, 12, 1}, above: 200_000},
		{model: "decision-1", want: []float64{0.042}},
		// Two hosts ask two prices for reading the cache.
		{model: "deepseek-v4.1-flash-1017", want: []float64{0.3, 1.2}, ambiguous: true},
		{model: "kimi-k3.1-pro", ambiguous: true},
		{model: "claude-opus-5-5"},
		{model: "unknown-1"},
	}

	for _, tc := range cases {
		facts := lookup(t, "public", tc.model, "")
		ambiguous := slices.ContainsFunc(facts.Notes, func(note string) bool { return strings.Contains(note, "several prices") })

		if got := rates(facts.Price.Rates); !slices.Equal(got, tc.want) || ambiguous != tc.ambiguous {
			t.Errorf("%s costs %v, want %v, notes %v", tc.model, got, tc.want, facts.Notes)
		}

		if tiers := facts.Price.Tiers; (len(tiers) > 0) != (tc.above > 0) ||
			(tc.above > 0 && (tiers[0].AboveInputTokens != tc.above || !slices.Equal(rates(tiers[0].Rates), tc.long))) {
			t.Errorf("%s has the tiers %+v", tc.model, tiers)
		}
	}
}

func TestDeployments(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, model, id string
		wantID, note    string
		regions         []string
		input           float64
		tokens          int64
	}{
		{name: "by model", model: "deepseek-v4-pro", wantID: "deep", regions: []string{"global"}, input: 1.74},
		{name: "by name", model: "gpt-6.1-sol", id: "sol-global", wantID: "sol-global", regions: []string{"global"}, input: 2, tokens: 10_000},
		{name: "data zone", model: "gpt-6.1-sol", id: "sol-zone", wantID: "sol-zone", regions: []string{"eu"}, input: 2.2},
		{name: "several", model: "gpt-6.1-sol", input: 2, note: "2 deployments"},
		{name: "none", model: "grok-4.7", input: 2, note: "no deployment"},
		{name: "claude in a zone", model: "claude-opus-5-5", wantID: "opus", regions: []string{"eu"}, note: "1.1 times"},
		{name: "reserved", model: "gpt-6-sol", wantID: "reserved", input: 2, note: "isn't billed by token"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			facts := lookup(t, "a", tc.model, tc.id)
			if facts.ID != tc.wantID || !slices.Equal(facts.Regions, tc.regions) || facts.Quota.TokensPerMinute != tc.tokens {
				t.Errorf("facts = %+v", facts)
			}

			if (tc.input == 0) != (facts.Price.Input == nil) || (tc.input != 0 && *facts.Price.Input != tc.input) {
				t.Errorf("price = %+v", facts.Price)
			}

			if notes := strings.Join(facts.Notes, "\n"); (tc.note == "") != (notes == "") || !strings.Contains(notes, tc.note) {
				t.Errorf("notes = %q, want %q", notes, tc.note)
			}
		})
	}
}
