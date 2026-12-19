package aws_test

import (
	"context"
	"encoding/json"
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
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/source/aws"
)

type key string

func (key key) Token(context.Context) (string, humane.Error) { return string(key), nil }

// The account's answers have the documented shapes, with invented accounts.
const (
	profiles = `{"inferenceProfileSummaries":[
		{"inferenceProfileId":"global.anthropic.claude-opus-5-5","status":"ACTIVE","type":"SYSTEM_DEFINED","models":[
			{"modelArn":"arn:aws:bedrock:us-east-1::foundation-model/anthropic.claude-opus-5-5"},{"modelArn":"arn:aws:bedrock:::foundation-model/anthropic.claude-opus-5-5"}]},
		{"inferenceProfileId":"global.openai.gpt-6.1-sol","status":"ACTIVE","type":"SYSTEM_DEFINED","models":[{"modelArn":"arn:aws:bedrock:::foundation-model/openai.gpt-6.1-sol"}]}
		],"nextToken":"more"}`
	moreProfiles = `{"inferenceProfileSummaries":[
		{"inferenceProfileId":"eu.anthropic.claude-opus-5-5","status":"ACTIVE","type":"SYSTEM_DEFINED","models":[
			{"modelArn":"arn:aws:bedrock:eu-central-1::foundation-model/anthropic.claude-opus-5-5"},{"modelArn":"arn:aws:bedrock:eu-central-2::foundation-model/anthropic.claude-opus-5-5"}]}]}`
	models = `{"modelSummaries":[{"modelId":"anthropic.claude-opus-5-5","modelLifecycle":{"status":"ACTIVE","endOfLifeTime":"2027-10-01T00:00:00Z"}},
		{"modelId":"vendor.new-model-1","modelLifecycle":{"status":"ACTIVE"}}]}`
	application = `{"inferenceProfileId":"x","type":"APPLICATION","status":"ACTIVE","models":[{"modelArn":"arn:aws:bedrock:us-west-2::foundation-model/anthropic.claude-opus-5-5"}]}`
	applied     = `{"Quotas":[{"QuotaName":"Global cross-region model inference tokens per minute for GPT-6.1 Sol","Value":5000000.0}],"NextToken":"more"}`
	moreApplied = `{"Quotas":[{"QuotaName":"Cross-region model inference tokens per minute for GPT-6.1 Sol","Value":1.0}]}`
	defaults    = `{"Quotas":[{"QuotaName":"Global cross-region model inference tokens per minute for GPT-6.1 Sol","Value":2000000.0},
		{"QuotaName":"Global cross-region model inference tokens per minute for Anthropic Claude Opus 5.5","Value":30000000.0}]}`
)

func newSource(t *testing.T) *aws.Source {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		answer := ""

		switch {
		case strings.HasPrefix(request.URL.Path, "/offers/v1.0/aws/") && strings.HasSuffix(request.URL.Path, "/current/us-east-1/index.json"):
			http.ServeFile(writer, request, "testdata/"+strings.Split(request.URL.Path, "/")[4]+".json")

			return
		case request.URL.Path == "/us-east-1/inference-profiles" && request.URL.Query().Get("nextToken") == "":
			answer = profiles
		case request.URL.Path == "/us-east-1/inference-profiles":
			answer = moreProfiles
		case request.URL.Path == "/us-east-1/foundation-models":
			answer = models
		case strings.HasSuffix(request.URL.Path, ":application-inference-profile/x"):
			answer = application
		case request.URL.Path == "/quotas/us-east-1/":
			answer = quotas(request)
		}

		if answer == "" || (answer != "" && request.Header.Get("Authorization") == "") {
			writer.WriteHeader(http.StatusForbidden)
		}

		_, _ = io.WriteString(writer, answer)
	}))
	t.Cleanup(server.Close)

	return aws.New(aws.WithPriceURL(server.URL), aws.WithAccountURLs(server.URL+"/%s", server.URL+"/quotas/%s"),
		aws.WithLogins(func(upstream, service string) credential.Login {
			if upstream == "public" {
				return nil
			}

			return credential.NewBearer(key(service))
		}))
}

func quotas(request *http.Request) string {
	var asked struct{ ServiceCode, NextToken string }

	_ = json.NewDecoder(request.Body).Decode(&asked)

	switch target := request.Header.Get("X-Amz-Target"); {
	case asked.ServiceCode != "bedrock" || request.Header.Get("Authorization") != "Bearer servicequotas":
		return ""
	case target == "ServiceQuotasV20190624.ListServiceQuotas" && asked.NextToken == "":
		return applied
	case target == "ServiceQuotasV20190624.ListServiceQuotas":
		return moreApplied
	default:
		return defaults
	}
}

func lookup(t *testing.T, question catalog.Question) catalog.Facts {
	t.Helper()

	question.Upstream.Type, question.Upstream.Region = config.UpstreamBedrock, "us-east-1"

	facts, lookupErr := newSource(t).Lookup(t.Context(), question)
	if lookupErr != nil {
		t.Fatal(lookupErr.Display())
	}

	return facts
}

// The price files are cut from the real ones of 2026-12-16 and 2026-12-11.
func TestPrices(t *testing.T) {
	t.Parallel()

	cases := []struct {
		model, scope             string
		want                     []float64
		above                    int64
		longInput                float64
		hasCacheRead, hasHourly1 bool
	}{
		{model: "claude-opus-5-5", scope: "global", want: []float64{4, 20, 0.2, 5, 8}, hasCacheRead: true, hasHourly1: true},
		{model: "claude-opus-5-5", scope: "us", want: []float64{4.4, 22, 0.22, 5.5, 8.8}, hasCacheRead: true, hasHourly1: true},
		{model: "claude-haiku-5-5", scope: "global", want: []float64{0.1, 0.5, 0.01, 0.125, 0.2}, above: 100_000, longInput: 0.5, hasCacheRead: true, hasHourly1: true},
		{model: "gpt-6.1-sol", scope: "global", want: []float64{2, 10, 0.1, 2.5}, above: 272_000, longInput: 4, hasCacheRead: true},
		{model: "kimi-k3", scope: "global", want: []float64{3, 15, 0.3, 3.75}, hasCacheRead: true},
		{model: "kimi-k3", scope: "us", want: []float64{3.3, 16.5, 0.33, 4.125}, hasCacheRead: true},
		{model: "minimax-m2.5", scope: "global", want: []float64{0.3, 1.2}},
	}

	for _, tc := range cases {
		price := lookup(t, catalog.Question{Name: "public", Model: tc.model, Upstream: config.Upstream{ProfileScope: tc.scope}}).Price

		got := []float64{*price.Input, *price.Output}
		for _, rate := range []*float64{price.CacheRead, price.CacheWrite, price.CacheWrite1h} {
			if rate != nil {
				got = append(got, *rate)
			}
		}

		if !slices.Equal(got, tc.want) || (price.CacheRead != nil) != tc.hasCacheRead || (price.CacheWrite1h != nil) != tc.hasHourly1 {
			t.Errorf("%s %s costs %v, want %v", tc.scope, tc.model, got, tc.want)
		}

		if (len(price.Tiers) > 0) != (tc.above > 0) || (tc.above > 0 && (price.Tiers[0].AboveInputTokens != tc.above || *price.Tiers[0].Input != tc.longInput)) {
			t.Errorf("%s %s has the tiers %+v", tc.scope, tc.model, price.Tiers)
		}
	}

	if price := lookup(t, catalog.Question{Name: "public", Model: "claude-opus-9"}).Price; price.Input != nil {
		t.Errorf("an unknown model costs %v", *price.Input)
	}
}

func TestIDs(t *testing.T) {
	t.Parallel()

	const custom = "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/x"

	cases := []struct {
		name, upstream, model, scope, id string
		wantID, wantRetires              string
		regions                          []string
		input                            float64
		noted                            bool
	}{
		{
			name: "global", upstream: "a", model: "claude-opus-5-5", scope: "global", wantID: "global.anthropic.claude-opus-5-5",
			wantRetires: "2027-10-01", regions: []string{"global", "us-east-1"}, input: 4,
		},
		{
			name: "eu reaches Zurich", upstream: "a", model: "claude-opus-5-5", scope: "eu", wantID: "eu.anthropic.claude-opus-5-5",
			wantRetires: "2027-10-01", regions: []string{"eu-central-1", "eu-central-2"}, input: 4.4,
		},
		{name: "no eu profile", upstream: "a", model: "gpt-6.1-sol", scope: "eu", wantID: "openai.gpt-6.1-sol", regions: []string{"us-east-1"}, input: 2.2, noted: true},
		{name: "no scope", upstream: "a", model: "claude-opus-5-5", wantID: "anthropic.claude-opus-5-5", wantRetires: "2027-10-01", regions: []string{"us-east-1"}, input: 4.4},
		{name: "own profile", upstream: "a", model: "claude-opus-5-5", id: custom, wantID: custom, wantRetires: "2027-09-22", regions: []string{"us-west-2"}, input: 4.4},
		{name: "misspelled profile", upstream: "a", model: "gpt-6.1-sol", id: "global.openai.gpt-6-1-sol", wantID: "openai.gpt-6.1-sol", input: 2, noted: true},
		{name: "new model", upstream: "a", model: "new-model-1", wantID: "vendor.new-model-1"},
		{name: "no login", upstream: "public", model: "claude-opus-5-5", scope: "eu", wantID: "eu.anthropic.claude-opus-5-5", wantRetires: "2027-09-22", input: 4.4, noted: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			facts := lookup(t, catalog.Question{Name: tc.upstream, Model: tc.model, ID: tc.id, Upstream: config.Upstream{ProfileScope: tc.scope}})
			if facts.ID != tc.wantID || facts.Retires != tc.wantRetires || !slices.Equal(facts.Regions, tc.regions) || (len(facts.Notes) > 0) != tc.noted {
				t.Errorf("facts = %+v", facts)
			}

			if tc.input != 0 && *facts.Price.Input != tc.input {
				t.Errorf("input costs %v, want %v", *facts.Price.Input, tc.input)
			}
		})
	}
}

func TestQuotas(t *testing.T) {
	t.Parallel()

	cases := []struct {
		model, origin string
		endpoint      string
		want, weight  int64
	}{
		{model: "gpt-6.1-sol", want: 5_000_000, origin: "aws service quotas", weight: 10},
		{model: "claude-opus-5-5", want: 30_000_000, origin: "aws service quotas, default", weight: 10},
		{model: "gpt-6.1-sol", endpoint: "mantle", weight: 10},
	}

	for _, tc := range cases {
		facts := lookup(t, catalog.Question{Name: "a", Model: tc.model, Upstream: config.Upstream{
			ProfileScope: "global", Quota: config.Quota{Source: "auto"}, Models: []config.UpstreamModel{{Model: tc.model, Endpoint: tc.endpoint}},
		}})

		if facts.Quota.TokensPerMinute != tc.want || facts.Quota.OutputWeight != tc.weight || facts.Origins[catalog.FieldTokens] != tc.origin {
			t.Errorf("%s: quota = %+v from %q", tc.model, facts.Quota, facts.Origins[catalog.FieldTokens])
		}
	}
}
