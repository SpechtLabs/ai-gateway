// Package access decides which models a person may use.
package access

import (
	"slices"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/match"
)

// Policy holds the model groups and the grants.
type Policy struct {
	groups map[string][]string
	rules  config.ModelAccess
}

// New returns the policy of the configuration.
func New(groups map[string][]string, rules config.ModelAccess) *Policy {
	return &Policy{groups: groups, rules: rules}
}

// Allows reports whether the person may use the model. A model in a
// restricted group needs a grant that names one of its restricted groups,
// whatever else matches.
func (policy *Policy) Allows(principal identity.Principal, model string) bool {
	granted := policy.granted(principal)

	restricted := false
	for _, group := range policy.rules.Restricted {
		if !match.Any(policy.groups[group], model) {
			continue
		}

		if slices.Contains(granted, group) {
			return true
		}

		restricted = true
	}

	if restricted {
		return false
	}

	return slices.ContainsFunc(granted, func(group string) bool {
		return match.Any(policy.groups[group], model)
	})
}

// granted returns the person's model groups. The default applies only when
// no grant does.
func (policy *Policy) granted(principal identity.Principal) []string {
	var groups []string

	matched := false
	for _, grant := range policy.rules.Grants {
		if grant.Group != "" && slices.Contains(principal.Groups, grant.Group) || grant.User != "" && principal.Is(grant.User) {
			matched = true

			groups = append(groups, grant.Models...)
		}
	}

	if !matched {
		return policy.rules.Default
	}

	return groups
}

// Restricted reports whether the model is in a group that is only open to
// people granted it by name.
func (policy *Policy) Restricted(model string) bool {
	return slices.ContainsFunc(policy.rules.Restricted, func(group string) bool {
		return match.Any(policy.groups[group], model)
	})
}

// Audience says who may use a model: everyone that no grant matches, and the
// groups of people whose grant covers it. Grants to single users are left
// out, because the answer is shown to everybody.
func (policy *Policy) Audience(model string) (bool, []string) {
	var groups []string

	for _, grant := range policy.rules.Grants {
		if grant.Group == "" || slices.Contains(groups, grant.Group) {
			continue
		}

		if policy.Allows(identity.Principal{Groups: []string{grant.Group}}, model) {
			groups = append(groups, grant.Group)
		}
	}

	return policy.Allows(identity.Principal{}, model), groups
}
