package survey_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/survey"
)

const (
	access = `policy test.access: GatewayAccess@1

when "ci" not in user.groups {
  models(reason: everyone, names: ["*"], except: ["claude-fable-*"])
}

when "engineering" in user.groups {
  models(reason: engineers, names: ["claude-fable-*"])
}
`

	models = `policy test.models: GatewayModel@1

match model.name {
  "best" => serve(reason: short_name, as: "claude-opus-5-5")
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry")])
  like "gpt-*" => route(reason: fill_the_quota, via: [Step(upstream: "bedrock", until: 60), Step(upstream: "foundry")])
}
`

	budgets = `policy test.budget: GatewayBudget@1

when "engineering" in user.groups {
  limit(reason: engineering_plan, budget: "weekly", dollars: 600)
}
`
)

func settings() *config.Config {
	listed := []config.UpstreamModel{
		{Model: "claude-opus-5-5", Formats: []string{"messages"}},
		{Model: "claude-fable-5-2", Formats: []string{"messages"}},
		{Model: "gpt-6.1-sol", Formats: []string{"responses"}, Quota: config.ModelQuota{TokensPerMinute: 1000}},
	}

	return &config.Config{
		Upstreams: map[string]config.Upstream{
			"bedrock": {Models: listed, Quota: config.Quota{Source: "auto", NewSessionsUntil: 80, RunningSessionsUntil: 95}},
			"foundry": {Models: listed},
		},
		Sealing: config.Sealing{Keys: []config.SealingKey{{ID: "k1"}}},
		Models:  []config.Model{{Name: "claude-opus-5-5"}, {Name: "claude-fable-5-2"}, {Name: "gpt-6.1-sol"}, {Name: "best"}},
		Budgets: []config.Budget{{Name: "weekly"}},
	}
}

// A tree that fits its configuration has nothing to report, and the report
// always says what a survey can't see.
func TestCheckFindsNothingInATreeThatFits(t *testing.T) {
	t.Parallel()

	report := survey.New(settings(), policytest.Set(t, access, models, budgets, policytest.AnyFormat), nil).Check(t.Context())
	if len(report.Problems) != 0 || len(report.Warnings) != 0 || report.Note != survey.Note || report.Note == "" {
		t.Errorf("problems %q, warnings %q, note %q", report.Problems, report.Warnings, report.Note)
	}
}

func TestCheck(t *testing.T) {
	t.Parallel()

	replace := func(source, old, next string) string {
		if !strings.Contains(source, old) {
			t.Fatalf("the policy has no %q", old)
		}

		return strings.Replace(source, old, next, 1)
	}

	cases := []struct {
		name    string
		sources []string
		change  func(settings *config.Config)
		// groups are the groups to ask for beyond the ones that are found.
		groups []string
		// problem and warning are parts of one sentence each that the
		// report has to have.
		problem, warning string
	}{
		{
			name: "a rule grants a name that fits no model", warning: "a.sigil:8 names \"claude-fabel-*\", which fits no model of the configuration",
			sources: []string{replace(access, `names: ["claude-fable-*"])`, `names: ["claude-fabel-*"])`), models, budgets, policytest.AnyFormat},
		},
		{
			name: "a rule leaves out a name that fits no model", warning: "a.sigil:4 names \"claude-fabel-*\", which fits no model of the configuration",
			sources: []string{replace(access, `except: ["claude-fable-*"]`, `except: ["claude-fabel-*"]`), models, budgets, policytest.AnyFormat},
		},
		{
			name: "a rule grants a malformed pattern", problem: "a.sigil:8 names the malformed pattern \"claude-**-[\"",
			sources: []string{replace(access, `names: ["claude-fable-*"])`, `names: ["claude-**-["])`), models, budgets, policytest.AnyFormat},
		},
		{
			name: "a rule grants an MCP server nobody configured", warning: "a.sigil:5 names \"dcos\", which fits no MCP server of the configuration",
			sources: []string{replace(access, "except: [\"claude-fable-*\"])", "except: [\"claude-fable-*\"])\n  servers(reason: everyone, names: [\"docs\", \"dcos\"])"), models, budgets, policytest.AnyFormat},
			change:  func(settings *config.Config) { settings.MCP.Servers = map[string]config.MCPServer{"docs": {}} },
		},
		{
			name: "a rule routes to an upstream nobody configured", problem: "b.sigil:5 routes \"claude-opus-5-5\" to the upstream \"bedrok\", which is not in `upstreams`",
			sources: []string{access, replace(models, `Step(upstream: "bedrock"), Step`, `Step(upstream: "bedrok"), Step`), budgets, policytest.AnyFormat},
		},
		{
			name: "a rule answers a name with a model nobody lists", problem: "b.sigil:4 answers \"best\" with \"claude-opus-9\", which is not in `models`",
			sources: []string{access, replace(models, `as: "claude-opus-5-5"`, `as: "claude-opus-9"`), budgets, policytest.AnyFormat},
		},
		{
			// `best` is in the inventory, and `better` is a name its
			// chain passes through, so both are tried.
			name: "names that stand for each other", problem: "b.sigil:4 closes a loop of names, so a request for \"better\" is refused: better → best → better",
			sources: []string{access, replace(models, `as: "claude-opus-5-5")`, "as: \"better\")\n  \"better\" => serve(reason: mistake, as: \"best\")"), budgets, policytest.AnyFormat},
		},
		{
			name: "and the same loop from the name of the inventory", problem: "b.sigil:5 closes a loop of names, so a request for \"best\" is refused: best → better → best",
			sources: []string{access, replace(models, `as: "claude-opus-5-5")`, "as: \"better\")\n  \"better\" => serve(reason: mistake, as: \"best\")"), budgets, policytest.AnyFormat},
		},
		{
			name: "a chain of five names", problem: "b.sigil:7 makes a chain of more than 4 names, so a request for \"best\" is refused: best → n2 → n3 → n4 → claude-opus-5-5",
			sources: []string{access, replace(models, `as: "claude-opus-5-5")`, "as: \"n2\")\n  \"n2\" => serve(reason: step, as: \"n3\")\n  \"n3\" => serve(reason: step, as: \"n4\")\n  \"n4\" => serve(reason: step, as: \"claude-opus-5-5\")"), budgets, policytest.AnyFormat},
		},
		{
			name: "a share of a quota above all of it", problem: "fills the upstream \"bedrock\" until 160 percent",
			sources: []string{access, replace(models, "until: 60", "until: 160"), budgets, policytest.AnyFormat},
		},
		{
			name: "a share at an upstream without a quota", warning: "that upstream has no `quota`",
			sources: []string{access, replace(models, `Step(upstream: "foundry")])
}`, `Step(upstream: "foundry", until: 50)])
}`), budgets, policytest.AnyFormat},
		},
		{
			name: "two upstreams and no key to seal with", problem: "Add a key to `sealing.keys`",
			sources: []string{access, models, budgets, policytest.AnyFormat},
			change:  func(settings *config.Config) { settings.Sealing = config.Sealing{} },
		},
		{
			name: "a rule limits a budget nobody defined", problem: "c.sigil:4 limits the budget \"monthly\", which is not in `budgets`",
			sources: []string{access, models, replace(budgets, `"weekly"`, `"monthly"`), policytest.AnyFormat},
		},
		{
			name: "a budget without a limit for anybody", warning: "Budget \"weekly\" limits nobody who was asked for",
			sources: []string{access, models, policytest.AnyFormat},
		},
		{
			name: "a model no rule routes", warning: "No rule routes the model \"mystery-1\"",
			sources: []string{access, models, budgets, policytest.AnyFormat},
			change: func(settings *config.Config) {
				settings.Models = append(settings.Models, config.Model{Name: "mystery-1"})
			},
		},
		{
			name: "no policy about translation", warning: "There is no policy of the kind `GatewayTranslation`",
			sources: []string{access, models, budgets},
		},
		{
			name: "a format that reaches no upstream", warning: "A request for \"claude-opus-5-5\" in the format messages or responses or chat reaches no upstream of the rule at b.sigil:5",
			sources: []string{access, models, budgets, "policy test.translation: GatewayTranslation@1\n\nwhen from == to and model.name like \"gpt-*\" {\n  pass(reason: same_format)\n}\n"},
		},
		{
			name: "a server no rule grants to anybody", warning: "No rule grants the MCP server \"deploy\" to anybody who was asked for, so they can't use it.",
			sources: []string{replace(access, "except: [\"claude-fable-*\"])", "except: [\"claude-fable-*\"])\n  servers(reason: everyone, names: [\"docs\"])"), models, budgets, policytest.AnyFormat},
			change: func(settings *config.Config) {
				settings.MCP.Servers = map[string]config.MCPServer{"docs": {}, "deploy": {}}
			},
		},
		{
			name: "a rule for a server that signs in another way", problem: "configured for `auth: service`. Calls of the group sre to it would be refused",
			sources: []string{access, models, budgets, policytest.AnyFormat,
				"policy test.server: GatewayServerRoute@1\n\nwhen server.name == \"docs\" and \"sre\" in user.groups {\n  via(reason: mistake, auth: \"user\")\n}\n"},
			change: func(settings *config.Config) {
				settings.MCP.Servers = map[string]config.MCPServer{"docs": {Auth: config.MCPAuthService}}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			configured := settings()
			if tc.change != nil {
				tc.change(configured)
			}

			report := survey.New(configured, policytest.Set(t, tc.sources...), tc.groups).Check(t.Context())

			if tc.problem != "" && !has(report.Problems, tc.problem) {
				t.Errorf("no problem with %q in %q", tc.problem, report.Problems)
			}

			if tc.warning != "" && !has(report.Warnings, tc.warning) {
				t.Errorf("no warning with %q in %q", tc.warning, report.Warnings)
			}

			if tc.problem == "" && len(report.Problems) != 0 {
				t.Errorf("problems where a warning was expected: %q", report.Problems)
			}
		})
	}
}

func has(sentences []string, part string) bool {
	return slices.ContainsFunc(sentences, func(sentence string) bool { return strings.Contains(sentence, part) })
}

// The survey asks for a person without groups and for one person of every
// group it knows: the given ones, the ones of the configuration, and the
// ones the rules test.
func TestWhoIsAskedFor(t *testing.T) {
	t.Parallel()

	configured := settings()
	configured.Auth.AdminGroups = []string{"platform"}

	asked := survey.New(configured, policytest.Set(t, access, models, budgets, policytest.AnyFormat), []string{"sales"})

	if got := strings.Join(asked.Groups(), " "); got != "ci engineering platform sales" {
		t.Errorf("groups = %q", got)
	}

	if people := asked.People(); len(people) != 5 || len(people[0].Groups) != 0 {
		t.Errorf("people = %+v, want a person without groups and four more", people)
	}

	audience := asked.Audience(t.Context())

	cases := []struct {
		model    string
		everyone bool
		groups   string
	}{
		// Everybody but the pipelines.
		{model: "claude-opus-5-5", everyone: true, groups: "engineering platform sales"},
		{model: "claude-fable-5-2", groups: "engineering"},
		{model: "nothing-1", everyone: true, groups: "engineering platform sales"},
	}

	for _, tc := range cases {
		if everyone, groups := audience.Of(tc.model); everyone != tc.everyone || strings.Join(groups, " ") != tc.groups {
			t.Errorf("%s: everyone %t and %v, want %t and %s", tc.model, everyone, groups, tc.everyone, tc.groups)
		}
	}

	if got := strings.Join(asked.Gives(t.Context(), "engineering"), ", "); got != "access a.sigil:8, budget c.sigil:4" {
		t.Errorf("engineering gets %q", got)
	}

	if got := asked.Gives(t.Context(), "sales"); len(got) != 0 {
		t.Errorf("sales gets %q, want nothing beyond everybody's", got)
	}

	if got := strings.Join(asked.Upstreams(t.Context(), "gpt-6.1-sol"), " "); got != "bedrock foundry" {
		t.Errorf("upstreams of gpt-6.1-sol = %q", got)
	}

	if !asked.Routed(t.Context(), "claude-opus-5-5", "foundry") || asked.Routed(t.Context(), "claude-opus-5-5", "vertex") {
		t.Error("Routed disagrees with the rule for claude-*")
	}

	if got := strings.Join(asked.Names(t.Context(), "claude-opus-5-5"), " "); got != "best" {
		t.Errorf("names of claude-opus-5-5 = %q", got)
	}
}
