package catalog_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog"
)

// list is a source with fixed answers by model.
type list struct {
	name  string
	role  catalog.Role
	facts map[string]catalog.Facts
	err   humane.Error
	asked []catalog.Question
}

func (list *list) Name() string                      { return list.name }
func (list *list) Role(config.Upstream) catalog.Role { return list.role }

func (list *list) Lookup(_ context.Context, question catalog.Question) (catalog.Facts, humane.Error) {
	list.asked = append(list.asked, question)

	return list.facts[question.Model], list.err
}

func rates(input, output, cacheRead float64) config.Rates {
	return config.Rates{Input: &input, Output: &output, CacheRead: &cacheRead}
}

// everywhere routes every model to every upstream.
func everywhere(context.Context, string, string) bool { return true }

func settings(upstream config.Upstream, models ...string) *config.Config {
	settings := &config.Config{Upstreams: map[string]config.Upstream{"a": upstream}}
	for _, model := range models {
		settings.Models = append(settings.Models, config.Model{Name: model})
	}

	return settings
}

func resolve(t *testing.T, settings *config.Config, sources ...catalog.Source) (catalog.Entry, []catalog.Warning) {
	t.Helper()

	entries, warnings, resolveErr := catalog.New(sources, catalog.WithClock(func() time.Time { return time.Date(2026, 12, 17, 0, 0, 0, 0, time.UTC) })).
		Resolve(t.Context(), settings, everywhere)
	if resolveErr != nil {
		t.Fatal(resolveErr.Display())
	}

	if len(entries) != 1 {
		t.Fatalf("%d entries, want 1", len(entries))
	}

	return entries[0], warnings
}

// blocking returns the messages that must stop a lock file.
func blocking(warnings []catalog.Warning) string {
	var messages []string

	for _, warning := range warnings {
		if warning.Blocking {
			messages = append(messages, warning.Message)
		}
	}

	return strings.Join(messages, "\n")
}

func TestPrecedence(t *testing.T) {
	t.Parallel()

	own := &list{name: "own", role: catalog.RoleOwn, facts: map[string]catalog.Facts{"gpt-6-sol": {
		ID: "deployment", Price: config.Price{Rates: config.Rates{Input: new(2.0), Output: new(10.0)}, Tiers: []config.Tier{{AboveInputTokens: 10, Rates: rates(4, 15, 1)}}},
		Origins: map[string]string{catalog.FieldID: "own deployment"},
	}}}
	reference := &list{name: "reference", role: catalog.RoleReference, facts: map[string]catalog.Facts{"gpt-6-sol": {
		ID: "other/name", Price: config.Price{Rates: rates(3, 11, 0.5), Tiers: []config.Tier{{AboveInputTokens: 99}}}, Limits: config.Limits{ContextWindow: 1000}, Retires: "2026-12-18",
	}}}

	entry, warnings := resolve(t, settings(config.Upstream{Type: config.UpstreamFoundry, Models: []config.UpstreamModel{
		{Model: "gpt-6-sol", Price: config.Price{Rates: config.Rates{Output: new(9.0)}}, Limits: config.Limits{MaxOutput: 50}},
	}}, "gpt-6-sol"), reference, own)

	if *entry.Price.Input != 2 || *entry.Price.Output != 9 || *entry.Price.CacheRead != 0.5 || *entry.Public.Output != 10 || entry.Price.Tiers[0].AboveInputTokens != 10 {
		t.Errorf("price = %+v, public = %+v", entry.Price, entry.Public)
	}

	if entry.ID != "deployment" || entry.Limits != (config.Limits{ContextWindow: 1000, MaxOutput: 50}) || entry.Retires != "" {
		t.Errorf("entry = %+v", entry)
	}

	want := map[string]string{
		catalog.FieldID: "own deployment", catalog.FieldInput: "own", catalog.FieldOutput: catalog.OriginConfig, catalog.FieldCacheRead: "reference",
		catalog.FieldTiers: "own", catalog.FieldContextWindow: "reference", catalog.FieldMaxOutput: catalog.OriginConfig, catalog.FieldFormats: "documentation",
	}
	for field, origin := range want {
		if entry.Origins[field] != origin {
			t.Errorf("%s comes from %q, want %q", field, entry.Origins[field], origin)
		}
	}

	if reference.asked[0].ID != "deployment" || blocking(warnings) != "" {
		t.Errorf("the reference was asked %+v, warnings %+v", reference.asked, warnings)
	}
}

// A missing price never becomes 0, and only `price: free` runs without one.
func TestMissingPrice(t *testing.T) {
	t.Parallel()

	empty := &list{name: "empty", role: catalog.RoleOwn}
	upstream := config.Upstream{Type: config.UpstreamOracle}

	entry, warnings := resolve(t, settings(upstream, "qwen"), empty)
	if entry.Price.Input != nil || !strings.Contains(blocking(warnings), catalog.FieldInput) {
		t.Errorf("price = %+v, warnings %+v", entry.Price, warnings)
	}

	upstream.Models = []config.UpstreamModel{{Model: "qwen", Price: config.Price{Free: true}}}

	if entry, warnings = resolve(t, settings(upstream, "qwen"), empty); !entry.Price.Free || blocking(warnings) != "" {
		t.Errorf("price = %+v, warnings %+v", entry.Price, warnings)
	}
}

func TestHourlyCache(t *testing.T) {
	t.Parallel()

	public := rates(4, 20, 0.2)
	public.CacheWrite = new(5.0)
	tier := rates(8, 30, 0.4)
	tier.CacheWrite = new(10.0)

	source := &list{name: "reference", role: catalog.RoleReference, facts: map[string]catalog.Facts{
		"claude-opus-5-5": {Price: config.Price{Rates: public, Tiers: []config.Tier{{AboveInputTokens: 10, Rates: tier}}}},
	}}

	entry, warnings := resolve(t, settings(config.Upstream{Type: config.UpstreamAnthropic}, "claude-opus-5-5"), source)
	if *entry.Price.CacheWrite1h != 8 || *entry.Price.Tiers[0].CacheWrite1h != 16 || blocking(warnings) != "" {
		t.Errorf("price = %+v, warnings %+v", entry.Price, warnings)
	}

	if original := source.facts["claude-opus-5-5"].Price.Tiers[0]; original.CacheWrite1h != nil {
		t.Error("the source's own list was changed")
	}
}

func TestChecks(t *testing.T) {
	t.Parallel()

	priced := config.Price{Rates: rates(1, 2, 3)}
	cases := []struct {
		name     string
		upstream config.Upstream
		facts    catalog.Facts
		blocking string
		other    string
	}{
		{name: "inside the EU", upstream: config.Upstream{Type: config.UpstreamBedrock, Residency: "eu"}, facts: catalog.Facts{Regions: []string{"eu-central-1", "eu-west-3"}}},
		{
			name: "London and Zurich", upstream: config.Upstream{Type: config.UpstreamBedrock, Residency: "eu"},
			facts: catalog.Facts{Regions: []string{"eu-central-1", "eu-central-2", "eu-west-2"}}, blocking: "eu-central-2, eu-west-2",
		},
		{name: "global", upstream: config.Upstream{Type: config.UpstreamBedrock, Residency: "eu"}, facts: catalog.Facts{Regions: []string{"global"}}, blocking: "global"},
		{name: "unknown regions", upstream: config.Upstream{Type: config.UpstreamVercel, Residency: "eu"}, blocking: "doesn't say where"},
		{
			name: "no output weight", upstream: config.Upstream{Type: config.UpstreamBedrock, Quota: config.Quota{Source: "auto"}},
			facts: catalog.Facts{Quota: config.ModelQuota{TokensPerMinute: 5}}, blocking: "outputWeight",
		},
		{
			name: "application profile", upstream: config.Upstream{Type: config.UpstreamBedrock},
			facts: catalog.Facts{ID: "arn:aws:bedrock:us-east-1:123456789012:application-inference-profile/x"}, blocking: "refuses application inference profiles",
		},
		{name: "retires soon", upstream: config.Upstream{Type: config.UpstreamBedrock}, facts: catalog.Facts{Retires: "2027-02-12"}, other: "2027-02-12"},
		{name: "retires later", upstream: config.Upstream{Type: config.UpstreamBedrock}, facts: catalog.Facts{Retires: "2027-06-12"}},
		{name: "note", upstream: config.Upstream{Type: config.UpstreamBedrock}, facts: catalog.Facts{Notes: []string{"look"}}, other: "look"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tc.facts.Price = priced

			_, warnings := resolve(t, settings(tc.upstream, "gpt-6-sol"), &list{name: "own", role: catalog.RoleOwn, facts: map[string]catalog.Facts{"gpt-6-sol": tc.facts}})
			if got := blocking(warnings); (tc.blocking == "") != (got == "") || !strings.Contains(got, tc.blocking) {
				t.Errorf("blocking = %q, want %q", got, tc.blocking)
			}

			if tc.other != "" && !slices.ContainsFunc(warnings, func(warning catalog.Warning) bool { return strings.Contains(warning.Message, tc.other) }) {
				t.Errorf("warnings = %+v, want %q", warnings, tc.other)
			}

			if tc.other == "" && tc.blocking == "" && len(warnings) > 0 {
				t.Errorf("warnings = %+v", warnings)
			}
		})
	}
}

func TestRoutes(t *testing.T) {
	t.Parallel()

	loaded := &config.Config{
		Upstreams: map[string]config.Upstream{"b": {Type: config.UpstreamBedrock}, "a": {Type: config.UpstreamFoundry}, "c": {Type: config.UpstreamVercel}},
		Models:    []config.Model{{Name: "gpt-6-sol"}, {Name: "kimi-k3"}, {Name: "auto", Auto: &config.AutoModel{}}},
	}

	// GPT runs at `b` and `a`, and at `c` for one group. Everything else
	// runs at `c`.
	routed := func(_ context.Context, model, upstream string) bool {
		return upstream == "c" || strings.HasPrefix(model, "gpt-")
	}

	failing := &list{name: "broken", role: catalog.RoleOwn, err: humane.New("It is down.", "Wait.")}

	entries, warnings, resolveErr := catalog.Resolve(t.Context(), loaded, routed, failing)
	if resolveErr != nil {
		t.Fatal(resolveErr.Display())
	}

	got := make([]string, 0, len(entries))
	for _, entry := range entries {
		got = append(got, entry.Upstream+" "+entry.Model)
	}

	if want := []string{"a gpt-6-sol", "b gpt-6-sol", "c gpt-6-sol", "c kimi-k3"}; !slices.Equal(got, want) {
		t.Errorf("entries = %v, want %v", got, want)
	}

	if !slices.ContainsFunc(warnings, func(warning catalog.Warning) bool { return strings.Contains(warning.Message, "broken") }) {
		t.Error("the broken source wasn't reported")
	}
}

func TestPerMillion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		amount string
		tokens int64
		want   *float64
	}{
		{amount: "0.000000042", tokens: 1, want: new(0.042)},
		{amount: "4.0000000000", tokens: 1_000_000, want: new(4.0)},
		{amount: "0.0000330000", tokens: 1000, want: new(0.033)},
		{amount: "3e-05", tokens: 1000, want: new(0.03)},
		{amount: "0", tokens: 1, want: new(float64)},
		{amount: "", tokens: 1},
		{amount: "-1", tokens: 1},
		{amount: "1", tokens: 0},
		{amount: "varies", tokens: 1},
	}

	for _, tc := range cases {
		got := catalog.PerMillion(tc.amount, tc.tokens)
		if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
			t.Errorf("PerMillion(%q, %d) is wrong", tc.amount, tc.tokens)
		}
	}
}
