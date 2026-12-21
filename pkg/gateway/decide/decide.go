// Package decide answers where a request may go, as plain data. It does no
// I/O, so the same question can be asked for a copy of a request without
// touching anything.
package decide

import (
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/match"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Request is what a decision depends on.
type Request struct {
	// Principal is the caller.
	Principal identity.Principal

	// Model is the name the client sent.
	Model string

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
}

// Decider holds the rules.
type Decider struct {
	settings    *config.Config
	models      map[string]config.Model
	access      *access.Policy
	routes      atomic.Pointer[route.Table]
	gate        *retention.Gate
	unavailable map[string]string
}

// New returns a decider for the configuration. The map names upstreams that
// can't be used, with the reason.
func New(settings *config.Config, gate *retention.Gate, unavailable map[string]string) *Decider {
	models := make(map[string]config.Model, len(settings.Models))
	for _, model := range settings.Models {
		models[model.Name] = model
	}

	decider := &Decider{
		settings:    settings,
		models:      models,
		access:      access.New(settings.ModelGroups, settings.ModelAccess),
		gate:        gate,
		unavailable: unavailable,
	}
	decider.routes.Store(route.New(settings.Routes, settings.Upstreams))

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

	decider.routes.Store(route.New(decider.settings.Routes, upstreams))
}

// Decide finds the upstreams for a request.
func (decider *Decider) Decide(request Request) (Decision, *Refusal) {
	named, refused := decider.named(request)
	if refused != nil {
		return Decision{}, refused
	}

	requirement := retention.Require(decider.settings.DataPolicies, request.Principal, named)
	strict := requirement.Retention == retention.LevelNone

	if unknown := requirement.Unknown(request.Stores); strict && len(unknown) > 0 {
		return Decision{}, &Refusal{Status: http.StatusBadRequest, Code: protocol.CodeRetentionFeature, Problem: humane.New(
			fmt.Sprintf("Zero data retention is required here, and the request uses features that aren't known to work with it: %s. Your prompt was not sent.",
				strings.Join(unknown, ", ")), "Turn these features off or use another model. An administrator can allow a feature in `dataPolicies`.")}
	}

	decision := Decision{Model: named[0], Others: named[1:], ZeroRetention: strict, Allowed: decider.allowed(request.Principal, named[0])}
	ruled := decider.rule(request, named, requirement, &decision)

	switch {
	case len(decision.Candidates) > 0:
		return decision, nil
	case ruled.unsuited > 0 && ruled.unsuited == len(decision.Dropped):
		return Decision{}, &Refusal{Status: http.StatusBadRequest, Code: protocol.CodeUnsupportedByModel, Dropped: decision.Dropped, Problem: humane.New(
			fmt.Sprintf("%q can't do this: no provider offers it in the format %q.", request.Model, request.Format), "Use another model for it.")}
	default:
		return Decision{}, decider.nowhere(request, named, strict && ruled.unproven, decision.Dropped)
	}
}

// ruledOut says why upstreams can't take a request.
type ruledOut struct {
	unproven bool
	unsuited int
}

// rule sorts the upstreams of the model into candidates and dropped ones.
func (decider *Decider) rule(request Request, named []string, requirement retention.Requirement, decision *Decision) ruledOut {
	var ruled ruledOut

	for position, target := range decider.routes.Load().Candidates(request.Principal, named[0]) {
		clearance, reason, why := decider.clear(target, requirement)
		ruled.unproven = ruled.unproven || reason != ""

		format, speaks := formatFor(target, request)
		if reason == "" && !speaks {
			ruled.unsuited++
			reason = fmt.Sprintf("it can't take a request in the format %q", request.Format)
			why = state.Reason{Code: state.ReasonFormat, Name: string(request.Format)}
		}

		var others []route.Target

		if reason == "" {
			others, reason, why = decider.others(target.Upstream, named[1:])
		}

		if reason != "" {
			decision.Dropped = append(decision.Dropped, Drop{Upstream: target.Upstream, Reason: reason, Why: why, Position: position})

			continue
		}

		decision.Candidates = append(decision.Candidates, Candidate{Target: target, Format: format, Clearance: clearance, Others: others})
	}

	return ruled
}

// named returns the real names of all models in the request, the main one
// first. The caller needs access to each.
func (decider *Decider) named(request Request) ([]string, *Refusal) {
	asked := append([]string{request.Model}, request.OtherModels...)
	named := make([]string, 0, len(asked))

	for _, name := range asked {
		model := decider.resolve(name)
		if refusal := decider.checkModel(request.Principal, name, model); refusal != nil {
			return nil, refusal
		}

		named = append(named, model)
	}

	return named, nil
}

// formatFor picks the format for an upstream: the client's own if possible,
// otherwise the upstream's best one.
func formatFor(target route.Target, request Request) (protocol.Format, bool) {
	// GPT that reasons takes no tools in Chat Completions: "Function tools
	// with reasoning_effort are not supported ... use /v1/responses". The
	// request says the same in both formats.
	better := target.GPT && !target.NoReasoning && request.Tools && request.Format == protocol.FormatChat && slices.Contains(target.Formats, protocol.FormatResponses)
	if better {
		return protocol.FormatResponses, true
	}

	if slices.Contains(target.Formats, request.Format) {
		return request.Format, true
	}

	// Decisions, compactions and token counts can't be translated.
	// A search calls no provider at all.
	translatable := request.Operation == "" || request.Operation == protocol.OperationGenerate || request.Operation == protocol.OperationSearch
	if request.Format == protocol.FormatSystemOne || !translatable {
		return "", false
	}

	for _, format := range target.Formats {
		if format != protocol.FormatSystemOne {
			return format, true
		}
	}

	return "", false
}

// nowhere explains why no upstream is left.
func (decider *Decider) nowhere(request Request, named []string, unproven bool, dropped []Drop) *Refusal {
	if !unproven {
		return &Refusal{Status: http.StatusServiceUnavailable, Code: protocol.CodeNoProvider, Dropped: dropped, Problem: humane.New(
			fmt.Sprintf("No provider is available for %q right now.", request.Model), "Try again in a few minutes or use another model.")}
	}

	// The rule can come from a fallback or an advisor, not from the model itself.
	strict := request.Model

	for index, name := range named {
		if retention.Require(decider.settings.DataPolicies, request.Principal, []string{name}).Retention == retention.LevelNone {
			if index > 0 {
				strict = request.OtherModels[index-1]
			}

			break
		}
	}

	// A 403, because clients don't try that again.
	return &Refusal{Status: http.StatusForbidden, Code: protocol.CodeRetentionUnproven, Dropped: dropped, Problem: humane.New(
		fmt.Sprintf("%q requires zero data retention, and no provider confirms it right now. Your prompt was not sent.", strict),
		decider.alternative(request.Principal))}
}

// alternative names a model that doesn't need zero data retention.
func (decider *Decider) alternative(principal identity.Principal) string {
	for _, model := range decider.Models(principal) {
		if retention.Require(decider.settings.DataPolicies, principal, []string{model.Name}).Retention != retention.LevelNone {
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
func (decider *Decider) Auto(principal identity.Principal, name string, facts Facts) (string, bool) {
	model, _, isAuto := decider.Pick(principal, name, facts)

	return model, isAuto
}

// Pick is Auto, and says which rule picked with the facts it used.
func (decider *Decider) Pick(principal identity.Principal, name string, facts Facts) (string, state.Reason, bool) {
	model, exists := decider.models[decider.resolve(name)]
	if !exists || model.Auto == nil {
		return "", state.Reason{}, false
	}

	for index, rule := range model.Auto.Rules {
		fits := (rule.MaxPromptBytes == 0 || facts.PromptBytes <= rule.MaxPromptBytes) && (rule.Tools == nil || *rule.Tools == facts.Tools) &&
			(len(rule.Effort) == 0 || slices.Contains(rule.Effort, facts.Effort))
		if fits && decider.access.Allows(principal, rule.Model) {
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

// Renamed says how a name became the model behind it. It is empty for a
// model's own name.
func (decider *Decider) Renamed(name string) state.Reason {
	if model := decider.resolve(name); model != name {
		return state.Reason{Code: state.ReasonAlias, Name: model}
	}

	return state.Reason{}
}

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

	// AliasOf is the model behind an alias that is listed, and empty for a
	// model.
	AliasOf string
}

// Offers returns the models the person may use with their details, in the
// configured order. The aliases with a display name or metadata follow in
// the order of their names, each with the access and the numbers of the
// model behind it.
func (decider *Decider) Offers(principal identity.Principal) []Offer {
	allowed := decider.Models(principal)
	offers := make([]Offer, 0, len(allowed))
	byName := make(map[string]Offer, len(allowed))

	for _, model := range allowed {
		offer := Offer{Model: model, Groups: decider.Groups(model.Name), Target: decider.shown(principal, model)}
		offers, byName[model.Name] = append(offers, offer), offer
	}

	for _, name := range slices.Sorted(maps.Keys(decider.settings.Aliases)) {
		alias := decider.settings.Aliases[name]

		behind, offered := byName[alias.Model]
		if !offered || !alias.Listed() {
			continue
		}

		behind.AliasOf = alias.Model
		behind.Model.Name, behind.Model.Metadata = name, alias.Metadata

		if alias.DisplayName != "" {
			behind.Model.DisplayName = alias.DisplayName
		}

		offers = append(offers, behind)
	}

	return offers
}

// shown returns what the lists say about a model's upstream.
func (decider *Decider) shown(principal identity.Principal, model config.Model) route.Target {
	routes := decider.routes.Load()
	first := func(name string) (route.Target, bool) {
		candidates := routes.Candidates(principal, name)
		if len(candidates) == 0 {
			return route.Target{}, false
		}

		return candidates[0], true
	}

	if model.Auto == nil {
		target, _ := first(model.Name)

		return target
	}

	shown, routed := first(model.Auto.Default)
	if !routed {
		return route.Target{}
	}

	for _, rule := range model.Auto.Rules {
		// A rule for a model the person may not use never picks it.
		other, reachable := first(rule.Model)
		if !reachable || !decider.access.Allows(principal, rule.Model) {
			continue
		}

		shown.ContextWindow, shown.MaxOutput = Smaller(shown.ContextWindow, other.ContextWindow), Smaller(shown.MaxOutput, other.MaxOutput)
		shown.WebSearch = shown.WebSearch && other.WebSearch
		shown.Abilities = shown.Abilities.With(other.Abilities)
	}

	return shown
}

// Smaller returns the smaller of two limits. 0 means unknown and is
// ignored, so that one model without a number doesn't hide the others'.
func Smaller(left, right int64) int64 {
	if left == 0 || right == 0 {
		return max(left, right)
	}

	return min(left, right)
}

// Groups returns the model groups a model is in, for policies.
func (decider *Decider) Groups(model string) []string {
	var found []string

	for name, patterns := range decider.settings.ModelGroups {
		if match.Any(patterns, decider.resolve(model)) {
			found = append(found, name)
		}
	}

	slices.Sort(found)

	return found
}

// Resolve returns the model behind an alias.
func (decider *Decider) Resolve(name string) string {
	return decider.resolve(name)
}

// Models returns the models the person may use, in the configured order.
func (decider *Decider) Models(principal identity.Principal) []config.Model {
	return slices.DeleteFunc(slices.Clone(decider.settings.Models), func(model config.Model) bool {
		if model.Auto != nil {
			return !decider.access.Allows(principal, model.Auto.Default)
		}

		return !decider.access.Allows(principal, model.Name)
	})
}

func (decider *Decider) resolve(name string) string {
	if alias, isAlias := decider.settings.Aliases[name]; isAlias {
		return alias.Model
	}

	return name
}

// checkModel refuses a model that doesn't exist or isn't granted.
func (decider *Decider) checkModel(principal identity.Principal, asked, model string) *Refusal {
	if _, exists := decider.models[model]; !exists {
		return &Refusal{Status: http.StatusNotFound, Code: protocol.CodeUnknownModel, Problem: humane.New(
			fmt.Sprintf("The model %q doesn't exist here.", asked), decider.suggestion(principal))}
	}

	if !decider.access.Allows(principal, model) {
		return &Refusal{Status: http.StatusForbidden, Code: protocol.CodeModelNotAllowed, Problem: humane.New(
			fmt.Sprintf("Your account doesn't have access to %q.", asked), decider.suggestion(principal))}
	}

	return nil
}

// suggestion names the models that would work.
func (decider *Decider) suggestion(principal identity.Principal) string {
	allowed := decider.Models(principal)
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

// allowed says what lets the person use the model.
func (decider *Decider) allowed(principal identity.Principal, model string) state.Reason {
	grant, _ := decider.access.Grant(principal, model)

	switch {
	case grant.Default:
		return state.Reason{Code: state.ReasonGrantDefault, Name: grant.Models}
	case grant.Group != "":
		return state.Reason{Code: state.ReasonGrantGroup, Name: grant.Models, Detail: grant.Group}
	default:
		return state.Reason{Code: state.ReasonGrantUser, Name: grant.Models}
	}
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
