package adminapi

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
)

const (
	// CodeDeactivated is the code of the answer to someone the identity
	// provider disabled or deleted. The inference API uses the same one.
	CodeDeactivated = "account_deactivated"

	// CodeNotProvisioned is the code of the answer to someone the identity
	// provider never sent, on a gateway that lets in only those it sent.
	CodeNotProvisioned = "account_not_provisioned"

	// placeAdmins, placeViewers and placeReaders are the lists whose groups
	// give a role in the gateway.
	placeAdmins  = "auth.adminGroups"
	placeViewers = "auth.viewerGroups"
	placeReaders = "auth.contentReaders"

	// placePolicies is where a rule tests a person for a group.
	placePolicies = "policies"
)

// isRolePlace reports whether a place in the configuration gives a role in
// the gateway. A provisioned group counts there by its ID only. See
// identity.Principal.HasRole.
func isRolePlace(place string) bool {
	return place == placeAdmins || place == placeViewers || place == placeReaders
}

// ruleID returns the ID rules can name a provisioned group by: the one of
// the identity provider, and without one the ID the gateway gave.
func ruleID(group v1alpha1.Group) string {
	return cmp.Or(group.ExternalID, group.ID)
}

// givesRole reports whether a name in one of the role lists means a group.
func givesRole(group v1alpha1.Group, name string) bool {
	return group.Source != v1alpha1.GroupSourceSCIM || ruleID(group) == name
}

// NamedGroups returns the groups a configuration gives a role, each with
// the places that name it, sorted. What the rules of the policies give a
// group is asked per group. See ConfigView.Rules.
func NamedGroups(configuration *config.Config) map[string][]string {
	named := map[string][]string{}

	add := func(place string, groups ...string) {
		for _, group := range groups {
			if group != "" && !slices.Contains(named[group], place) {
				named[group] = append(named[group], place)
			}
		}
	}

	add(placeAdmins, configuration.Auth.AdminGroups...)
	add(placeViewers, configuration.Auth.ViewerGroups...)
	add(placeReaders, configuration.Auth.ContentReaders...)

	for _, places := range named {
		slices.Sort(places)
	}

	return named
}

// usedBy returns the places that mean a group, by its name or by an ID
// rules can use for it: the lists of the configuration that give a role,
// and the rules of the policies that give its people something. The name
// of a provisioned group means nothing where a role is given, and nothing
// at all if it looks like the ID of a group.
func (handler *Handler) usedBy(ctx context.Context, group v1alpha1.Group) []string {
	names := []string{group.Name}
	places := slices.Clone(handler.config.Groups[group.Name])

	if group.Source == v1alpha1.GroupSourceSCIM {
		places = slices.DeleteFunc(places, func(place string) bool { return isRolePlace(place) || directory.IsObjectID(group.Name) })
		places = append(places, handler.config.Groups[ruleID(group)]...)

		if directory.IsObjectID(group.Name) {
			names = nil
		}

		names = append(names, ruleID(group))
	}

	if handler.config.Rules != nil {
		for _, name := range names {
			places = append(places, handler.config.Rules(ctx, name)...)
		}
	}

	slices.Sort(places)

	return append([]string{}, slices.Compact(places)...)
}

// link matches provisioned users to the people who sent requests. A list
// is still right without it, only someone can be in it twice for a minute.
func (handler *Handler) link(ctx context.Context) {
	if handler.linker == nil {
		return
	}

	if linkErr := handler.linker.LinkDirectory(ctx, handler.issuer); linkErr != nil {
		handler.logger.Ctx(ctx).Warn("provisioned users were not matched before a list", zap.Error(linkErr))
	}
}

func (handler *Handler) groups(ctx context.Context, _ call) (reply, humane.Error) {
	handler.link(ctx)

	groups, groupsErr := handler.store.Groups(ctx)
	if groupsErr != nil {
		return nil, groupsErr
	}

	list := v1alpha1.GroupList{Items: make([]v1alpha1.Group, 0, len(groups))}

	for _, group := range groups {
		group.UsedBy = handler.usedBy(ctx, group)
		list.Items = append(list.Items, group)
	}

	return list, nil
}

func (handler *Handler) group(ctx context.Context, request call) (reply, humane.Error) {
	handler.link(ctx)

	detail, groupErr := handler.store.Group(ctx, request.PathValue("id"))
	if groupErr != nil {
		return nil, groupErr
	}

	detail.UsedBy = handler.usedBy(ctx, detail.Group)

	if detail.People == nil {
		detail.People = []v1alpha1.GroupMember{}
	}

	return detail, nil
}

// roleNames warns about the display names of provisioned groups in the lists
// that give a role, where only the ID of such a group counts.
func (handler *Handler) roleNames() []string {
	var warnings []string

	if handler.config.OnlyNamed == nil {
		return nil
	}

	for _, name := range slices.Sorted(maps.Keys(handler.config.Groups)) {
		if !handler.config.OnlyNamed(name) {
			continue
		}

		for _, place := range handler.config.Groups[name] {
			if isRolePlace(place) {
				warnings = append(warnings, place+": "+name+" is the display name of a provisioned group, which doesn't count here. "+
					"Use the ID the identity provider has for the group. A role of the token with this name counts.")
			}
		}
	}

	return warnings
}

// groupWarnings names the rules that are for a group nobody has. They are
// asked for only where an identity provider sends groups: without that, a
// role nobody signed in with yet is nothing to warn about.
func (handler *Handler) groupWarnings(ctx context.Context, caller identity.Principal) ([]string, humane.Error) {
	if handler.config.KnownGroup == nil {
		return nil, nil
	}

	warnings := handler.roleNames()

	// The groups the configuration gives a role, and the ones a rule of
	// the policies tests a person for.
	named := maps.Clone(handler.config.Groups)
	if named == nil {
		named = map[string][]string{}
	}

	if handler.config.Tested != nil {
		for _, group := range handler.config.Tested() {
			named[group] = append(slices.Clone(named[group]), placePolicies)
		}
	}

	var unknown []string

	// Postgres knows the roles of people who sent a request. An admin who
	// only ever opened the web UI isn't among them, and has the role anyway.
	for _, name := range slices.Sorted(maps.Keys(named)) {
		if !handler.config.KnownGroup(name) && !caller.InAny([]string{name}) {
			unknown = append(unknown, name)
		}
	}

	if len(unknown) == 0 {
		return warnings, nil
	}

	// A group of tokens is no group of the directory, and Postgres knows
	// who signed in with it.
	unused, unusedErr := handler.store.UnusedGroups(ctx, unknown)
	if unusedErr != nil {
		return nil, unusedErr
	}

	for _, name := range unused[:min(len(unused), maxWarnings)] {
		for _, place := range named[name] {
			warnings = append(warnings, place+": nobody has the group "+name+
				". The identity provider sent no group with this name or ID, and nobody who sent a request has it as a role. Check the name, or use the ID the identity provider has for the group.")
		}
	}

	if more := len(unused) - maxWarnings; more > 0 {
		warnings = append(warnings, fmt.Sprintf("%d more groups that nobody has.", more))
	}

	return warnings, nil
}
