package config

import (
	"fmt"
	"slices"
	"strings"
)

// Warnings returns what is allowed and probably not meant.
//
// A rule for a single user can leave out the issuer, and then it means the
// user of every issuer who has this ID or this sign-in name. That is fine
// with one issuer. With several, one that lets people choose their name lets
// them choose the rule as well.
func (config *Config) Warnings() []string {
	if len(config.Auth.Issuers) < 2 { //nolint:mnd // Several are two or more.
		return nil
	}

	var warnings []string

	check := func(place, user string) {
		if user == "" || slices.ContainsFunc(config.Auth.Issuers, func(issuer Issuer) bool { return strings.HasPrefix(user, issuer.Name+":") }) {
			return
		}

		warnings = append(warnings, fmt.Sprintf("%s: the user %q has no issuer, so the rule is for whoever has this ID or name at any of the %d issuers. Write %q with the user's ID.",
			place, user, len(config.Auth.Issuers), config.Auth.Issuers[0].Name+":<ID>"))
	}

	for _, grant := range config.ModelAccess.Grants {
		check("modelAccess.grants", grant.User)
	}

	for _, budget := range config.Budgets {
		for _, limit := range budget.Limits {
			check("budgets."+budget.Name, limit.User)
		}
	}

	return warnings
}
