package adminapi

import (
	"context"
	"fmt"
	"maps"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// CodeDeactivated is the code of the answer to someone the identity
	// provider disabled or deleted. The inference API uses the same one.
	CodeDeactivated = "account_deactivated"

	// CodeNotProvisioned is the code of the answer to someone the identity
	// provider never sent, on a gateway that lets in only those it sent.
	CodeNotProvisioned = "account_not_provisioned"
)

// NamedGroups returns the groups the rules of a configuration name, each
// with the places that name it, sorted.
func NamedGroups(configuration *config.Config) map[string][]string {
	named := map[string][]string{}

	add := func(place string, groups ...string) {
		for _, group := range groups {
			if group != "" && !slices.Contains(named[group], place) {
				named[group] = append(named[group], place)
			}
		}
	}

	add("auth.adminGroups", configuration.Auth.AdminGroups...)
	add("auth.viewerGroups", configuration.Auth.ViewerGroups...)

	for _, route := range configuration.Routes {
		add("routes", route.Groups...)
	}

	for _, policy := range configuration.DataPolicies {
		add("dataPolicies", policy.Groups...)
	}

	for _, grant := range configuration.ModelAccess.Grants {
		add("modelAccess.grants", grant.Group)
	}

	for _, one := range configuration.Budgets {
		for _, limit := range one.Limits {
			add("budgets."+one.Name, limit.Group)
		}
	}

	for _, places := range named {
		slices.Sort(places)
	}

	return named
}

// usedBy returns the places in the configuration that name a group, by its
// name or by an ID rules can use for it.
func (handler *Handler) usedBy(group v1alpha1.Group) []string {
	places := slices.Clone(handler.config.Groups[group.Name])

	if group.Source == v1alpha1.GroupSourceSCIM {
		byID := group.ExternalID
		if byID == "" {
			byID = group.ID
		}

		places = append(places, handler.config.Groups[byID]...)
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
		group.UsedBy = handler.usedBy(group)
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

	detail.UsedBy = handler.usedBy(detail.Group)

	if detail.People == nil {
		detail.People = []v1alpha1.GroupMember{}
	}

	return detail, nil
}

// groupWarnings names the rules that are for a group nobody has. They are
// asked for only where an identity provider sends groups: without that, a
// role nobody signed in with yet is nothing to warn about.
func (handler *Handler) groupWarnings(ctx context.Context, caller identity.Principal) ([]string, humane.Error) {
	if handler.config.KnownGroup == nil {
		return nil, nil
	}

	var unknown []string

	// Postgres knows the roles of people who sent a request. An admin who
	// only ever opened the web UI isn't among them, and has the role anyway.
	for _, name := range slices.Sorted(maps.Keys(handler.config.Groups)) {
		if !handler.config.KnownGroup(name) && !caller.InAny([]string{name}) {
			unknown = append(unknown, name)
		}
	}

	if len(unknown) == 0 {
		return nil, nil
	}

	// A group of tokens is no group of the directory, and Postgres knows
	// who signed in with it.
	unused, unusedErr := handler.store.UnusedGroups(ctx, unknown)
	if unusedErr != nil {
		return nil, unusedErr
	}

	warnings := make([]string, 0, min(len(unused), maxWarnings)+1)

	for _, name := range unused[:min(len(unused), maxWarnings)] {
		for _, place := range handler.config.Groups[name] {
			warnings = append(warnings, place+": nobody has the group "+name+
				". The identity provider sent no group with this name or ID, and nobody who sent a request has it as a role. Check the name, or use the ID the identity provider has for the group.")
		}
	}

	if more := len(unused) - maxWarnings; more > 0 {
		warnings = append(warnings, fmt.Sprintf("%d more groups that nobody has.", more))
	}

	return warnings, nil
}
