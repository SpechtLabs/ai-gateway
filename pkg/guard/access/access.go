// Package access decides which models a person may use, from the model
// groups the rules of the access policy give them. It does the same for
// groups of MCP servers, which follow the same rules.
package access

import (
	"slices"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/match"
)

// Groups holds the groups of the configuration and which of them are
// restricted. It never changes.
type Groups struct {
	patterns   map[string][]string
	restricted []string
}

// New returns the groups of the configuration. A restricted group is only
// open to people a rule grants it to by name: its models are left out of
// every wider group.
func New(patterns map[string][]string, restricted []string) *Groups {
	return &Groups{patterns: patterns, restricted: restricted}
}

// Of returns the groups a model is in, sorted.
func (groups *Groups) Of(model string) []string {
	var found []string

	for name, patterns := range groups.patterns {
		if match.Any(patterns, model) {
			found = append(found, name)
		}
	}

	slices.Sort(found)

	return found
}

// Restricted reports whether the model is in a group that is only open to
// people granted it by name.
func (groups *Groups) Restricted(model string) bool {
	return slices.ContainsFunc(groups.restricted, func(group string) bool {
		return match.Any(groups.patterns[group], model)
	})
}

// Granted is what the rules give one person.
type Granted struct {
	groups *Groups
	grants []policy.Grant
}

// For returns what a person may use with the grants the rules give them.
func (groups *Groups) For(grants []policy.Grant) Granted {
	return Granted{groups: groups, grants: grants}
}

// Allows reports whether the person may use the model.
func (granted Granted) Allows(model string) bool {
	_, allowed := granted.Grant(model)

	return allowed
}

// Grant returns the grant that lets the person use the model: the first in
// the order of the rules whose group covers it. A model in a restricted
// group needs a grant that names one of its restricted groups, whatever
// else covers it.
func (granted Granted) Grant(model string) (policy.Grant, bool) {
	restricted := granted.groups.Restricted(model)

	for _, grant := range granted.grants {
		if restricted && !slices.Contains(granted.groups.restricted, grant.Group) {
			continue
		}

		if match.Any(granted.groups.patterns[grant.Group], model) {
			return grant, true
		}
	}

	return policy.Grant{}, false
}
