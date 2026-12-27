package policy

import (
	"context"
	"fmt"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/sigil/pkg/policy"
)

// MaxChain is how many names a request can pass through before a rule
// routes it: the name the client sent and three that stand for it.
const MaxChain = 4

// Retention is the most a provider may keep, as a rule writes it.
type Retention string

// The levels, from strict to loose.
const (
	// RetentionNone means that the provider keeps nothing.
	RetentionNone Retention = "none"

	// RetentionEFS means that the provider stores encrypted data only.
	RetentionEFS Retention = "efs"

	// RetentionStandard asks for nothing.
	RetentionStandard Retention = "standard"
)

// ModelInput is what a policy about models sees.
type ModelInput struct {
	// User is who is asking.
	User User `policy:"user"`

	// Model is the model to route. Requested stays the name the client
	// sent when the name stands for another model.
	Model Model `policy:"model"`
}

// Step is one upstream in the list of a route.
type Step struct {
	// Upstream is the configured name of the upstream.
	Upstream string `policy:"upstream"`

	// Until is the share of the upstream's quota, in percent, up to which
	// new sessions start there. Without it the upstream's own setting
	// applies.
	Until *int64 `policy:"until"`
}

// RouteData is what comes with a route.
type RouteData struct {
	// Via are the upstreams in the order of failover.
	Via []Step `policy:"via"`

	// Retention is the most a provider of this route may keep.
	Retention Retention `policy:"retention,default=standard"`
}

// ServeData is what comes with a name that stands for another model.
type ServeData struct {
	// As is the name of the model that answers.
	As string `policy:"as"`
}

// RequireData is what comes with a requirement about data.
type RequireData struct {
	// Retention is the most a provider may keep.
	Retention Retention `policy:"retention,default=standard"`

	// Residency is where data has to stay, such as `eu`. Empty means
	// anywhere.
	Residency string `policy:"residency,default=\"\""`

	// Allow names request fields and tool types that the operator has
	// checked to work with zero data retention. Patterns such as
	// `web_search_*` work.
	Allow []string `policy:"allow,default=[]"`
}

var (
	routeModel   = policy.NewDecision[RouteData]("route", policy.AnyReason)
	serveModel   = policy.NewDecision[ServeData]("serve", policy.AnyReason)
	requireModel = policy.NewDecision[RequireData]("require", policy.AnyReason)
)

// GatewayModel is the kind of policies about where a model runs. A rule
// routes a model to a list of upstreams, or answers a name with another
// model. Requirements about data add up. It never changes after the start.
var GatewayModel = policy.NewKind[ModelInput]("GatewayModel",
	policy.WithVersion(1),
	policy.WithEnum(RetentionNone, RetentionEFS, RetentionStandard),
	policy.WithCollect(routeModel, serveModel, requireModel),
	policy.WithRecoverHostPanics(),
)

// Hop is a name on the way to the model that answers.
type Hop struct {
	// Name is the name that was asked for at this point.
	Name string

	// Reason is why it stands for the next name.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Requirement is one requirement about data that applies.
type Requirement struct {
	// Retention is the most a provider may keep.
	Retention Retention

	// Residency is where data has to stay, or empty.
	Residency string

	// Allow are the vouched-for request fields and tool types.
	Allow []string

	// Reason is the reason the rule states.
	Reason string

	// Rule is the file and line of the rule.
	Rule string
}

// Plan is what the rules say about one model for one person.
type Plan struct {
	// Model is the model that answers: the name that was asked for, or the
	// last name of the chain.
	Model string

	// Chain lists the names that stood for another, in order. It is empty
	// when the model answers under its own name.
	Chain []Hop

	// Routed is set when a rule routes the model. Without it no rule
	// applies and the model runs nowhere.
	Routed bool

	// Steps are the upstreams in the order of failover.
	Steps []Step

	// Reason is the reason of the route.
	Reason string

	// Rule is the file and line of the route.
	Rule string

	// Requirements are the route's own retention, if it asks for one, and
	// every requirement that applies.
	Requirements []Requirement
}

// Retention returns the strictest level the plan asks for.
func (plan Plan) Retention() Retention {
	strictest := RetentionStandard

	for _, requirement := range plan.Requirements {
		switch requirement.Retention {
		case RetentionNone:
			return RetentionNone
		case RetentionEFS:
			strictest = RetentionEFS
		case RetentionStandard:
		}
	}

	return strictest
}

// Residency returns every place data has to stay, without repeats.
func (plan Plan) Residency() []string {
	var places []string

	for _, requirement := range plan.Requirements {
		if requirement.Residency != "" && !slices.Contains(places, requirement.Residency) {
			places = append(places, requirement.Residency)
		}
	}

	return places
}

// Allowed returns every vouched-for request field and tool type.
func (plan Plan) Allowed() []string {
	var allowed []string

	for _, requirement := range plan.Requirements {
		allowed = append(allowed, requirement.Allow...)
	}

	return allowed
}

// Model returns the plan for a model and a person. It follows names that
// stand for another model, at most MaxChain names long. The function
// returns the model groups of a name. Without a policy of the kind, and
// when no rule applies, the plan is not routed. With an error the request
// has to be refused: a rule that can't be evaluated might have been the one
// that keeps data out of a provider.
func (set *Set) Model(ctx context.Context, user User, requested string, groups func(string) []string) (Plan, humane.Error) {
	plan := Plan{Model: requested}
	if set == nil || set.models == nil {
		return plan, nil
	}

	for {
		input := ModelInput{User: user, Model: Model{Name: plan.Model, Requested: requested, Groups: groups(plan.Model)}}

		result, evalErr := set.models.Eval(ctx, input)
		if evalErr != nil {
			return Plan{Model: requested}, humane.Wrap(evalErr, "The policy about models could not be evaluated.", checkAdvice)
		}

		routes, serves := distinctRoutes(routeModel.MatchAll(result)), distinctServes(serveModel.MatchAll(result))
		if len(routes)+len(serves) > 1 {
			return Plan{Model: requested}, newAmbiguousError(plan.Model, routes, serves)
		}

		if len(serves) == 0 {
			return routed(plan, routes, requireModel.MatchAll(result)), nil
		}

		hop := Hop{Name: plan.Model, Reason: serves[0].Reason, Rule: ruleOf(serves[0].Position)}
		next := serves[0].Payload.As

		if chainErr := checkChain(requested, plan.Chain, hop, next); chainErr != nil {
			return Plan{Model: requested}, chainErr
		}

		plan.Chain, plan.Model = append(plan.Chain, hop), next
	}
}

// routed completes a plan with the route and the requirements of the model
// that answers.
func routed(plan Plan, routes []policy.Matched[RouteData], requirements []policy.Matched[RequireData]) Plan {
	if len(routes) == 1 {
		route := routes[0]
		plan.Routed, plan.Steps, plan.Reason, plan.Rule = true, route.Payload.Via, route.Reason, ruleOf(route.Position)

		if route.Payload.Retention != RetentionStandard {
			plan.Requirements = append(plan.Requirements, Requirement{Retention: route.Payload.Retention, Reason: route.Reason, Rule: plan.Rule})
		}
	}

	for _, entry := range requirements {
		plan.Requirements = append(plan.Requirements, Requirement{
			Retention: entry.Payload.Retention, Residency: entry.Payload.Residency, Allow: entry.Payload.Allow,
			Reason: entry.Reason, Rule: ruleOf(entry.Position),
		})
	}

	return plan
}

// checkChain refuses a chain that comes back to a name or gets too long.
func checkChain(requested string, chain []Hop, hop Hop, next string) humane.Error {
	names := make([]string, 0, len(chain)+2)
	for _, earlier := range chain {
		names = append(names, earlier.Name)
	}

	names = append(names, hop.Name)

	if slices.Contains(names, next) {
		names = append(names, next)

		return &ChainError{Names: names, Rule: hop.Rule, Loop: true, problem: humane.New(
			fmt.Sprintf("The model name %q stands for itself: %s.", requested, strings.Join(names, " → ")),
			fmt.Sprintf("Change the rule at %s so that the chain ends in a model that a rule routes.", hop.Rule))}
	}

	if len(names)+1 > MaxChain {
		names = append(names, next)

		return &ChainError{Names: names, Rule: hop.Rule, problem: humane.New(
			fmt.Sprintf("The model name %q passes through more than %d names: %s.", requested, MaxChain, strings.Join(names, " → ")),
			fmt.Sprintf("Let %q stand for the model that answers directly. The last rule is at %s.", requested, hop.Rule))}
	}

	return nil
}

// distinctRoutes drops routes that say the same as an earlier one, so two
// files that agree are no conflict.
func distinctRoutes(routes []policy.Matched[RouteData]) []policy.Matched[RouteData] {
	var distinct []policy.Matched[RouteData]

	for _, route := range routes {
		same := slices.ContainsFunc(distinct, func(earlier policy.Matched[RouteData]) bool {
			return earlier.Payload.Retention == route.Payload.Retention && slices.EqualFunc(earlier.Payload.Via, route.Payload.Via, sameStep)
		})
		if !same {
			distinct = append(distinct, route)
		}
	}

	return distinct
}

func sameStep(left, right Step) bool {
	if left.Upstream != right.Upstream || (left.Until == nil) != (right.Until == nil) {
		return false
	}

	return left.Until == nil || *left.Until == *right.Until
}

// distinctServes drops answers that name the same model as an earlier one.
func distinctServes(serves []policy.Matched[ServeData]) []policy.Matched[ServeData] {
	var distinct []policy.Matched[ServeData]

	for _, serve := range serves {
		same := slices.ContainsFunc(distinct, func(earlier policy.Matched[ServeData]) bool { return earlier.Payload.As == serve.Payload.As })
		if !same {
			distinct = append(distinct, serve)
		}
	}

	return distinct
}

// newAmbiguousError names the rules that answer one model in different ways.
func newAmbiguousError(model string, routes []policy.Matched[RouteData], serves []policy.Matched[ServeData]) humane.Error {
	rules := make([]string, 0, len(routes)+len(serves))
	for _, route := range routes {
		rules = append(rules, ruleOf(route.Position))
	}

	for _, serve := range serves {
		rules = append(rules, ruleOf(serve.Position))
	}

	return humane.New(fmt.Sprintf("More than one rule answers the model %q: %s.", model, strings.Join(rules, ", ")),
		"Put the rules into one `match` block, where the first arm that fits wins, or make their conditions exclude each other.")
}
