package decide_test

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	whoMay = `policy test.access: GatewayAccess@1

when "ci" not in user.groups {
  models(reason: everyone, groups: ["general"])
}

when "engineering" in user.groups {
  models(reason: engineers, groups: ["fable"])
}
`

	whereItRuns = `policy test.models: GatewayModel@1

match model.name {
  "best" => serve(reason: code_name, as: "opus")
  "opus" => serve(reason: short_name, as: "claude-opus-5-5")
  "loop" => serve(reason: mistake, as: "nowhere-1")
  like "claude-fable-*" => route(reason: must_not_be_stored, via: [Step(upstream: "bedrock")], retention: none)
  like "claude-*" => route(reason: bedrock_first, via: [Step(upstream: "bedrock"), Step(upstream: "foundry")])
  like "gpt-*" => route(reason: fill_bedrock_quota, via: [Step(upstream: "bedrock", until: 60), Step(upstream: "foundry")])
}
`

	// howItTravels lets Claude's format reach GPT at one upstream only,
	// and no other pair of formats at all.
	howItTravels = `policy test.translation: GatewayTranslation@1

when from == to {
  pass(reason: same_format)
}

when from == messages and to == responses and upstream == "foundry" {
  translate(reason: claude_code_on_gpt, with: messages_to_responses)
}

when upstream == "bedrock" and model.name like "gpt-*" {
  drop(reason: bedrock_rejects_it, params: ["tool_choice"])
}
`

	whatItCosts = `policy test.budget: GatewayBudget@1

when "engineering" in user.groups {
  limit(reason: engineering_plan, budget: "weekly", dollars: 600)
}
`
)

// settings has two upstreams with every model, a quota at the first, and a
// restricted group of models.
func settings() *config.Config {
	models := []config.UpstreamModel{
		{Model: "claude-opus-5-5", Formats: []string{"messages"}},
		{Model: "claude-fable-5-2", Formats: []string{"messages"}},
		{Model: "gpt-6.1-sol", Formats: []string{"responses", "chat"}, Quota: config.ModelQuota{TokensPerMinute: 1000}},
	}

	return &config.Config{
		Upstreams: map[string]config.Upstream{
			"bedrock": {Models: models, Quota: config.Quota{Source: "auto", NewSessionsUntil: 80, RunningSessionsUntil: 95}},
			"foundry": {Models: models},
		},
		ModelGroups:           map[string][]string{"general": {"*"}, "fable": {"claude-fable-*"}},
		RestrictedModelGroups: []string{"fable"},
		Models:                []config.Model{{Name: "claude-opus-5-5"}, {Name: "claude-fable-5-2"}, {Name: "gpt-6.1-sol"}, {Name: "opus", DisplayName: "Opus"}},
	}
}

func decider(t *testing.T) *decide.Decider {
	t.Helper()

	// The proof that nothing is stored exists for one upstream.
	gate := retention.NewGate(map[string]string{"bedrock": "global", "foundry": "global"})
	gate.Update([]retention.Proof{{Upstream: "bedrock", Level: retention.LevelNone, CheckedAt: time.Now()}})

	return decide.New(settings(), policytest.Engine(t, whoMay, whereItRuns, howItTravels, whatItCosts), gate, nil)
}

func TestDecide(t *testing.T) {
	t.Parallel()

	engineer := identity.Principal{ID: "test:eva", Groups: []string{"engineering"}}
	anybody := identity.Principal{ID: "test:sam"}
	pipeline := identity.Principal{ID: "test:ci", Groups: []string{"ci"}}

	cases := []struct {
		name      string
		principal identity.Principal
		model     string
		format    protocol.Format
		// want is the model that answers and the upstreams in order, as
		// `model: upstream format, upstream format`.
		want        string
		wantAllowed state.Reason
		wantCode    protocol.Code
		wantStatus  int
		// wantDropped are the upstreams that were left out, with the code.
		wantDropped string
		wantLimits  int
	}{
		{
			name: "a rule grants the group that covers the model", principal: anybody, model: "claude-opus-5-5", format: protocol.FormatMessages,
			want:        "claude-opus-5-5: bedrock messages, foundry messages",
			wantAllowed: state.Reason{Code: state.ReasonGrantRule, Name: "general", Detail: "a.sigil:4 (everyone)"},
		},
		{
			name: "a restricted group needs a rule that names it", principal: anybody, model: "claude-fable-5-2", format: protocol.FormatMessages,
			wantStatus: http.StatusForbidden, wantCode: protocol.CodeModelNotAllowed,
		},
		{
			name: "and the rule gives it, with the limit of the group", principal: engineer, model: "claude-fable-5-2", format: protocol.FormatMessages,
			want:        "claude-fable-5-2: bedrock messages",
			wantAllowed: state.Reason{Code: state.ReasonGrantRule, Name: "fable", Detail: "a.sigil:8 (engineers)"}, wantLimits: 1,
		},
		{
			name: "nobody without a rule", principal: pipeline, model: "claude-opus-5-5", format: protocol.FormatMessages,
			wantStatus: http.StatusForbidden, wantCode: protocol.CodeModelNotAllowed,
		},
		{
			name: "a name is answered by the model at the end of the chain", principal: anybody, model: "best", format: protocol.FormatMessages,
			want:        "claude-opus-5-5: bedrock messages, foundry messages",
			wantAllowed: state.Reason{Code: state.ReasonGrantRule, Name: "general", Detail: "a.sigil:4 (everyone)"},
		},
		{
			name: "a name that stands for a model nobody lists", principal: anybody, model: "loop", format: protocol.FormatMessages,
			wantStatus: http.StatusNotFound, wantCode: protocol.CodeUnknownModel,
		},
		{
			name: "a model nobody lists", principal: anybody, model: "nothing-9", format: protocol.FormatMessages,
			wantStatus: http.StatusNotFound, wantCode: protocol.CodeUnknownModel,
		},
		{
			// The pair of formats is allowed at one upstream only.
			name: "an upstream the format may not reach is left out", principal: anybody, model: "gpt-6.1-sol", format: protocol.FormatMessages,
			want:        "gpt-6.1-sol: foundry responses",
			wantAllowed: state.Reason{Code: state.ReasonGrantRule, Name: "general", Detail: "a.sigil:4 (everyone)"},
			wantDropped: "bedrock translation_not_allowed",
		},
		{
			name: "the upstream's own format passes everywhere", principal: anybody, model: "gpt-6.1-sol", format: protocol.FormatResponses,
			want:        "gpt-6.1-sol: bedrock responses, foundry responses",
			wantAllowed: state.Reason{Code: state.ReasonGrantRule, Name: "general", Detail: "a.sigil:4 (everyone)"},
		},
		{
			name: "a format no rule lets through anywhere", principal: anybody, model: "claude-opus-5-5", format: protocol.FormatChat,
			wantStatus: http.StatusBadRequest, wantCode: protocol.CodeUnsupportedByModel, wantDropped: "bedrock translation_not_allowed, foundry translation_not_allowed",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			view := decider(t).For(t.Context(), tc.principal)
			decision, refusal := view.Decide(t.Context(), decide.Request{Model: tc.model, Format: tc.format, Client: client.Info{Name: "claude-code"}})

			if refusal != nil {
				if refusal.Status != tc.wantStatus || refusal.Code != tc.wantCode || dropped(refusal.Dropped) != tc.wantDropped {
					t.Fatalf("refused with %d %s (%s), left out %q; want %d %s and %q", refusal.Status, refusal.Code, refusal.Problem.Error(), dropped(refusal.Dropped), tc.wantStatus, tc.wantCode, tc.wantDropped)
				}

				return
			}

			parts := make([]string, 0, len(decision.Candidates))
			for _, candidate := range decision.Candidates {
				parts = append(parts, candidate.Target.Upstream+" "+string(candidate.Format))
			}

			if got := decision.Model + ": " + strings.Join(parts, ", "); got != tc.want || tc.wantStatus != 0 {
				t.Errorf("decision = %q, want %q (or the refusal %d)", got, tc.want, tc.wantStatus)
			}

			if decision.Allowed != tc.wantAllowed || dropped(decision.Dropped) != tc.wantDropped || len(decision.Limits) != tc.wantLimits {
				t.Errorf("allowed = %+v, left out %q, %d limits; want %+v, %q and %d", decision.Allowed, dropped(decision.Dropped), len(decision.Limits), tc.wantAllowed, tc.wantDropped, tc.wantLimits)
			}
		})
	}
}

func dropped(drops []decide.Drop) string {
	parts := make([]string, 0, len(drops))
	for _, drop := range drops {
		parts = append(parts, drop.Upstream+" "+string(drop.Why.Code))
	}

	return strings.Join(parts, ", ")
}

// What a rule decides beyond the order reaches the decision: the share of
// a quota, the proof about data, the name that was answered, and what is
// left out on the way.
func TestDecisionCarriesTheRules(t *testing.T) {
	t.Parallel()

	view := decider(t).For(t.Context(), identity.Principal{ID: "test:eva", Groups: []string{"engineering"}})

	sol, refusal := view.Decide(t.Context(), decide.Request{Model: "gpt-6.1-sol", Format: protocol.FormatResponses})
	if refusal != nil {
		t.Fatal(refusal.Problem.Display())
	}

	// The rule's share replaces `newSessionsUntil`. The second upstream
	// has no quota.
	if first := sol.Candidates[0].Target; first.Quota == nil || first.Quota.NewUntil != 0.6 || first.Quota.RunningUntil != 0.95 || sol.Candidates[1].Target.Quota != nil {
		t.Errorf("quota at the first upstream = %+v, want new sessions until 60 percent and running ones until 95", first.Quota)
	}

	if params := sol.Candidates[0].Translation.Params(); !slices.Equal(params, []string{"tool_choice"}) || len(sol.Candidates[1].Translation.Params()) != 0 {
		t.Errorf("left out at the first upstream: %v, want tool_choice there only", params)
	}

	if sol.Plan.Rule != "b.sigil:9" || sol.Plan.Reason != "fill_bedrock_quota" {
		t.Errorf("plan = %s %s", sol.Plan.Rule, sol.Plan.Reason)
	}

	if sol.Routed != (state.Reason{Code: state.ReasonRouteRule, Detail: "b.sigil:9 (fill_bedrock_quota)"}) {
		t.Errorf("routed = %+v", sol.Routed)
	}

	fable, refusal := view.Decide(t.Context(), decide.Request{Model: "claude-fable-5-2", Format: protocol.FormatMessages})
	if refusal != nil {
		t.Fatal(refusal.Problem.Display())
	}

	if !fable.ZeroRetention || len(fable.Candidates) != 1 {
		t.Errorf("zero retention = %t with %d candidates, want it with the one upstream that proves it", fable.ZeroRetention, len(fable.Candidates))
	}

	if renamed := view.Renamed(t.Context(), "best"); renamed != (state.Reason{Code: state.ReasonAlias, Name: "claude-opus-5-5", Detail: "b.sigil:5 (short_name)"}) {
		t.Errorf("renamed = %+v", renamed)
	}

	if renamed := view.Renamed(t.Context(), "claude-opus-5-5"); renamed != (state.Reason{}) {
		t.Errorf("a model under its own name is renamed: %+v", renamed)
	}
}

// Rules that can't be evaluated might be the ones that forbid the request,
// so it is refused, and the answer says nothing about the rules.
func TestFailedPoliciesRefuse(t *testing.T) {
	t.Parallel()

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	deciding := decider(t)

	cases := []struct {
		name string
		view *decide.View
		ctx  context.Context //nolint:containedctx // The case is which context fails.
	}{
		{name: "the rules about access fail", view: deciding.For(canceled, identity.Principal{ID: "test:eva"}), ctx: t.Context()},
		{name: "a later rule fails", view: deciding.For(t.Context(), identity.Principal{ID: "test:eva"}), ctx: canceled},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			_, refusal := tc.view.Decide(tc.ctx, decide.Request{Model: "claude-opus-5-5", Format: protocol.FormatMessages})
			if refusal == nil || refusal.Status != http.StatusServiceUnavailable || refusal.Code != protocol.CodePolicyUnavailable || refusal.Cause == nil {
				t.Fatalf("refusal = %+v, want 503 %s with its cause", refusal, protocol.CodePolicyUnavailable)
			}

			for _, secret := range []string{"sigil", "a.sigil", "GatewayAccess", "context canceled", "bedrock"} {
				if text := refusal.Problem.Display(); strings.Contains(text, secret) {
					t.Errorf("the answer names %q: %s", secret, text)
				}
			}

			if len(tc.view.Offers(tc.ctx)) != 0 && tc.view.Failed() != nil {
				t.Error("a person whose access can't be evaluated is offered models")
			}
		})
	}
}

// A person's list has the models they may use, and a name for another
// model as an entry of its own when the model list has it.
func TestOffers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name      string
		principal identity.Principal
		want      string
	}{
		{name: "everybody", principal: identity.Principal{ID: "test:sam"}, want: "claude-opus-5-5 gpt-6.1-sol opus>claude-opus-5-5"},
		{name: "an engineer", principal: identity.Principal{ID: "test:eva", Groups: []string{"engineering"}}, want: "claude-opus-5-5 claude-fable-5-2 gpt-6.1-sol opus>claude-opus-5-5"},
		{name: "a pipeline", principal: identity.Principal{ID: "test:ci", Groups: []string{"ci"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			var got []string

			for _, offer := range decider(t).For(t.Context(), tc.principal).Offers(t.Context()) {
				name := offer.Model.Name
				if offer.AliasOf != "" {
					name += ">" + offer.AliasOf
				}

				got = append(got, name)
			}

			if strings.Join(got, " ") != tc.want {
				t.Errorf("offers = %v, want %s", got, tc.want)
			}
		})
	}
}
