package scim

import (
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Audit actions of users.
const (
	actionUserCreate     = "scim.user.create"
	actionUserUpdate     = "scim.user.update"
	actionUserDeactivate = "scim.user.deactivate"
	actionUserReactivate = "scim.user.reactivate"
	actionUserDelete     = "scim.user.delete"
)

// errRefused stands in for a failure inside a change of the store, which
// only passes on errors of its own kind.
var errRefused = humane.New("The request was refused.", "See the answer to the request.")

// isActive reads whether a user may come in. A resource that doesn't say it
// leaves that as it was. A value that means nothing is refused: it must not
// let in somebody who was disabled.
func isActive(resource object, before bool) (bool, *failure) {
	given, said := resource[find(resource, "active")]
	if !said {
		return before, nil
	}

	switch active := given.(type) {
	case bool:
		return active, nil
	case string:
		// Microsoft Entra sends the text "False" unless a flag is set.
		if strings.EqualFold(active, "true") || strings.EqualFold(active, "false") {
			return strings.EqualFold(active, "true"), nil
		}
	}

	return false, refuse(http.StatusBadRequest, "invalidValue", "The value of `active` has to be true or false.")
}

// userOf reads from a resource what the gateway works with, and leaves the
// resource in the form it is kept in. active is whether the user could come
// in so far, for a resource that doesn't say it.
func userOf(resource object, active bool) (store.DirectoryUser, *failure) {
	protect(resource)

	user := store.DirectoryUser{
		UserName: strings.TrimSpace(text(resource, "userName")), ExternalID: text(resource, "externalId"),
		DisplayName: text(resource, "displayName"), Email: workEmail(resource),
	}

	if user.UserName == "" {
		return store.DirectoryUser{}, refuse(http.StatusBadRequest, "invalidValue", "A user needs a userName.")
	}

	if name, hasName := resource[find(resource, keyName)].(object); hasName && user.DisplayName == "" {
		user.DisplayName = text(name, "formatted")
	}

	var activeFailure *failure
	if user.Active, activeFailure = isActive(resource, active); activeFailure != nil {
		return store.DirectoryUser{}, activeFailure
	}

	delete(resource, find(resource, "active"))
	resource["active"] = user.Active
	user.Resource = encode(resource)

	return user, nil
}

// workEmail returns the work address of a user: the one of type `work`,
// else the primary one, else the first.
func workEmail(resource object) string {
	emails, _ := resource[find(resource, "emails")].([]any)

	var primary, first string

	for _, item := range emails {
		entry, isObject := item.(object)
		if !isObject {
			continue
		}

		address := text(entry, "value")

		if strings.EqualFold(text(entry, "type"), "work") && address != "" {
			return address
		}

		if isPrimary, _ := entry[find(entry, "primary")].(bool); isPrimary && primary == "" {
			primary = address
		}

		if first == "" {
			first = address
		}
	}

	if primary != "" {
		return primary
	}

	return first
}

func (request call) user(found store.DirectoryUser) object {
	resource := stored(found.Resource)
	resource[keySchemas] = schemasOf(schemaUser, resource)
	resource["id"] = found.ID
	resource["active"] = found.Active
	resource[keyMeta] = meta(typeUser, request.base()+"/Users/"+found.ID, found.Created, found.Changed)

	return resource
}

func (server *Server) createUser(request call) (reply, *failure) {
	resource, decodeFailure := decode(request.body)
	if decodeFailure != nil {
		return reply{}, decodeFailure
	}

	user, userFailure := userOf(resource, true)
	if userFailure != nil {
		return reply{}, userFailure
	}

	created, createErr := server.directory.CreateDirectoryUser(request.ctx(), user, server.entry(request, actionUserCreate, "", map[string]string{"userName": user.UserName}))
	if createErr != nil {
		return reply{}, failed(createErr)
	}

	server.changed()

	return reply{status: http.StatusCreated, body: request.user(created), location: request.base() + "/Users/" + created.ID}, nil
}

func (server *Server) readUser(request call) (reply, *failure) {
	found, readErr := server.directory.DirectoryUser(request.ctx(), request.request.PathValue("id"))
	if readErr != nil {
		return reply{}, failed(readErr)
	}

	return reply{status: http.StatusOK, body: request.user(found)}, nil
}

// userFilter turns a filter into a question for the store. The second
// result is false when no user can match.
func userFilter(filter string) (store.DirectoryFilter, bool, *failure) {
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
		if !isPath || (target.schema != "" && !strings.EqualFold(target.schema, schemaUser)) {
			return chosen, false, unsupported(filter)
		}

		field := userField(&chosen, target)
		if field == nil {
			return chosen, false, unsupported(filter)
		}

		// An empty value matches nobody, and neither do two values at once.
		if wanted.value == "" || (*field != "" && !strings.EqualFold(*field, wanted.value)) {
			possible = false
		}

		*field = wanted.value
	}

	return chosen, possible, nil
}

// userField is the part of a filter that a path asks for, or nil for a path
// users can't be found by.
func userField(chosen *store.DirectoryFilter, target path) *string {
	switch name := strings.ToLower(target.attribute + "." + target.sub); {
	case name == "username.":
		return &chosen.Name
	case name == "externalid.":
		return &chosen.ExternalID
	case name == "id.":
		return &chosen.ID
	case name == "emails.value" && (len(target.filter) == 0 || workOnly(target)):
		return &chosen.Email
	default:
		return nil
	}
}

// workOnly reports whether a filter of emails is the one for the work
// address.
func workOnly(target path) bool {
	return len(target.filter) == 1 && strings.EqualFold(target.filter[0].attribute, "type") && strings.EqualFold(target.filter[0].value, "work")
}

func (server *Server) listUsers(request call) (reply, *failure) {
	chosen, possible, filterFailure := userFilter(request.request.URL.Query().Get("filter"))
	if filterFailure != nil {
		return reply{}, filterFailure
	}

	start, count, totalOnly, windowFailure := window(request.request)
	if windowFailure != nil {
		return reply{}, windowFailure
	}

	// A filter nobody matches is answered with an empty list, not with
	// 404: Microsoft Entra asks for a user that can't exist to test the
	// connection, and takes the app out of service on a 404.
	if !possible {
		return list(nil, 0, start), nil
	}

	chosen.Start, chosen.Count = start, count

	users, total, findErr := server.directory.DirectoryUsers(request.ctx(), chosen)
	if findErr != nil {
		return reply{}, failed(findErr)
	}

	resources := make([]object, 0, len(users))

	for _, found := range users {
		if !totalOnly {
			resources = append(resources, request.user(found))
		}
	}

	return list(resources, total, start), nil
}

// userAction names a change to a user for the audit log.
func userAction(before, after store.DirectoryUser) string {
	switch {
	case before.Active && !after.Active:
		return actionUserDeactivate
	case !before.Active && after.Active:
		return actionUserReactivate
	default:
		return actionUserUpdate
	}
}

// changeUser stores what work makes of a user. work gets the resource as it
// is kept and changes it.
func (server *Server) changeUser(request call, work func(resource object) (object, *failure)) (reply, *failure) {
	var problem *failure

	changed, changeErr := server.directory.ChangeDirectoryUser(request.ctx(), request.request.PathValue("id"),
		func(before store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error) {
			resource, workErr := work(stored(before.Resource))
			if workErr != nil {
				problem = workErr

				return before, nil, errRefused
			}

			after, userErr := userOf(resource, before.Active)
			if userErr != nil {
				problem = userErr

				return before, nil, errRefused
			}

			differing := changedKeys(stored(before.Resource), resource)
			if differing == "" {
				return before, nil, nil
			}

			recorded := server.entry(request, userAction(before, after), before.ID, map[string]string{"userName": after.UserName, "changed": differing})

			return after, &recorded, nil
		})
	if problem != nil {
		return reply{}, problem
	}

	if changeErr != nil {
		return reply{}, failed(changeErr)
	}

	server.changed()

	return reply{status: http.StatusOK, body: request.user(changed)}, nil
}

func (server *Server) replaceUser(request call) (reply, *failure) {
	replacement, decodeFailure := decode(request.body)
	if decodeFailure != nil {
		return reply{}, decodeFailure
	}

	return server.changeUser(request, func(object) (object, *failure) { return replacement, nil })
}

func (server *Server) patchUser(request call) (reply, *failure) {
	steps, decodeFailure := decodePatch(request.body)
	if decodeFailure != nil {
		return reply{}, decodeFailure
	}

	return server.changeUser(request, func(resource object) (object, *failure) {
		nothing := func(string, path, any) (bool, *failure) { return false, nil } //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.

		return resource, applyAll(resource, schemaUser, steps, nothing)
	})
}

func (server *Server) deleteUser(request call) (reply, *failure) {
	identifier := request.request.PathValue("id")

	if deleteErr := server.directory.DeleteDirectoryUser(request.ctx(), identifier, server.entry(request, actionUserDelete, identifier, nil)); deleteErr != nil {
		return reply{}, failed(deleteErr)
	}

	server.changed()

	return reply{}, nil
}
