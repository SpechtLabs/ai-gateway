package decide

import (
	"context"
	"slices"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
)

// Offer is a model a person may use, with what client tools show about it.
type Offer struct {
	// Model is the configured model.
	Model config.Model

	// Groups are the model groups it is in.
	Groups []string

	// Target is the first upstream that serves it. It is empty if no route
	// leads anywhere. For an auto model it is the one of its default, with
	// what holds for every model the name can stand for: the smallest
	// limits, and an ability only if all of them have it.
	Target route.Target

	// AliasOf is the model that answers a name which a `serve` rule
	// answers with another model, and empty for a model.
	AliasOf string
}

// Offers returns the models the person may use with their details, in the
// configured order. An entry whose name a `serve` rule answers with
// another model has the access and the numbers of the model that answers,
// under its own name, display name and metadata.
func (view *View) Offers(ctx context.Context) []Offer {
	allowed := view.Models(ctx)
	offers := make([]Offer, 0, len(allowed))

	for _, model := range allowed {
		answering := view.Resolve(ctx, model.Name)
		if answering == model.Name {
			offers = append(offers, Offer{Model: model, Groups: view.decider.Groups(model.Name), Target: view.shown(ctx, model)})

			continue
		}

		behind := view.decider.models[answering]
		offer := Offer{Model: behind, Groups: view.decider.Groups(answering), Target: view.shown(ctx, behind), AliasOf: answering}
		offer.Model.Name, offer.Model.Metadata = model.Name, model.Metadata

		if model.DisplayName != "" {
			offer.Model.DisplayName = model.DisplayName
		}

		if model.Description != "" {
			offer.Model.Description = model.Description
		}

		offers = append(offers, offer)
	}

	return offers
}

// shown returns what the lists say about a model's upstream.
func (view *View) shown(ctx context.Context, model config.Model) route.Target {
	if model.Auto == nil {
		target, _ := view.first(ctx, model.Name)

		return target
	}

	shown, routed := view.first(ctx, model.Auto.Default)
	if !routed {
		return route.Target{}
	}

	for _, rule := range model.Auto.Rules {
		// A rule for a model the person may not use never picks it.
		other, reachable := view.first(ctx, rule.Model)
		if !reachable || !view.granted.Allows(rule.Model) {
			continue
		}

		shown.ContextWindow, shown.MaxOutput = Smaller(shown.ContextWindow, other.ContextWindow), Smaller(shown.MaxOutput, other.MaxOutput)
		shown.WebSearch = shown.WebSearch && other.WebSearch
		shown.Abilities = shown.Abilities.With(other.Abilities)
	}

	return shown
}

// Targets returns the upstreams the rules route a name to for the person,
// in order, with the model that answers the name. Upstreams that don't
// list the model are left out.
func (view *View) Targets(ctx context.Context, name string) ([]route.Target, string) {
	plan, planErr := view.Plan(ctx, name)
	if planErr != nil {
		return nil, name
	}

	return view.decider.routes.Load().Candidates(plan.Model, plan.Steps), plan.Model
}

// first returns the first upstream of a name.
func (view *View) first(ctx context.Context, name string) (route.Target, bool) {
	targets, _ := view.Targets(ctx, name)
	if len(targets) == 0 {
		return route.Target{}, false
	}

	return targets[0], true
}

// Smaller returns the smaller of two limits. 0 means unknown and is
// ignored, so that one model without a number doesn't hide the others'.
func Smaller(left, right int64) int64 {
	if left == 0 || right == 0 {
		return max(left, right)
	}

	return min(left, right)
}

// Models returns the models the person may use, in the configured order.
// What counts is the model that answers: the default of an auto model, and
// the model a `serve` rule answers a name with. A name whose rules can't
// be evaluated is left out.
func (view *View) Models(ctx context.Context) []config.Model {
	return slices.DeleteFunc(slices.Clone(view.decider.settings.Models), func(model config.Model) bool {
		name := model.Name
		if model.Auto != nil {
			name = model.Auto.Default
		}

		plan, planErr := view.Plan(ctx, name)
		if planErr != nil {
			return true
		}

		_, exists := view.decider.models[plan.Model]

		return !exists || !view.granted.Allows(plan.Model)
	})
}
