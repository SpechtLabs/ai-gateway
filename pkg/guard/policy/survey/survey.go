// Package survey asks the policies what they decide about everything the
// configuration names, because the rules of a policy can't be listed.
//
// A rule is code: it can depend on the person, the model, the client and
// anything else a kind shows it. So the only way to learn what the rules
// say is to ask them. A survey asks for every model of the inventory, every
// MCP server and every budget, once for a person without groups and once
// for each group it is given, as a person who is in that group alone. What
// it finds holds for these people. A rule that depends on something else,
// such as a single user, two groups together, or the client, is not
// covered, and the report says so.
//
//	survey.go  who is asked for, and what the rules say about a model
//	check.go   what doesn't fit between the rules and the configuration
package survey

import (
	"context"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/access"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
)

// Note says what a survey does not cover. Whoever shows what a survey
// found shows it too.
const Note = "The rules were asked for every model, MCP server and budget of the configuration, for a person without groups and for each known group alone. " +
	"Rules that depend on anything else, such as a single user, several groups together or the client, are not covered."

// Survey asks one set of policies about one configuration.
type Survey struct {
	settings *config.Config
	set      *policy.Set
	models   *access.Groups
	servers  *access.Groups
	people   []policy.User
}

// New returns a survey of the policies for the configuration. It asks for
// a person without groups, and for one person in each group alone: the
// given groups, the ones the configuration names, and the ones the text of
// the policies tests a person for.
func New(settings *config.Config, set *policy.Set, groups []string) *Survey {
	survey := &Survey{
		settings: settings, set: set,
		models:  access.New(settings.ModelGroups, settings.RestrictedModelGroups),
		servers: access.New(settings.MCP.Groups, settings.MCP.RestrictedGroups),
		people:  []policy.User{{}},
	}

	for _, group := range Groups(settings, slices.Concat(groups, set.Groups())...) {
		survey.people = append(survey.people, policy.User{Groups: []string{group}})
	}

	return survey
}

// Groups returns the groups of people the survey asks for, sorted.
func (survey *Survey) Groups() []string {
	groups := make([]string, 0, len(survey.people))

	for _, user := range survey.people {
		groups = append(groups, user.Groups...)
	}

	return groups
}

// Groups returns the groups of people a configuration names, and the given
// ones, sorted and without repeats: the groups that give a role in the
// gateway, and the groups an issuer gives everyone.
func Groups(settings *config.Config, more ...string) []string {
	groups := slices.Concat(settings.Auth.AdminGroups, settings.Auth.ViewerGroups, settings.Auth.ContentReaders, more)

	for _, issuer := range settings.Auth.Issuers {
		groups = append(groups, issuer.Groups...)
	}

	slices.Sort(groups)

	return slices.DeleteFunc(slices.Compact(groups), func(group string) bool { return group == "" })
}

// People returns who the survey asks for: a person without groups, then
// one for each group.
func (survey *Survey) People() []policy.User {
	return survey.people
}

// who names a person of the survey for a report.
func who(user policy.User) string {
	if len(user.Groups) == 0 {
		return "a person without groups"
	}

	return "the group " + user.Groups[0]
}

// Plan returns what the rules say about a model for one person.
func (survey *Survey) Plan(ctx context.Context, user policy.User, model string) (policy.Plan, humane.Error) {
	return survey.set.Model(ctx, user, model, survey.models.Of)
}

// Upstreams returns the upstreams the rules route a model to under its own
// name, for anybody of the survey, in the order they are first named. It
// is empty for a name that a rule answers with another model.
func (survey *Survey) Upstreams(ctx context.Context, model string) []string {
	var upstreams []string

	for _, user := range survey.people {
		plan, planErr := survey.Plan(ctx, user, model)
		if planErr != nil || len(plan.Chain) > 0 {
			continue
		}

		for _, step := range plan.Steps {
			if !slices.Contains(upstreams, step.Upstream) {
				upstreams = append(upstreams, step.Upstream)
			}
		}
	}

	return upstreams
}

// Routed reports whether the rules route the model to the upstream for
// anybody of the survey.
func (survey *Survey) Routed(ctx context.Context, model, upstream string) bool {
	return slices.Contains(survey.Upstreams(ctx, model), upstream)
}

// Names returns the names of the inventory that a rule answers with the
// given model, for anybody of the survey, in the order of the inventory.
func (survey *Survey) Names(ctx context.Context, model string) []string {
	var names []string

	for _, listed := range survey.settings.Models {
		if listed.Name == model || listed.Auto != nil {
			continue
		}

		for _, user := range survey.people {
			plan, planErr := survey.Plan(ctx, user, listed.Name)
			if planErr == nil && len(plan.Chain) > 0 && plan.Model == model {
				names = append(names, listed.Name)

				break
			}
		}
	}

	return names
}

// Audience says who of the survey may use which model. It asks the rules
// about access once per person when it is made.
type Audience struct {
	groups  []string
	granted []access.Granted
}

// Audience asks the rules about access for everybody of the survey. A
// person for whom they can't be evaluated may use nothing.
func (survey *Survey) Audience(ctx context.Context) *Audience {
	audience := &Audience{}

	for _, user := range survey.people {
		given, accessErr := survey.set.Access(ctx, policy.AccessInput{User: user})
		if accessErr != nil {
			given = policy.Access{}
		}

		group := ""
		if len(user.Groups) > 0 {
			group = user.Groups[0]
		}

		audience.groups, audience.granted = append(audience.groups, group), append(audience.granted, survey.models.For(given.Models))
	}

	return audience
}

// Of says who may use a model: whether a person without groups may, and
// the groups whose people may. Rules for single users are not found,
// which is right for an answer that everybody sees.
func (audience *Audience) Of(model string) (bool, []string) {
	var groups []string

	everyone := false

	for index, granted := range audience.granted {
		switch {
		case !granted.Allows(model):
		case audience.groups[index] == "":
			everyone = true
		default:
			groups = append(groups, audience.groups[index])
		}
	}

	return everyone, groups
}

// Gives returns what the rules give the people of one group beyond what a
// person without groups gets: the rules that grant them models or MCP
// servers, that give them a limit, or that route a model another way. Each
// is named by its kind and place, such as `access access/main.sigil:21`.
func (survey *Survey) Gives(ctx context.Context, group string) []string {
	nobody, member := policy.User{}, policy.User{Groups: []string{group}}

	var places []string

	add := func(kind, rule string, base []string) {
		place := kind + " " + rule
		if rule != "" && !slices.Contains(base, rule) && !slices.Contains(places, place) {
			places = append(places, place)
		}
	}

	baseAccess, memberAccess := survey.accessRules(ctx, nobody), survey.accessRules(ctx, member)
	for _, rule := range memberAccess {
		add("access", rule, baseAccess)
	}

	baseBudget, memberBudget := survey.budgetRules(ctx, nobody), survey.budgetRules(ctx, member)
	for _, rule := range memberBudget {
		add("budget", rule, baseBudget)
	}

	for _, model := range survey.settings.Models {
		baseModel, memberModel := survey.modelRules(ctx, nobody, model.Name), survey.modelRules(ctx, member, model.Name)
		for _, rule := range memberModel {
			add("models", rule, baseModel)
		}
	}

	slices.Sort(places)

	return places
}

func (survey *Survey) accessRules(ctx context.Context, user policy.User) []string {
	given, accessErr := survey.set.Access(ctx, policy.AccessInput{User: user})
	if accessErr != nil {
		return nil
	}

	rules := make([]string, 0, len(given.Models)+len(given.Servers))
	for _, grant := range slices.Concat(given.Models, given.Servers) {
		rules = append(rules, grant.Rule)
	}

	return rules
}

func (survey *Survey) budgetRules(ctx context.Context, user policy.User) []string {
	limits, limitErr := survey.set.Budgets(ctx, policy.BudgetInput{User: user})
	if limitErr != nil {
		return nil
	}

	rules := make([]string, 0, len(limits))
	for _, limit := range limits {
		rules = append(rules, limit.Rule)
	}

	return rules
}

func (survey *Survey) modelRules(ctx context.Context, user policy.User, model string) []string {
	plan, planErr := survey.Plan(ctx, user, model)
	if planErr != nil {
		return nil
	}

	rules := []string{plan.Rule}
	for _, hop := range plan.Chain {
		rules = append(rules, hop.Rule)
	}

	for _, requirement := range plan.Requirements {
		rules = append(rules, requirement.Rule)
	}

	return rules
}
