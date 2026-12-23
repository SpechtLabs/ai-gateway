// Package access decides which MCP servers a person may use.
package access

import (
	"slices"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/match"
)

// Policy holds the groups of servers and the grants.
type Policy struct {
	groups map[string][]string
	rules  config.MCPAccess
}

// New returns the policy of the configuration.
func New(settings config.MCP) *Policy {
	return &Policy{groups: settings.Groups, rules: settings.Access}
}

// GroupsOf returns the groups of servers a server belongs to, by name.
func (policy *Policy) GroupsOf(server string) []string {
	var groups []string

	for name, patterns := range policy.groups {
		if match.Any(patterns, server) {
			groups = append(groups, name)
		}
	}

	slices.Sort(groups)

	return groups
}

// Allows reports whether the person may use the server. Without any group,
// every server is open to everyone who can sign in. A server in a
// restricted group needs a grant that names one of its restricted groups,
// whatever else matches.
func (policy *Policy) Allows(principal identity.Principal, server string) bool {
	if len(policy.groups) == 0 {
		return true
	}

	granted := policy.granted(principal)

	restricted := false
	for _, group := range policy.rules.Restricted {
		if !match.Any(policy.groups[group], server) {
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
		return match.Any(policy.groups[group], server)
	})
}

// granted returns the person's groups of servers. The default applies only
// when no grant does.
func (policy *Policy) granted(principal identity.Principal) []string {
	var groups []string

	matched := false
	for _, grant := range policy.rules.Grants {
		if grant.Group != "" && slices.Contains(principal.Groups, grant.Group) || grant.User != "" && principal.Is(grant.User) {
			matched = true

			groups = append(groups, grant.Servers...)
		}
	}

	if !matched {
		return policy.rules.Default
	}

	return groups
}
