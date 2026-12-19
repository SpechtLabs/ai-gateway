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
