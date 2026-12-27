// Package decide answers where a request may go, as plain data. It does no
// I/O, so the same question can be asked for a copy of a request without
// touching anything.
//
// The configuration says what exists: the models, the upstreams and the
// groups. The policies say what is decided: who may use a model, which
// upstreams it takes, which name stands for which model, which formats
// reach an upstream and what a person may spend. A View asks one version of
// the policies for one person, so every answer about a request comes from
// the same rules.
//
//	decide.go  the Decider, the decision and why a request goes nowhere
//	view.go    one person and one version of the policies
//	format.go  the format an upstream gets, and the rule that allows it
//	offers.go  the models a person may use, for the model lists
package decide

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Request is what a decision depends on, besides the person of the View.
type Request struct {
	// Model is the name the client sent.
	Model string

	// Client is the program that is asking. The rules about translation
	// can depend on it.
	Client client.Info

	// Format is the client's API format.
	Format protocol.Format

	// Operation is what the client wants done.
	Operation protocol.Operation

	// Tools is set when the request offers tools.
	Tools bool

	// OtherModels are further models the request names.
	OtherModels []string

	// Stores names the parts of the request that can make a provider store
	// something.
	Stores []string
}

// Candidate is an upstream that may serve the request.
type Candidate struct {
	// Target is the upstream and its name for the model.
	Target route.Target

	// Format is the format to send. If it isn't the client's, the request
	// has to be translated.
	Format protocol.Format

	// Clearance allows the call to the target.
	Clearance retention.Clearance

	// Translation is the rule that lets the request reach the target in
	// this format, and the parameters the rules remove on the way.
	Translation policy.Translation

	// Others are the further models of the request at the same upstream,
	// in the order of Decision.Others. The provider runs them itself, and
	// each has its own price.
	Others []route.Target
}

// Drop is an upstream that was ruled out.
type Drop struct {
	// Upstream is its configured name.
	Upstream string

	// Reason is meant for operators, not for the caller.
	Reason string

	// Why is the same as a code with its facts.
	Why state.Reason

	// Position is the place of the upstream in the order of the route,
	// counted from 0 over candidates and dropped ones.
	Position int
}

// Decision is where a request goes.
type Decision struct {
	// Model is the real model behind the requested name.
	Model string

	// Others are the real models behind the further names.
	Others []string

	// Candidates are in order of preference. There is at least one.
	Candidates []Candidate

	// ZeroRetention is set when nobody may store the request.
	ZeroRetention bool

	// Dropped lists the upstreams that were ruled out.
	Dropped []Drop

	// Allowed says what lets the caller use the model.
	Allowed state.Reason

	// Routed says which rule routes the model. It is empty when none does.
	Routed state.Reason

	// Plan is what the rules say about the model: the names that stood for
	// it, the rule that routes it and the requirements about data.
	Plan policy.Plan

	// Limits are the limits the rules about budgets give the caller.
	Limits []policy.BudgetLimit
}

// Refusal is the reason why a request goes nowhere.
type Refusal struct {
	// Status is the HTTP status for the client.
	Status int

	// Problem is safe to show to the caller.
	Problem humane.Error

	// Code names the problem for programs.
	Code protocol.Code

	// Dropped lists the upstreams that were ruled out.
	Dropped []Drop

	// Cause is set when a policy could not be evaluated. It is for the
	// log and never for the caller.
	Cause humane.Error
}

// Decider holds what the configuration says, and asks the policies for the
// rest.
type Decider struct {
	settings    *config.Config
	models      map[string]config.Model
	groups      *access.Groups
	engine      *policy.Engine
	routes      atomic.Pointer[route.Table]
	gate        *retention.Gate
	unavailable map[string]string
}

// New returns a decider for the configuration and the policies. The map
// names upstreams that can't be used, with the reason.
func New(settings *config.Config, engine *policy.Engine, gate *retention.Gate, unavailable map[string]string) *Decider {
	models := make(map[string]config.Model, len(settings.Models))
	for _, model := range settings.Models {
		models[model.Name] = model
	}

	if engine == nil {
		engine = policy.New()
	}

	decider := &Decider{
		settings:    settings,
		models:      models,
		groups:      access.New(settings.ModelGroups, settings.RestrictedModelGroups),
		engine:      engine,
		gate:        gate,
		unavailable: unavailable,
	}
	decider.routes.Store(route.New(settings.Upstreams))

	return decider
}

// SetPrices replaces prices by upstream and model. What isn't named keeps
// its configured price.
func (decider *Decider) SetPrices(prices map[string]map[string]config.Price) {
	upstreams := maps.Clone(decider.settings.Upstreams)

	for name, upstream := range upstreams {
		upstream.Models = slices.Clone(upstream.Models)

		for index, entry := range upstream.Models {
			if price, known := prices[name][entry.Model]; known {
				upstream.Models[index].Price = price
			}
		}

		upstreams[name] = upstream
	}

	decider.routes.Store(route.New(upstreams))
}

// Groups returns the model groups a model is in, for policies.
func (decider *Decider) Groups(model string) []string {
	return decider.groups.Of(model)
}

// Decide finds the upstreams for a request.
func (view *View) Decide(ctx context.Context, request Request) (Decision, *Refusal) {
	if view.failed != nil {
		return Decision{}, unchecked(view.failed)
	}

	plans, refused := view.named(ctx, request)
	if refused != nil {
		return Decision{}, refused
	}

	requirement := retention.Require(plans...)
	strict := requirement.Retention == retention.LevelNone

	if unknown := requirement.Unknown(request.Stores); strict && len(unknown) > 0 {
		return Decision{}, &Refusal{Status: http.StatusBadRequest, Code: protocol.CodeRetentionFeature, Problem: humane.New(
			fmt.Sprintf("Zero data retention is required here, and the request uses features that aren't known to work with it: %s. Your prompt was not sent.",
				strings.Join(unknown, ", ")), "Turn these features off or use another model. An administrator can allow a feature with a `require` rule of the policies.")}
	}

	limits, limitErr := view.set.Budgets(ctx, policy.BudgetInput{User: view.user})
	if limitErr != nil {
		return Decision{}, unchecked(limitErr)
	}

	decision := Decision{Model: plans[0].Model, ZeroRetention: strict, Allowed: view.allowed(plans[0].Model), Plan: plans[0], Limits: limits}
	if plans[0].Routed {
		decision.Routed = state.Reason{Code: state.ReasonRouteRule, Detail: ruleWith(plans[0].Rule, plans[0].Reason)}
	}
	for _, plan := range plans[1:] {
		decision.Others = append(decision.Others, plan.Model)
	}

	ruled, ruleErr := view.rule(ctx, request, requirement, &decision)

	switch {
	case ruleErr != nil:
		return Decision{}, unchecked(ruleErr)
	case len(decision.Candidates) > 0:
		return decision, nil
	case ruled.unsuited > 0 && ruled.unsuited == len(decision.Dropped):
		return Decision{}, &Refusal{Status: http.StatusBadRequest, Code: protocol.CodeUnsupportedByModel, Dropped: decision.Dropped, Problem: humane.New(
			fmt.Sprintf("%q can't do this: no provider offers it in the format %q.", request.Model, request.Format), "Use another model for it.")}
	default:
		return Decision{}, view.nowhere(ctx, request, plans, strict && ruled.unproven, decision.Dropped)
	}
}

// unchecked refuses a request because a policy could not be evaluated: a
// rule that can't be read might have been the one that forbids the request.
// The caller learns nothing about the rules.
func unchecked(cause humane.Error) *Refusal {
	return &Refusal{Status: http.StatusServiceUnavailable, Code: protocol.CodePolicyUnavailable, Cause: cause,
		Problem: humane.New("The gateway could not check its rules.", "Tell an administrator and give them the request ID.")}
}

// ruledOut says why upstreams can't take a request.
type ruledOut struct {
	unproven bool
	unsuited int
}

// rule sorts the upstreams of the model into candidates and dropped ones.
func (view *View) rule(ctx context.Context, request Request, requirement retention.Requirement, decision *Decision) (ruledOut, humane.Error) {
	var ruled ruledOut

	decider, model := view.decider, decision.Model
	asked := policy.Model{Name: model, Requested: request.Model, Groups: decider.groups.Of(model)}

	for position, target := range decider.routes.Load().Candidates(model, decision.Plan.Steps) {
		clearance, reason, why := decider.clear(target, requirement)
		ruled.unproven = ruled.unproven || reason != ""

		var fitted fit

		if reason == "" {
			var fitErr humane.Error

			if fitted, fitErr = view.fit(ctx, target, request, asked); fitErr != nil {
				return ruled, fitErr
			}

			if fitted.reason != "" {
				ruled.unsuited++
				reason, why = fitted.reason, fitted.why
			}
		}

		var others []route.Target

		if reason == "" {
			others, reason, why = decider.others(target.Upstream, decision.Others)
		}

		if reason != "" {
			decision.Dropped = append(decision.Dropped, Drop{Upstream: target.Upstream, Reason: reason, Why: why, Position: position})

			continue
		}

		decision.Candidates = append(decision.Candidates, Candidate{Target: target, Format: fitted.format, Clearance: clearance, Translation: fitted.translation, Others: others})
	}

	return ruled, nil
}

// named returns the plan of every model in the request, the main one
// first. The caller needs access to the model that answers each name.
func (view *View) named(ctx context.Context, request Request) ([]policy.Plan, *Refusal) {
	plans := make([]policy.Plan, 0, 1+len(request.OtherModels))

	for index := range 1 + len(request.OtherModels) {
		name := request.Model
		if index > 0 {
			name = request.OtherModels[index-1]
		}

		plan, planErr := view.Plan(ctx, name)
		if planErr != nil {
			return nil, unchecked(planErr)
		}

		if refusal := view.checkModel(ctx, name, plan.Model); refusal != nil {
			return nil, refusal
		}

		plans = append(plans, plan)
	}

	return plans, nil
}

// nowhere explains why no upstream is left.
func (view *View) nowhere(ctx context.Context, request Request, plans []policy.Plan, unproven bool, dropped []Drop) *Refusal {
	if !unproven {
		return &Refusal{Status: http.StatusServiceUnavailable, Code: protocol.CodeNoProvider, Dropped: dropped, Problem: humane.New(
			fmt.Sprintf("No provider is available for %q right now.", request.Model), "Try again in a few minutes or use another model.")}
	}

	// The rule can come from a fallback or an advisor, not from the model itself.
	strict := request.Model

	for index, plan := range plans {
		if plan.Retention() == policy.RetentionNone {
			if index > 0 {
				strict = request.OtherModels[index-1]
			}

			break
		}
	}

	// A 403, because clients don't try that again.
	return &Refusal{Status: http.StatusForbidden, Code: protocol.CodeRetentionUnproven, Dropped: dropped, Problem: humane.New(
		fmt.Sprintf("%q requires zero data retention, and no provider confirms it right now. Your prompt was not sent.", strict),
		view.alternative(ctx))}
}

// alternative names a model that doesn't need zero data retention.
func (view *View) alternative(ctx context.Context) string {
	for _, model := range view.Models(ctx) {
		if plan, planErr := view.Plan(ctx, model.Name); planErr == nil && plan.Retention() != policy.RetentionNone {
			return model.Name + " is available."
		}
	}

	return "Try again in a few minutes."
}

// Facts are what an auto model can look at.
type Facts struct {
	// PromptBytes is the size of the request.
	PromptBytes int64

	// Tools is set when the request offers tools.
	Tools bool

	// Effort is the effort the request asks for, or empty.
	Effort string
}

// Auto proposes the real model for an auto model. The second result is false
// for every other name.
func (view *View) Auto(ctx context.Context, name string, facts Facts) (string, bool) {
	model, _, isAuto := view.Pick(ctx, name, facts)

	return model, isAuto
}

// Pick is Auto, and says which rule picked with the facts it used.
func (view *View) Pick(ctx context.Context, name string, facts Facts) (string, state.Reason, bool) {
	model, exists := view.decider.models[view.Resolve(ctx, name)]
	if !exists || model.Auto == nil {
		return "", state.Reason{}, false
	}

	for index, rule := range model.Auto.Rules {
		fits := (rule.MaxPromptBytes == 0 || facts.PromptBytes <= rule.MaxPromptBytes) && (rule.Tools == nil || *rule.Tools == facts.Tools) &&
			(len(rule.Effort) == 0 || slices.Contains(rule.Effort, facts.Effort))
		if fits && view.granted.Allows(rule.Model) {
			return rule.Model, state.Reason{Code: state.ReasonAutoRule, Name: rule.Model, Number: int64(index + 1), Used: facts.PromptBytes, Detail: facts.words()}, true
		}
	}

	return model.Auto.Default, state.Reason{Code: state.ReasonAutoDefault, Name: model.Auto.Default}, true
}

// words lists the facts besides the size, separated by commas.
func (facts Facts) words() string {
	switch {
	case facts.Tools && facts.Effort != "":
		return "tools,effort " + facts.Effort
	case facts.Tools:
		return "tools"
	case facts.Effort != "":
		return "no tools,effort " + facts.Effort
	default:
		return "no tools"
	}
}

// checkModel refuses a model that doesn't exist or isn't granted. The name
// is what the caller asked for, and the model is the one that answers.
func (view *View) checkModel(ctx context.Context, asked, model string) *Refusal {
	if _, exists := view.decider.models[model]; !exists {
		return &Refusal{Status: http.StatusNotFound, Code: protocol.CodeUnknownModel, Problem: humane.New(
			fmt.Sprintf("The model %q doesn't exist here.", asked), view.suggestion(ctx))}
	}

	if !view.granted.Allows(model) {
		return &Refusal{Status: http.StatusForbidden, Code: protocol.CodeModelNotAllowed, Problem: humane.New(
			fmt.Sprintf("Your account doesn't have access to %q.", asked), view.suggestion(ctx))}
	}

	return nil
}

// suggestion names the models that would work.
func (view *View) suggestion(ctx context.Context) string {
	allowed := view.Models(ctx)
	if len(allowed) == 0 {
		return "Your account has no models. Ask an administrator for a role."
	}

	names := make([]string, 0, len(allowed))
	for _, model := range allowed {
		names = append(names, model.Name)
	}

	return "You can use " + strings.Join(names, ", ") + "."
}

// clear checks everything that can rule out an upstream for the main model.
func (decider *Decider) clear(target route.Target, requirement retention.Requirement) (retention.Clearance, string, state.Reason) {
	if reason, broken := decider.unavailable[target.Upstream]; broken {
		return retention.Clearance{}, reason, state.Reason{Code: state.ReasonUnavailable}
	}

	clearance, reason := decider.gate.Clear(target.Upstream, requirement)
	if reason == "" {
		return clearance, "", state.Reason{}
	}

	if place, elsewhere := decider.gate.Elsewhere(target.Upstream, requirement); elsewhere {
		return clearance, reason, state.Reason{Code: state.ReasonResidency, Name: place}
	}

	return clearance, reason, state.Reason{Code: state.ReasonRetention, Name: string(requirement.Retention)}
}

// allowed says which rule lets the person use the model.
func (view *View) allowed(model string) state.Reason {
	grant, _ := view.granted.Grant(model)

	return state.Reason{Code: state.ReasonGrantRule, Name: grant.Group, Detail: ruleWith(grant.Rule, grant.Reason)}
}

// ruleWith names a rule by its place and the reason it states, as the
// trace shows it.
func ruleWith(rule, reason string) string {
	if rule == "" || reason == "" {
		return rule + reason
	}

	return rule + " (" + reason + ")"
}

// others returns the further models at the upstream, or explains which of
// them it doesn't list. The provider picks them itself, so they have to run
// at the same upstream.
func (decider *Decider) others(upstream string, names []string) ([]route.Target, string, state.Reason) {
	if len(names) == 0 {
		return nil, "", state.Reason{}
	}

	targets := make([]route.Target, 0, len(names))

	for _, name := range names {
		target, offered := decider.routes.Load().Get(upstream, name)
		if !offered {
			return nil, fmt.Sprintf("it doesn't offer %q", name), state.Reason{Code: state.ReasonOtherModel, Name: name}
		}

		targets = append(targets, target)
	}

	return targets, "", state.Reason{}
}
