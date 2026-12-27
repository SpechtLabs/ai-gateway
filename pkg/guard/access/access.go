// Package access decides which models a person may use, from what the
// rules of the access policy grant them. It does the same for MCP servers,
// which follow the same rules.
package access

import (
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/match"
)

// Granted is what the rules give one person.
type Granted struct {
	grants []policy.Grant
}

// For returns what a person may use with the grants the rules give them.
func For(grants []policy.Grant) Granted {
	return Granted{grants: grants}
}

// Allows reports whether the person may use the model or the MCP server.
func (granted Granted) Allows(name string) bool {
	_, allowed := granted.Grant(name)

	return allowed
}

// Grant returns the grant that lets the person use the model or the MCP
// server: the first in the order of the rules that names it and doesn't
// leave it out. What one rule leaves out, another rule can still grant.
func (granted Granted) Grant(name string) (policy.Grant, bool) {
	for _, grant := range granted.grants {
		if Covers(grant, name) {
			return grant, true
		}
	}

	return policy.Grant{}, false
}

// Covers reports whether a grant names the model or the MCP server and
// doesn't leave it out.
func Covers(grant policy.Grant, name string) bool {
	return match.Any(grant.Names, name) && !match.Any(grant.Except, name)
}

// Pattern returns the name or pattern of a grant that covers the model or
// the MCP server, or nothing.
func Pattern(grant policy.Grant, name string) string {
	for _, pattern := range grant.Names {
		if match.Any([]string{pattern}, name) {
			return pattern
		}
	}

	return ""
}
