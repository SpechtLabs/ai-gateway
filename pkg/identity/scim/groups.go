package scim

import (
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Audit actions of groups.
const (
	actionGroupCreate  = "scim.group.create"
	actionGroupUpdate  = "scim.group.update"
	actionGroupRename  = "scim.group.rename"
	actionGroupMembers = "scim.group.members"
	actionGroupDelete  = "scim.group.delete"
)

// groupOf reads from a resource what the gateway works with. The members
// are not part of the kept resource, so it takes them out and returns them.
func groupOf(resource object) (store.DirectoryGroup, []string, *failure) {
	protect(resource)

	key := find(resource, "members")
	given := resource[key]

	delete(resource, key)

	members, membersFailure := memberIDs(given)
	if membersFailure != nil {
		return store.DirectoryGroup{}, nil, membersFailure
	}

	group := store.DirectoryGroup{DisplayName: strings.TrimSpace(text(resource, "displayName")), ExternalID: text(resource, "externalId")}
	if group.DisplayName == "" {
		return store.DirectoryGroup{}, nil, refuse(http.StatusBadRequest, "invalidValue", "A group needs a displayName.")
	}

	group.Resource = encode(resource)

	return group, members, nil
}

// memberIDs reads members in any of the forms clients send: a list of
// objects with a `value`, one such object, or the IDs themselves.
func memberIDs(given any) ([]string, *failure) { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	var items []any

	switch value := given.(type) {
	case nil:
		return nil, nil
	case []any:
		items = value
	default:
		items = []any{value}
	}

	members := make([]string, 0, len(items))

	for _, item := range items {
		var member string

		switch value := item.(type) {
		case string:
			member = value
		case object:
			member = text(value, "value")
		}

		if strings.TrimSpace(member) == "" {
			return nil, refuse(http.StatusBadRequest, "invalidValue", "A member needs a value, which is the ID of a user.")
		}

		members = append(members, member)
	}

	return members, nil
}

func (request call) group(found store.DirectoryGroup, members bool) object {
	resource := stored(found.Resource)
	resource[keySchemas] = []string{schemaGroup}
	resource["id"] = found.ID
	resource["displayName"] = found.DisplayName
	resource[keyMeta] = meta("Group", request.base()+"/Groups/"+found.ID, found.Created, found.Changed)

	if !members {
		return resource
	}

	listed := make([]object, 0, len(found.Members))
	for _, member := range found.Members {
		listed = append(listed, object{"value": member.ID, "display": member.Name, "type": typeUser, "$ref": request.base() + "/Users/" + member.ID})
	}

	resource["members"] = listed

	return resource
}

func (server *Server) createGroup(request call) (reply, *failure) {
	resource, decodeFailure := decode(request.body)
	if decodeFailure != nil {
		return reply{}, decodeFailure
	}

	group, members, groupFailure := groupOf(resource)
	if groupFailure != nil {
		return reply{}, groupFailure
	}

	created, createErr := server.directory.CreateDirectoryGroup(request.ctx(), group, server.entry(request, actionGroupCreate, "", map[string]string{keyName: group.DisplayName}))
	if createErr != nil {
		return reply{}, failed(createErr)
	}

	if len(members) > 0 {
		filled, fillFailure := server.changeGroup(request, created.ID, func(kept object) (object, store.MemberChange, *failure) {
			return kept, store.MemberChange{Add: members}, nil
		})
		if fillFailure != nil {
			return reply{}, fillFailure
		}

		created = filled
	}

	server.changed()

	return reply{status: http.StatusCreated, body: request.group(server.withMembers(request, created), true), location: request.base() + "/Groups/" + created.ID}, nil
}

// withMembers reads the members of a group that was just written. If that
// fails, the group is answered without them, which a client may always get.
func (server *Server) withMembers(request call, group store.DirectoryGroup) store.DirectoryGroup {
	if group.MemberCount == 0 {
		return group
	}

	if full, readErr := server.directory.DirectoryGroup(request.ctx(), group.ID, true); readErr == nil {
		return full
	}

	return group
}

func (server *Server) readGroup(request call) (reply, *failure) {
	members := wants(request.request, "members")

	found, readErr := server.directory.DirectoryGroup(request.ctx(), request.request.PathValue("id"), members)
	if readErr != nil {
		return reply{}, failed(readErr)
	}

	return reply{status: http.StatusOK, body: request.group(found, members)}, nil
}

func groupFilter(filter string) (store.DirectoryFilter, bool, *failure) {
	var chosen store.DirectoryFilter

	if strings.TrimSpace(filter) == "" {
		return chosen, true, nil
	}

	conditions, either, valid := parseConditions(filter)
	if !valid || either {
		return chosen, false, unsupported(filter)
	}

	possible := true

	for _, wanted := range conditions {
		target, isPath := parsePath(wanted.attribute)
		if !isPath || target.sub != "" || len(target.filter) > 0 || (target.schema != "" && !strings.EqualFold(target.schema, schemaGroup)) {
			return chosen, false, unsupported(filter)
		}

		var field *string

		switch strings.ToLower(target.attribute) {
		case "displayname":
			field = &chosen.Name
		case "externalid":
			field = &chosen.ExternalID
		case "id":
			field = &chosen.ID
		default:
			return chosen, false, unsupported(filter)
		}

		if wanted.value == "" || (*field != "" && !strings.EqualFold(*field, wanted.value)) {
			possible = false
		}

		*field = wanted.value
	}

	return chosen, possible, nil
}

func (server *Server) listGroups(request call) (reply, *failure) {
	chosen, possible, filterFailure := groupFilter(request.request.URL.Query().Get("filter"))
	if filterFailure != nil {
		return reply{}, filterFailure
	}

	start, count, totalOnly, windowFailure := window(request.request)
	if windowFailure != nil {
		return reply{}, windowFailure
	}

	if !possible {
		return list(nil, 0, start), nil
	}

	chosen.Start, chosen.Count = start, count
	members := wants(request.request, "members")

	groups, total, findErr := server.directory.DirectoryGroups(request.ctx(), chosen, members && !totalOnly)
	if findErr != nil {
		return reply{}, failed(findErr)
	}

	resources := make([]object, 0, len(groups))

	for _, found := range groups {
		if !totalOnly {
			resources = append(resources, request.group(found, members))
		}
	}

	return list(resources, total, start), nil
}

// groupEntry is the audit entry of a change to a group.
func (server *Server) groupEntry(request call, before, after store.DirectoryGroup, members store.MemberChange, differing string) v1alpha1.AuditEntry {
	recorded := server.entry(request, actionGroupUpdate, before.ID, map[string]string{keyName: after.DisplayName})

	if !members.Empty() {
		recorded.Action = actionGroupMembers
		recorded.Details["added"], recorded.Details["removed"] = strconv.Itoa(len(members.Add)), strconv.Itoa(len(members.Remove))
		recorded.Details["replaced"] = strconv.FormatBool(members.Replace)
	}

	// A rename takes access away from rules that use the old name, so the
	// log says what the name was.
	if before.DisplayName != after.DisplayName {
		recorded.Action = actionGroupRename
		recorded.Details["from"], recorded.Details["to"] = before.DisplayName, after.DisplayName
	}

	if differing != "" {
		recorded.Details["changed"] = differing
	}

	return recorded
}

// changeGroup stores what work makes of a group and of its members.
func (server *Server) changeGroup(request call, identifier string, work func(resource object) (object, store.MemberChange, *failure)) (store.DirectoryGroup, *failure) {
	var problem *failure

	changed, changeErr := server.directory.ChangeDirectoryGroup(request.ctx(), identifier,
		func(before store.DirectoryGroup) (store.DirectoryGroup, store.MemberChange, *v1alpha1.AuditEntry, humane.Error) {
			kept := stored(before.Resource)

			resource, members, workErr := work(stored(before.Resource))
			if workErr != nil {
				problem = workErr

				return before, store.MemberChange{}, nil, errRefused
			}

			after, _, groupErr := groupOf(resource)
			if groupErr != nil {
				problem = groupErr

				return before, store.MemberChange{}, nil, errRefused
			}

			differing := changedKeys(kept, resource)
			if differing == "" && members.Empty() {
				return before, store.MemberChange{}, nil, nil
			}

			members.Strict = server.strict
			recorded := server.groupEntry(request, before, after, members, differing)

			return after, members, &recorded, nil
		})
	if problem != nil {
		return store.DirectoryGroup{}, problem
	}

	if changeErr != nil {
		return store.DirectoryGroup{}, failed(changeErr)
	}

	server.changed()

	return changed, nil
}

func (server *Server) replaceGroup(request call) (reply, *failure) {
	replacement, decodeFailure := decode(request.body)
	if decodeFailure != nil {
		return reply{}, decodeFailure
	}

	changed, changeFailure := server.changeGroup(request, request.request.PathValue("id"), func(object) (object, store.MemberChange, *failure) {
		// groupOf takes the members out of the resource, so read them from
		// a copy and leave the resource whole for the caller.
		_, members, groupFailure := groupOf(stored(encode(replacement)))
		if groupFailure != nil {
			return nil, store.MemberChange{}, groupFailure
		}

		// A PUT says what the group is, so members it doesn't name leave.
		return replacement, store.MemberChange{Replace: true, Add: members}, nil
	})
	if changeFailure != nil {
		return reply{}, changeFailure
	}

	return reply{status: http.StatusOK, body: request.group(server.withMembers(request, changed), true)}, nil
}

// memberSteps collects what the operations of a PATCH do to the members.
type memberSteps struct {
	change store.MemberChange
}

// take is asked about every target of a PATCH and handles the members.
func (steps *memberSteps) take(kind string, target path, value any) (bool, *failure) { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	if !strings.EqualFold(target.attribute, "members") || (target.schema != "" && !strings.EqualFold(target.schema, schemaGroup)) {
		return false, nil
	}

	if target.sub != "" {
		return true, refuse(http.StatusBadRequest, "invalidPath", "Members are added and removed as a whole.")
	}

	named, namedFailure := memberIDs(value)
	if namedFailure != nil {
		return true, namedFailure
	}

	for _, wanted := range target.filter {
		if !strings.EqualFold(wanted.attribute, "value") {
			return true, refuse(http.StatusBadRequest, "invalidFilter", fmt.Sprintf("Members can be chosen by `value` only, not by %q.", wanted.attribute))
		}

		named = append(named, wanted.value)
	}

	switch {
	case kind == opAdd && len(target.filter) == 0:
		steps.add(named)
	case kind == opReplace && len(target.filter) == 0:
		steps.change = store.MemberChange{Replace: true}
		steps.add(named)
	case kind == opRemove && len(named) == 0:
		// RFC 7644, section 3.5.2.2: a remove of `members` without a filter
		// and without values removes all of them.
		steps.change = store.MemberChange{Replace: true}
	case kind == opRemove:
		// Microsoft Entra names the members to remove in the value unless a
		// flag is set, where the RFC wants a filter. Both mean these members
		// and nobody else.
		steps.remove(named)
	default:
		return true, refuse(http.StatusBadRequest, "invalidPath", "Only a remove can choose members with a filter.")
	}

	return true, nil
}

func (steps *memberSteps) add(members []string) {
	for _, member := range members {
		steps.change.Remove = slices.DeleteFunc(steps.change.Remove, func(leaving string) bool { return leaving == member })

		if !slices.Contains(steps.change.Add, member) {
			steps.change.Add = append(steps.change.Add, member)
		}
	}
}

func (steps *memberSteps) remove(members []string) {
	for _, member := range members {
		steps.change.Add = slices.DeleteFunc(steps.change.Add, func(joining string) bool { return joining == member })

		if !slices.Contains(steps.change.Remove, member) {
			steps.change.Remove = append(steps.change.Remove, member)
		}
	}
}

func (server *Server) patchGroup(request call) (reply, *failure) {
	steps, decodeFailure := decodePatch(request.body)
	if decodeFailure != nil {
		return reply{}, decodeFailure
	}

	_, changeFailure := server.changeGroup(request, request.request.PathValue("id"), func(resource object) (object, store.MemberChange, *failure) {
		members := &memberSteps{}
		applyFailure := applyAll(resource, schemaGroup, steps, members.take)

		return resource, members.change, applyFailure
	})
	if changeFailure != nil {
		return reply{}, changeFailure
	}

	// Microsoft's guide asks for 204 here, and for no list of members.
	return reply{}, nil
}

func (server *Server) deleteGroup(request call) (reply, *failure) {
	identifier := request.request.PathValue("id")

	if deleteErr := server.directory.DeleteDirectoryGroup(request.ctx(), identifier, server.entry(request, actionGroupDelete, identifier, nil)); deleteErr != nil {
		return reply{}, failed(deleteErr)
	}

	server.changed()

	return reply{}, nil
}
