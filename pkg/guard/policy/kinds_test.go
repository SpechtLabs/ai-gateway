package policy_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// compiled returns the set of one or more sources, each a file of its own.
func compiled(t *testing.T, sources ...string) *policy.Set {
	t.Helper()

	files := fstest.MapFS{}
	for index, source := range sources {
		files[string(rune('a'+index))+".sigil"] = &fstest.MapFile{Data: []byte(source)}
	}

	set, compileErr := policy.Compile(files)
	if compileErr != nil {
		t.Fatal(compileErr.Display())
	}

	return set
}

const accessRules = `policy gateway.access: GatewayAccess@1

when "ci" not in user.groups {
  models(reason: everyone, groups: ["general"])
  servers(reason: everyone, groups: ["common"])
}

when "engineering" in user.groups {
  models(reason: engineering_builds_with_it, groups: ["general", "fable"])
}

when "sre" in user.groups {
  servers(reason: on_call, groups: ["production"])
}

when user.id == "github-actions:example-org/code-review" or user.name == "eva@example.com" {
  models(reason: review_pipeline, groups: ["sonnet"])
}
`

func TestAccess(t *testing.T) {
	t.Parallel()

	set := compiled(t, accessRules)

	cases := []struct {
		name    string
		user    policy.User
		models  []string
		servers []string
	}{
		{name: "everyone", user: policy.User{ID: "corp:max"}, models: []string{"general everyone a.sigil:4"}, servers: []string{"common everyone a.sigil:5"}},
		{
			name: "a group adds to it", user: policy.User{ID: "corp:eva", Groups: []string{"engineering", "sre"}},
			models:  []string{"general everyone a.sigil:4", "general engineering_builds_with_it a.sigil:9", "fable engineering_builds_with_it a.sigil:9"},
			servers: []string{"common everyone a.sigil:5", "production on_call a.sigil:13"},
		},
		{name: "a group that gets nothing", user: policy.User{ID: "github-actions:example-org/other", Groups: []string{"ci"}}},
		{name: "a single machine", user: policy.User{ID: "github-actions:example-org/code-review", Groups: []string{"ci"}}, models: []string{"sonnet review_pipeline a.sigil:17"}},
		{
			name: "a person by sign-in name", user: policy.User{ID: "corp:123", Name: "eva@example.com"},
			models: []string{"general everyone a.sigil:4", "sonnet review_pipeline a.sigil:17"}, servers: []string{"common everyone a.sigil:5"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			access, accessErr := set.Access(t.Context(), policy.AccessInput{User: tc.user})
			if accessErr != nil {
				t.Fatal(accessErr.Display())
			}

			if got := grants(access.Models); !slices.Equal(got, tc.models) {
				t.Errorf("models = %q, want %q", got, tc.models)
			}

			if got := grants(access.Servers); !slices.Equal(got, tc.servers) {
				t.Errorf("servers = %q, want %q", got, tc.servers)
			}
		})
	}
}

func grants(found []policy.Grant) []string {
	lines := make([]string, 0, len(found))
	for _, grant := range found {
		lines = append(lines, grant.Group+" "+grant.Reason+" "+grant.Rule)
	}

	return lines
}

func TestAccessWithoutPolicies(t *testing.T) {
	t.Parallel()

	for name, set := range map[string]*policy.Set{"none": nil, "zero": {}, "other kinds": compiled(t, "policy r: GatewayRequest@1\n")} {
		access, accessErr := set.Access(t.Context(), policy.AccessInput{User: policy.User{ID: "corp:eva"}})
		if accessErr != nil || len(access.Models)+len(access.Servers) != 0 {
			t.Errorf("%s: Access = %+v, %v, want nothing", name, access, accessErr)
		}
	}
}

const modelRules = `policy gateway.models: GatewayModel@1

let zdr = [Step(upstream: "bedrock-zdr")]
let claude = [Step(upstream: "bedrock"), Step(upstream: "foundry-claude")]
let gpt = [Step(upstream: "bedrock", until: 80), Step(upstream: "foundry-gpt")]

match model.name {
  "claude-opus-latest" if "platform" in user.groups => serve(reason: preview_for_platform, as: "claude-opus-5-7")
  "claude-opus-latest" => serve(reason: current_release, as: "claude-opus-5-6")
  "claude-opus-4-5" => serve(reason: retired, as: "claude-opus-latest")
  "loop-a" => serve(reason: loops, as: "loop-b")
  "loop-b" => serve(reason: loops, as: "loop-a")
  "deep-1" => serve(reason: deep, as: "deep-2")
  "deep-2" => serve(reason: deep, as: "deep-3")
  "deep-3" => serve(reason: deep, as: "deep-4")
  "deep-4" => serve(reason: deep, as: "deep-5")
  like "claude-fable-*" => route(reason: must_not_be_stored, via: zdr, retention: none)
  like "claude-*" => route(reason: bedrock_first, via: claude)
  like "gpt-*" => route(reason: fill_bedrock_quota, via: gpt)
}

when "eu-only" in user.groups {
  require(reason: eu_contract, residency: "eu")
}

when "restricted" in model.groups {
  require(reason: checked_with_the_provider, retention: efs, allow: ["new_tool_*"])
}
`

func TestModel(t *testing.T) {
	t.Parallel()

	set := compiled(t, modelRules)
	groups := func(model string) []string {
		if strings.HasPrefix(model, "claude-fable-") || model == "claude-opus-5-7" {
			return []string{"restricted"}
		}

		return nil
	}

	cases := []struct {
		name      string
		user      policy.User
		model     string
		want      string // model, steps, reason and rule
		chain     string
		retention policy.Retention
		residency []string
		allowed   []string
		problem   string
	}{
		{name: "a family", model: "claude-sonnet-5-5", want: "claude-sonnet-5-5 bedrock,foundry-claude bedrock_first a.sigil:18", retention: policy.RetentionStandard},
		{name: "the first arm that fits", model: "claude-fable-5-2", want: "claude-fable-5-2 bedrock-zdr must_not_be_stored a.sigil:17", retention: policy.RetentionNone, allowed: []string{"new_tool_*"}},
		{name: "a share of a quota", model: "gpt-6.1-sol", want: "gpt-6.1-sol bedrock<80,foundry-gpt fill_bedrock_quota a.sigil:19", retention: policy.RetentionStandard},
		{name: "no rule", model: "grok-4.7", want: "grok-4.7 - - -", retention: policy.RetentionStandard},
		{
			name: "a requirement for a person", model: "claude-sonnet-5-5", user: policy.User{Groups: []string{"eu-only"}},
			want: "claude-sonnet-5-5 bedrock,foundry-claude bedrock_first a.sigil:18", retention: policy.RetentionStandard, residency: []string{"eu"},
		},
		{
			name: "a name that stands for another", model: "claude-opus-latest",
			want: "claude-opus-5-6 bedrock,foundry-claude bedrock_first a.sigil:18", chain: "claude-opus-latest current_release a.sigil:9", retention: policy.RetentionStandard,
		},
		{
			name: "the name depends on the person, and the requirement on the model that answers", model: "claude-opus-latest", user: policy.User{Groups: []string{"platform"}},
			want: "claude-opus-5-7 bedrock,foundry-claude bedrock_first a.sigil:18", chain: "claude-opus-latest preview_for_platform a.sigil:8",
			retention: policy.RetentionEFS, allowed: []string{"new_tool_*"},
		},
		{
			name: "a chain of three", model: "claude-opus-4-5",
			want:  "claude-opus-5-6 bedrock,foundry-claude bedrock_first a.sigil:18",
			chain: "claude-opus-4-5 retired a.sigil:10, claude-opus-latest current_release a.sigil:9", retention: policy.RetentionStandard,
		},
		{name: "a chain that comes back", model: "loop-a", problem: `The model name "loop-a" stands for itself: loop-a → loop-b → loop-a.`},
		{name: "a chain that is too long", model: "deep-1", problem: `The model name "deep-1" passes through more than 4 names: deep-1 → deep-2 → deep-3 → deep-4 → deep-5.`},
		{name: "four names are fine", model: "deep-2", want: "deep-5 - - -", chain: "deep-2 deep a.sigil:14, deep-3 deep a.sigil:15, deep-4 deep a.sigil:16", retention: policy.RetentionStandard},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			plan, planErr := set.Model(t.Context(), tc.user, tc.model, groups)
			if tc.problem != "" {
				if planErr == nil || planErr.Error() != tc.problem || plan.Routed {
					t.Fatalf("Model = %+v, %v, want the problem %q", plan, planErr, tc.problem)
				}

				return
			}

			if planErr != nil {
				t.Fatal(planErr.Display())
			}

			if got := planLine(plan); got != tc.want {
				t.Errorf("plan = %q, want %q", got, tc.want)
			}

			var hops []string
			for _, hop := range plan.Chain {
				hops = append(hops, hop.Name+" "+hop.Reason+" "+hop.Rule)
			}

			if got := strings.Join(hops, ", "); got != tc.chain {
				t.Errorf("chain = %q, want %q", got, tc.chain)
			}

			if plan.Retention() != tc.retention || !reflect.DeepEqual(plan.Residency(), tc.residency) || !reflect.DeepEqual(plan.Allowed(), tc.allowed) {
				t.Errorf("requires %q, %q, %q, want %q, %q, %q", plan.Retention(), plan.Residency(), plan.Allowed(), tc.retention, tc.residency, tc.allowed)
			}
		})
	}
}

func planLine(plan policy.Plan) string {
	if !plan.Routed {
		return plan.Model + " - - -"
	}

	steps := make([]string, 0, len(plan.Steps))
	for _, step := range plan.Steps {
		name := step.Upstream
		if step.Until != nil {
			name += "<" + string(rune('0'+*step.Until/10)) + string(rune('0'+*step.Until%10))
		}

		steps = append(steps, name)
	}

	return plan.Model + " " + strings.Join(steps, ",") + " " + plan.Reason + " " + plan.Rule
}

func TestModelRulesThatDisagree(t *testing.T) {
	t.Parallel()

	const (
		first  = "policy base: GatewayModel@1\nmatch model.name {\n  like \"claude-*\" => route(reason: bedrock_first, via: [Step(upstream: \"bedrock\")])\n}\n"
		same   = "policy extra: GatewayModel@1\nwhen model.name == \"claude-x\" {\n  route(reason: also, via: [Step(upstream: \"bedrock\")])\n}\n"
		other  = "policy extra: GatewayModel@1\nwhen model.name == \"claude-x\" {\n  route(reason: elsewhere, via: [Step(upstream: \"foundry\")])\n}\n"
		served = "policy extra: GatewayModel@1\nwhen model.name == \"claude-x\" {\n  serve(reason: renamed, as: \"claude-y\")\n}\n"
	)

	none := func(string) []string { return nil }

	if plan, planErr := compiled(t, first, same).Model(t.Context(), policy.User{}, "claude-x", none); planErr != nil || !plan.Routed {
		t.Errorf("two rules that agree: %+v, %v", plan, planErr)
	}

	for name, second := range map[string]string{"another route": other, "a route and a name": served} {
		plan, planErr := compiled(t, first, second).Model(t.Context(), policy.User{}, "claude-x", none)
		if planErr == nil || plan.Routed || !strings.Contains(planErr.Error(), `More than one rule answers the model "claude-x": a.sigil:3, b.sigil:3.`) {
			t.Errorf("%s: %+v, %v, want a refusal that names both rules", name, plan, planErr)
		}
	}
}

const translationRules = `policy gateway.translate: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}

when from == responses and to == messages {
  translate(reason: claude_speaks_messages, with: responses_to_messages)
}

when from == chat and to != chat {
  translate(reason: wrong_everywhere, with: chat_to_messages)
}

when to == messages and client.name == "codex" {
  drop(reason: bedrock_rejects_it, params: ["parallel_tool_calls"])
}

when model.name like "gpt-5*" and upstream == "bedrock" {
  drop(reason: not_on_bedrock, params: ["tool_choice", "reasoning.effort"])
}

when from == systemone and to == messages {
  pass(reason: wrong)
}
`

func TestTranslation(t *testing.T) {
	t.Parallel()

	set := compiled(t, translationRules)

	cases := []struct {
		name    string
		input   policy.TranslationInput
		want    string
		params  []string
		problem string
	}{
		{name: "the same format", input: policy.TranslationInput{From: protocol.FormatMessages, To: protocol.FormatMessages}, want: "same_format a.sigil:4"},
		{name: "a pair with a rule", input: policy.TranslationInput{From: protocol.FormatResponses, To: protocol.FormatMessages}, want: "claude_speaks_messages a.sigil:8"},
		{name: "a pair without a rule", input: policy.TranslationInput{From: protocol.FormatMessages, To: protocol.FormatResponses}, want: "refused"},
		{
			name: "parameters for a client", input: policy.TranslationInput{From: protocol.FormatResponses, To: protocol.FormatMessages, Client: policy.Client{Name: "codex"}},
			want: "claude_speaks_messages a.sigil:8", params: []string{"parallel_tool_calls"},
		},
		{
			name:  "parameters for a model at an upstream",
			input: policy.TranslationInput{From: protocol.FormatResponses, To: protocol.FormatResponses, Model: policy.Model{Name: "gpt-5.6-luna"}, Upstream: "bedrock"},
			want:  "same_format a.sigil:4", params: []string{"tool_choice", "reasoning.effort"},
		},
		{name: "the fitting translation", input: policy.TranslationInput{From: protocol.FormatChat, To: protocol.FormatMessages}, want: "wrong_everywhere a.sigil:12"},
		{
			name: "a translation for other formats", input: policy.TranslationInput{From: protocol.FormatChat, To: protocol.FormatResponses},
			problem: `The rule at a.sigil:12 translates "chat" to "responses" with "chat to messages", which is for other formats.`,
		},
		{
			name: "a pass between two formats", input: policy.TranslationInput{From: protocol.FormatSystemOne, To: protocol.FormatMessages},
			problem: `The rule at a.sigil:24 passes a request from "systemone" to "messages", which are different formats.`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			translation, translationErr := set.Translation(t.Context(), tc.input)
			if tc.problem != "" {
				if translationErr == nil || translationErr.Error() != tc.problem || translation.Allowed {
					t.Fatalf("Translation = %+v, %v, want the problem %q", translation, translationErr, tc.problem)
				}

				return
			}

			if translationErr != nil {
				t.Fatal(translationErr.Display())
			}

			got := "refused"
			if translation.Allowed {
				got = translation.Reason + " " + translation.Rule
			}

			if got != tc.want || !reflect.DeepEqual(translation.Params(), tc.params) {
				t.Errorf("Translation = %q with %q, want %q with %q", got, translation.Params(), tc.want, tc.params)
			}
		})
	}
}

func TestServer(t *testing.T) {
	t.Parallel()

	set := compiled(t, `policy gateway.mcp: GatewayServerRoute@1

when server.name == "deploy" and "sre" in user.groups {
  via(reason: on_behalf, auth: "exchange", audience: "api://deploy")
}

when server.name == "deploy" and "admins" in user.groups {
  via(reason: break_glass, auth: "service")
}
`)

	cases := []struct {
		name    string
		input   policy.ServerInput
		want    policy.ServerRoute
		refused bool
	}{
		{name: "no rule", input: policy.ServerInput{Server: policy.Server{Name: "docs", Auth: "service"}}},
		{
			name: "a rule for a group", input: policy.ServerInput{User: policy.User{Groups: []string{"sre"}}, Server: policy.Server{Name: "deploy"}},
			want: policy.ServerRoute{Ruled: true, Auth: "exchange", Audience: "api://deploy", Reason: "on_behalf", Rule: "a.sigil:4"},
		},
		{name: "two rules that disagree", input: policy.ServerInput{User: policy.User{Groups: []string{"sre", "admins"}}, Server: policy.Server{Name: "deploy"}}, refused: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			route, routeErr := set.Server(t.Context(), tc.input)
			if (routeErr != nil) != tc.refused || route != tc.want {
				t.Errorf("Server = %+v, %v, want %+v, refused %t", route, routeErr, tc.want, tc.refused)
			}
		})
	}
}

func TestBudgets(t *testing.T) {
	t.Parallel()

	set := compiled(t, `policy gateway.budget: GatewayBudget@1

when "engineering" in user.groups {
  limit(reason: engineering_plan, budget: "weekly", dollars: 600)
}

when user.id == "entra:123" {
  limit(reason: research_project, budget: "weekly", dollars: 5000)
}

when "ci" in user.groups {
  unlimited(reason: pipelines_run_long, budget: "session")
}
`)

	limits, limitsErr := set.Budgets(t.Context(), policy.BudgetInput{User: policy.User{ID: "entra:123", Groups: []string{"engineering", "ci"}}})
	if limitsErr != nil {
		t.Fatal(limitsErr.Display())
	}

	want := []policy.BudgetLimit{
		{Budget: "weekly", Dollars: 600, Reason: "engineering_plan", Rule: "a.sigil:4"},
		{Budget: "weekly", Dollars: 5000, Reason: "research_project", Rule: "a.sigil:8"},
		{Budget: "session", Unlimited: true, Reason: "pipelines_run_long", Rule: "a.sigil:12"},
	}
	if !reflect.DeepEqual(limits, want) {
		t.Errorf("Budgets = %+v, want %+v", limits, want)
	}

	if none, noneErr := set.Budgets(t.Context(), policy.BudgetInput{User: policy.User{ID: "corp:max"}}); noneErr != nil || len(none) != 0 {
		t.Errorf("Budgets = %+v, %v, want none", none, noneErr)
	}
}

// A mistake in one kind keeps that kind's policies and replaces the others.
func TestLoadKeepsTheKindThatIsBroken(t *testing.T) {
	t.Parallel()

	directory := t.TempDir()
	write := func(name, content string) {
		t.Helper()

		if writeErr := os.WriteFile(filepath.Join(directory, name), []byte(content), 0o600); writeErr != nil {
			t.Fatal(writeErr)
		}
	}
	firstGroup := func(engine *policy.Engine) string {
		access, _ := engine.Current().Access(t.Context(), policy.AccessInput{})
		if len(access.Models) == 0 {
			return ""
		}

		return access.Models[0].Group
	}
	routed := func(engine *policy.Engine) bool {
		plan, _ := engine.Current().Model(t.Context(), policy.User{}, "m", func(string) []string { return nil })

		return plan.Routed
	}

	engine := policy.New()

	write("access.sigil", "policy a: GatewayAccess@1\nwhen true { models(reason: everyone, groups: [\"one\"]) }\n")
	write("models.sigil", "policy m: GatewayModel@1\nwhen true { route(reason: only, via: [Step(upstream: \"u\")]) }\nwhen")

	if loadErr := engine.Load(directory); loadErr == nil || engine.Version() != "" {
		t.Fatalf("the first load with a broken kind: %v, version %q, want an error and nothing loaded", loadErr, engine.Version())
	}

	write("models.sigil", "policy m: GatewayModel@1\nwhen true { route(reason: only, via: [Step(upstream: \"u\")]) }\n")

	if loadErr := engine.Load(directory); loadErr != nil || firstGroup(engine) != "one" || !routed(engine) {
		t.Fatalf("a valid load: %v", loadErr)
	}

	write("access.sigil", "policy a: GatewayAccess@1\nwhen true { models(reason: everyone, groups: [\"two\"]) }\n")
	write("models.sigil", "policy m: GatewayModel@1\nwhen nope { }\n")

	loadErr := engine.Load(directory)
	if loadErr == nil || !strings.Contains(loadErr.Error(), "about models don't compile") {
		t.Fatalf("Load = %v, want the problem of the models", loadErr)
	}

	if firstGroup(engine) != "two" || !routed(engine) {
		t.Errorf("after a broken kind: access gives %q and the model is routed: %t, want the new access and the old route", firstGroup(engine), routed(engine))
	}
}
