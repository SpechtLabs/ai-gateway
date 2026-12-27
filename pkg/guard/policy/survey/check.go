package survey

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/match"
	mcpaccess "github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// percent is the most a share of a quota can be.
const percent = 100

// Report is what doesn't fit between the rules and the configuration.
type Report struct {
	// Problems are what would refuse requests or calls: a rule names
	// something the configuration doesn't have, or rules contradict each
	// other.
	Problems []string `json:"problems"`

	// Warnings are what is allowed and probably not meant, such as a model
	// that no rule routes.
	Warnings []string `json:"warnings"`

	// Note says what the survey does not cover.
	Note string `json:"note"`
}

// report collects what is found, each sentence once.
type report struct {
	problems []string
	warnings []string
}

func (found *report) problemf(format string, args ...any) {
	if text := fmt.Sprintf(format, args...); !slices.Contains(found.problems, text) {
		found.problems = append(found.problems, text)
	}
}

func (found *report) warnf(format string, args ...any) {
	if text := fmt.Sprintf(format, args...); !slices.Contains(found.warnings, text) {
		found.warnings = append(found.warnings, text)
	}
}

// Check asks the rules for everything the configuration names and returns
// what doesn't fit.
func (survey *Survey) Check(ctx context.Context) Report {
	found := &report{}

	survey.checkKinds(found)
	survey.checkAccess(ctx, found)
	survey.checkModels(ctx, found)
	survey.checkBudgets(ctx, found)
	survey.checkServers(ctx, found)

	return Report{Problems: append([]string{}, found.problems...), Warnings: append([]string{}, found.warnings...), Note: Note}
}

// checkKinds warns about a kind without policies whose default closes the
// gateway.
func (survey *Survey) checkKinds(found *report) {
	needed := map[string]string{
		policy.GatewayAccess.Name():      "nobody may use a model or an MCP server",
		policy.GatewayModel.Name():       "no model runs anywhere",
		policy.GatewayTranslation.Name(): "no request reaches an upstream",
	}

	for _, kind := range slices.Sorted(maps.Keys(needed)) {
		if !slices.Contains(survey.set.Kinds(), kind) {
			found.warnf("There is no policy of the kind `%s`, so %s.", kind, needed[kind])
		}
	}
}

func (survey *Survey) checkAccess(ctx context.Context, found *report) {
	models := make([]string, 0, len(survey.settings.Models))
	for _, model := range survey.settings.Models {
		models = append(models, model.Name)
	}

	servers := slices.Sorted(maps.Keys(survey.settings.MCP.Servers))
	open := map[string]bool{}

	for _, user := range survey.people {
		given, accessErr := survey.set.Access(ctx, policy.AccessInput{User: user})
		if accessErr != nil {
			found.problemf("The policy about access fails for %s: %s", who(user), accessErr.Error())

			continue
		}

		survey.checkGrants(found, "model", given.Models, models)
		survey.checkGrants(found, "MCP server", given.Servers, servers)

		for _, server := range servers {
			open[server] = open[server] || access.For(given.Servers).Allows(server)
		}
	}

	// A server is closed until a rule grants it, so one that nobody gets
	// is most often a server somebody added without a rule.
	for _, server := range servers {
		if !open[server] {
			found.warnf("No rule grants the MCP server %q to anybody who was asked for, so they can't use it.", server)
		}
	}
}

// checkGrants looks at the names and patterns of the grants: a malformed
// pattern is a problem, and a name that fits nothing of the configuration
// is most often a typo.
func (survey *Survey) checkGrants(found *report, what string, grants []policy.Grant, known []string) {
	for _, grant := range grants {
		for _, pattern := range slices.Concat(grant.Names, grant.Except) {
			switch {
			case !match.Valid(pattern):
				found.problemf("The rule at %s names the malformed pattern %q.", grant.Rule, pattern)
			case !slices.ContainsFunc(known, func(name string) bool { return match.Any([]string{pattern}, name) }):
				found.warnf("The rule at %s names %q, which fits no %s of the configuration.", grant.Rule, pattern, what)
			}
		}
	}
}

func (survey *Survey) checkModels(ctx context.Context, found *report) {
	inventory := make(map[string]bool, len(survey.settings.Models))
	for _, model := range survey.settings.Models {
		inventory[model.Name] = true
	}

	// The names to try are the ones of the inventory, and every name a
	// chain of them passes through: a client can send each of those.
	var names []string

	for _, model := range survey.settings.Models {
		names = append(names, model.Name)
	}

	for tried := 0; tried < len(names); tried++ {
		name := names[tried]

		routed, through := survey.checkName(ctx, found, name, inventory)
		for _, next := range through {
			if !slices.Contains(names, next) {
				names = append(names, next)
			}
		}

		if !routed && inventory[name] {
			found.warnf("No rule routes the model %q for anybody who was asked for, so it runs nowhere for them.", name)
		}
	}
}

// checkName asks the rules about one name for everybody. It returns
// whether a rule routes it for somebody, and the names its chains pass
// through.
func (survey *Survey) checkName(ctx context.Context, found *report, name string, inventory map[string]bool) (bool, []string) {
	var (
		routed  bool
		through []string
	)

	for _, user := range survey.people {
		plan, planErr := survey.Plan(ctx, user, name)
		through = append(through, passed(plan, planErr)...)

		if planErr != nil {
			found.chain(name, who(user), planErr)

			continue
		}

		if !inventory[plan.Model] {
			found.problemf("The rule at %s answers %q with %q, which is not in `models`.", plan.Chain[len(plan.Chain)-1].Rule, name, plan.Model)

			continue
		}

		routed = routed || plan.Routed
		survey.checkPlan(ctx, found, user, plan)
	}

	return routed, through
}

// passed returns the names a chain passes through. A chain that fails
// names them in its error.
func passed(plan policy.Plan, planErr humane.Error) []string {
	if broken, isChain := errors.AsType[*policy.ChainError](planErr); isChain {
		return broken.Names
	}

	through := make([]string, 0, len(plan.Chain))
	for _, hop := range plan.Chain {
		through = append(through, hop.Name)
	}

	return through
}

// chain reports a name whose rules can't be followed to a model. A loop
// and a chain that is too long are the same for everybody the rules that
// make them apply to, so the sentence doesn't name the person.
func (found *report) chain(name, person string, planErr humane.Error) {
	broken, isChain := errors.AsType[*policy.ChainError](planErr)

	switch {
	case !isChain:
		found.problemf("The policy about models fails for %q and %s: %s", name, person, planErr.Error())
	case broken.Loop:
		found.problemf("The rule at %s closes a loop of names, so a request for %q is refused: %s.", broken.Rule, name, strings.Join(broken.Names, " → "))
	default:
		found.problemf("The rule at %s makes a chain of more than %d names, so a request for %q is refused: %s.", broken.Rule, policy.MaxChain, name, strings.Join(broken.Names, " → "))
	}
}

// checkPlan looks at the route of one model for one person.
func (survey *Survey) checkPlan(ctx context.Context, found *report, user policy.User, plan policy.Plan) {
	if !plan.Routed {
		return
	}

	var listing []listed

	for _, step := range plan.Steps {
		upstream, known := survey.settings.Upstreams[step.Upstream]
		if !known {
			found.problemf("The rule at %s routes %q to the upstream %q, which is not in `upstreams`.", plan.Rule, plan.Model, step.Upstream)

			continue
		}

		checkShare(found, plan, step, upstream)

		at := slices.IndexFunc(upstream.Models, func(entry config.UpstreamModel) bool { return entry.Model == plan.Model })
		if at >= 0 {
			listing = append(listing, listed{upstream: step.Upstream, entry: upstream.Models[at]})
			survey.checkPairs(ctx, found, user, plan, step.Upstream, upstream.Models[at])
		}
	}

	if len(plan.Steps) > 1 && len(survey.settings.Sealing.Keys) == 0 && !survey.settings.Development {
		found.problemf("Add a key to `sealing.keys`. The rule at %s routes %q to more than one upstream, and providers can't read each other's encrypted content.", plan.Rule, plan.Model)
	}

	if len(listing) == 0 {
		found.warnf("The rule at %s routes %q to upstreams that don't list it. Run `aigw config resolve`, or list the model under `upstreams`.", plan.Rule, plan.Model)

		return
	}

	survey.checkFormats(ctx, found, plan, listing)
}

// checkShare looks at the share of its quota a step fills an upstream to.
func checkShare(found *report, plan policy.Plan, step policy.Step, upstream config.Upstream) {
	if step.Until == nil {
		return
	}

	if *step.Until < 0 || *step.Until > percent {
		found.problemf("The rule at %s fills the upstream %q until %d percent. Use a share between 0 and 100.", plan.Rule, step.Upstream, *step.Until)
	}

	if upstream.Quota.Source == "" {
		found.warnf("The rule at %s fills the upstream %q until %d percent, and that upstream has no `quota`, so the share does nothing.", plan.Rule, step.Upstream, *step.Until)
	}
}

// listed is a model at an upstream of its route that lists it.
type listed struct {
	upstream string
	entry    config.UpstreamModel
}

// clientFormats are the formats a client can ask in.
func clientFormats() []protocol.Format {
	return []protocol.Format{protocol.FormatMessages, protocol.FormatResponses, protocol.FormatChat}
}

// formatsOf returns the formats a model has at an upstream that a request
// can be translated to.
func formatsOf(entry config.UpstreamModel) []protocol.Format {
	if len(entry.Formats) == 0 {
		return []protocol.Format{protocol.FormatMessages}
	}

	formats := make([]protocol.Format, 0, len(entry.Formats))

	for _, format := range entry.Formats {
		if protocol.Format(format) != protocol.FormatSystemOne {
			formats = append(formats, protocol.Format(format))
		}
	}

	return formats
}

// checkPairs evaluates the policy about translation for every pair of
// formats at one upstream, so that a rule that can't be evaluated shows.
func (survey *Survey) checkPairs(ctx context.Context, found *report, user policy.User, plan policy.Plan, upstream string, entry config.UpstreamModel) {
	for _, from := range clientFormats() {
		for _, to := range formatsOf(entry) {
			_, translationErr := survey.set.Translation(ctx, policy.TranslationInput{
				From: from, To: to, Model: policy.Model{Name: plan.Model, Requested: plan.Model}, Upstream: upstream,
			})
			if translationErr != nil {
				found.problemf("The policy about translation fails for %q at the upstream %q and %s: %s", plan.Model, upstream, who(user), translationErr.Error())
			}
		}
	}
}

// checkFormats warns about a format of clients that reaches no upstream of
// a route.
func (survey *Survey) checkFormats(ctx context.Context, found *report, plan policy.Plan, listing []listed) {
	// A model that speaks none of the formats of clients, such as one with
	// an API of its own, is reached another way.
	if !slices.ContainsFunc(listing, func(at listed) bool { return len(formatsOf(at.entry)) > 0 }) {
		return
	}

	var gaps []string

	for _, from := range clientFormats() {
		reaches := false

		for _, at := range listing {
			for _, to := range formatsOf(at.entry) {
				translation, translationErr := survey.set.Translation(ctx, policy.TranslationInput{
					From: from, To: to, Model: policy.Model{Name: plan.Model, Requested: plan.Model}, Upstream: at.upstream,
				})
				reaches = reaches || (translationErr == nil && translation.Allowed)
			}
		}

		if !reaches {
			gaps = append(gaps, string(from))
		}
	}

	if len(gaps) > 0 {
		// The rules about translation don't see the person, so the
		// sentence is the same for everybody the route is for.
		found.warnf("A request for %q in the format %s reaches no upstream of the rule at %s: no rule of the policy about translation names the pair.",
			plan.Model, strings.Join(gaps, " or "), plan.Rule)
	}
}

func (survey *Survey) checkBudgets(ctx context.Context, found *report) {
	limited := map[string]bool{}

	for _, user := range survey.people {
		limits, limitErr := survey.set.Budgets(ctx, policy.BudgetInput{User: user})
		if limitErr != nil {
			found.problemf("The policy about budgets fails for %s: %s", who(user), limitErr.Error())

			continue
		}

		for _, limit := range limits {
			limited[limit.Budget] = true

			if !slices.ContainsFunc(survey.settings.Budgets, func(budget config.Budget) bool { return budget.Name == limit.Budget }) {
				found.problemf("The rule at %s limits the budget %q, which is not in `budgets`.", limit.Rule, limit.Budget)
			}

			if limit.Dollars < 0 {
				found.problemf("The rule at %s gives the budget %q a limit below zero.", limit.Rule, limit.Budget)
			}
		}
	}

	for _, budget := range survey.settings.Budgets {
		if budget.Default == nil && !limited[budget.Name] && survey.settings.UserLimits == "" {
			found.warnf("Budget %q limits nobody who was asked for. Set its `default`, or give people a limit with a rule.", budget.Name)
		}
	}
}

func (survey *Survey) checkServers(ctx context.Context, found *report) {
	for _, key := range slices.Sorted(maps.Keys(survey.settings.MCP.Servers)) {
		server := survey.settings.MCP.Servers[key]

		for _, user := range survey.people {
			ruled, routeErr := survey.set.Server(ctx, policy.ServerInput{
				User: user, Server: policy.Server{Name: key, Auth: cmpAuth(server.Auth)},
			})
			if routeErr != nil {
				found.problemf("The policy about routes to MCP servers fails for %q and %s: %s", key, who(user), routeErr.Error())

				continue
			}

			if problem := mcpaccess.Mismatch(key, server.Auth, ruled); problem != "" {
				found.problemf("%s Calls of %s to it would be refused.", problem, who(user))
			}
		}
	}
}

// cmpAuth returns the sign-in of a server as rules see it.
func cmpAuth(auth string) string {
	if auth == "" {
		return config.MCPAuthNone
	}

	return auth
}
