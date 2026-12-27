package decide

import (
	"context"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// View answers for one person with one version of the policies. It reads
// the current policies once, when it is made, so a reload in the middle of
// a request can't mix two versions. It remembers the plans it asked for,
// and is not safe for concurrent use: make one per request.
type View struct {
	decider   *Decider
	set       *policy.Set
	principal identity.Principal
	user      policy.User
	granted   access.Granted
	failed    humane.Error
	plans     []planned
}

// planned is the plan of one name, or why there is none.
type planned struct {
	name   string
	plan   policy.Plan
	failed humane.Error
}

// For returns the view of a person on the current policies.
func (decider *Decider) For(ctx context.Context, principal identity.Principal) *View {
	return decider.Under(ctx, decider.engine.Current(), principal)
}

// With returns the view of a person on the given policies, to compare a
// set that is not in use yet with the current one.
func (decider *Decider) Under(ctx context.Context, set *policy.Set, principal identity.Principal) *View {
	view := &View{decider: decider, set: set, principal: principal, user: policy.UserOf(principal)}

	given, accessErr := set.Access(ctx, policy.AccessInput{User: view.user})
	// With an error nothing is granted, and Decide refuses the request.
	view.granted, view.failed = decider.groups.For(given.Models), accessErr

	return view
}

// Policies returns the policies the view asks. Whatever else decides about
// the same request asks them too.
func (view *View) Policies() *policy.Set {
	return view.set
}

// Failed returns why the policy about access could not be evaluated. The
// person then has no model.
func (view *View) Failed() humane.Error {
	return view.failed
}

// Plan returns what the rules say about a name: the model that answers it,
// the upstreams that model takes, and the requirements about data. An
// error means that the rules can't be evaluated, or that they contradict
// each other for this name.
func (view *View) Plan(ctx context.Context, name string) (policy.Plan, humane.Error) {
	for _, known := range view.plans {
		if known.name == name {
			return known.plan, known.failed
		}
	}

	plan, planErr := view.set.Model(ctx, view.user, name, view.decider.groups.Of)
	view.plans = append(view.plans, planned{name: name, plan: plan, failed: planErr})

	return plan, planErr
}

// Resolve returns the model that answers a name. It is the name itself
// when no rule answers it with another model, and when the rules can't be
// evaluated: then Decide refuses the request.
func (view *View) Resolve(ctx context.Context, name string) string {
	plan, _ := view.Plan(ctx, name)

	return plan.Model
}

// Renamed says how a name became the model behind it: the model that
// answers, and the last rule on the way. It is empty for a model's own
// name.
func (view *View) Renamed(ctx context.Context, name string) state.Reason {
	plan, planErr := view.Plan(ctx, name)
	if planErr != nil || len(plan.Chain) == 0 {
		return state.Reason{}
	}

	last := plan.Chain[len(plan.Chain)-1]

	return state.Reason{Code: state.ReasonAlias, Name: plan.Model, Detail: ruleWith(last.Rule, last.Reason)}
}

// Allows reports whether the person may use the model that answers a name.
func (view *View) Allows(ctx context.Context, name string) bool {
	plan, planErr := view.Plan(ctx, name)

	return planErr == nil && view.granted.Allows(plan.Model)
}

// Grant returns the rule that lets the person use a model, by the model's
// own name.
func (view *View) Grant(model string) (policy.Grant, bool) {
	return view.granted.Grant(model)
}

// Known reports whether a model is in the inventory.
func (view *View) Known(model string) bool {
	_, exists := view.decider.models[model]

	return exists
}
