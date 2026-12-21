package mocks

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/id"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Directory keeps users and groups in memory, with the rules of the real
// one: no two users with one user name or external ID, no two groups with
// one name, a deleted user who stays and comes back, and a placeholder for
// a member who is named before the user arrives. It doesn't link users to
// people who sent requests, because it knows none.
type Directory struct {
	// Problem fails every method, if set.
	Problem humane.Error

	// RecordFunc replaces RecordDirectoryAccess, if set.
	RecordFunc func(ctx context.Context, entry v1alpha1.AuditEntry) humane.Error

	// PublishedFunc replaces PublishedDirectory, if set.
	PublishedFunc func(ctx context.Context, issuer string) (directory.Document, humane.Error)

	mutex   sync.Mutex
	users   map[string]*person
	groups  map[string]*circle
	entries []v1alpha1.AuditEntry
	calls   []string
}

// person is a user with what the real store keeps in columns of its own.
type person struct {
	store.DirectoryUser

	deleted, placeholder bool
}

// circle is a group with the IDs of its members.
type circle struct {
	store.DirectoryGroup

	members map[string]bool
}

var _ store.Directory = (*Directory)(nil)

// Entries returns the audit log, oldest first.
func (kept *Directory) Entries() []v1alpha1.AuditEntry {
	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	return slices.Clone(kept.entries)
}

// Calls returns the names of the methods that were called, in order.
func (kept *Directory) Calls() []string {
	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	return slices.Clone(kept.calls)
}

// begin records a call and takes the lock. The caller unlocks.
func (kept *Directory) begin(method string) humane.Error {
	kept.mutex.Lock()

	kept.calls = append(kept.calls, method)

	if kept.users == nil {
		kept.users, kept.groups = map[string]*person{}, map[string]*circle{}
	}

	return kept.Problem
}

func noSuch(kind string) humane.Error {
	return store.NotFound("There is no such "+kind+".", "Check the ID.")
}

// live returns a user who exists for a client.
func (kept *Directory) live(identifier string) (*person, humane.Error) {
	found, known := kept.users[identifier]
	if !known || found.deleted || found.placeholder {
		return nil, noSuch("user")
	}

	return found, nil
}

// sameUser reports whether two users would be one for the real store.
func sameUser(left, right store.DirectoryUser) bool {
	return strings.EqualFold(left.UserName, right.UserName) || (left.ExternalID != "" && left.ExternalID == right.ExternalID)
}

// CreateDirectoryUser implements store.Directory.
func (kept *Directory) CreateDirectoryUser(_ context.Context, user store.DirectoryUser, entry v1alpha1.AuditEntry) (store.DirectoryUser, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("CreateDirectoryUser"); problem != nil {
		return store.DirectoryUser{}, problem
	}

	user.ID = ""

	for _, identifier := range slices.Sorted(maps.Keys(kept.users)) {
		other := kept.users[identifier]
		if !sameUser(other.DirectoryUser, user) {
			continue
		}

		if !other.deleted && !other.placeholder {
			return store.DirectoryUser{}, store.Conflict("There is a user with this name or external ID already.", "Change the one that exists instead of creating it again.")
		}

		// The first one becomes this user, and the others give it their
		// memberships.
		if user.ID == "" {
			user.ID = identifier

			continue
		}

		for _, group := range kept.groups {
			if group.members[identifier] {
				delete(group.members, identifier)
				group.members[user.ID] = true
			}
		}

		delete(kept.users, identifier)
	}

	if user.ID == "" {
		user.ID = id.New()
	}

	user.Created, user.Changed = entry.At, entry.At
	kept.users[user.ID] = &person{DirectoryUser: user}

	entry.Target = user.ID
	kept.entries = append(kept.entries, entry)

	return user, nil
}

// DirectoryUser implements store.Directory.
func (kept *Directory) DirectoryUser(_ context.Context, identifier string) (store.DirectoryUser, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("DirectoryUser"); problem != nil {
		return store.DirectoryUser{}, problem
	}

	found, findErr := kept.live(identifier)
	if findErr != nil {
		return store.DirectoryUser{}, findErr
	}

	return found.DirectoryUser, nil
}

// window returns the part of a list a filter asks for.
func window(total int, filter store.DirectoryFilter) (int, int) {
	start := min(max(filter.Start, 1)-1, total)

	count := total - start
	if filter.Count > 0 {
		count = min(count, filter.Count)
	}

	return start, start + count
}

func matches(filter store.DirectoryFilter, identifier, external, name, email string) bool {
	return (filter.ID == "" || filter.ID == identifier) && (filter.ExternalID == "" || filter.ExternalID == external) &&
		(filter.Name == "" || strings.EqualFold(filter.Name, name)) && (filter.Email == "" || strings.EqualFold(filter.Email, email))
}

// DirectoryUsers implements store.Directory.
func (kept *Directory) DirectoryUsers(_ context.Context, filter store.DirectoryFilter) ([]store.DirectoryUser, int, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("DirectoryUsers"); problem != nil {
		return nil, 0, problem
	}

	found := []store.DirectoryUser{}

	for _, identifier := range slices.Sorted(maps.Keys(kept.users)) {
		user := kept.users[identifier]
		if !user.deleted && !user.placeholder && matches(filter, user.ID, user.ExternalID, user.UserName, user.Email) {
			found = append(found, user.DirectoryUser)
		}
	}

	from, to := window(len(found), filter)

	return found[from:to], len(found), nil
}

// ChangeDirectoryUser implements store.Directory.
func (kept *Directory) ChangeDirectoryUser(_ context.Context, identifier string,
	change func(store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error),
) (store.DirectoryUser, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("ChangeDirectoryUser"); problem != nil {
		return store.DirectoryUser{}, problem
	}

	found, findErr := kept.live(identifier)
	if findErr != nil {
		return store.DirectoryUser{}, findErr
	}

	after, entry, changeErr := change(found.DirectoryUser)
	if changeErr != nil {
		return store.DirectoryUser{}, changeErr
	}

	if entry == nil {
		return found.DirectoryUser, nil
	}

	for other, user := range kept.users {
		if other != identifier && !user.deleted && !user.placeholder && sameUser(user.DirectoryUser, after) {
			return store.DirectoryUser{}, store.Conflict("There is a user with this name or external ID already.", "Choose another.")
		}
	}

	after.ID, after.Created, after.Changed = found.ID, found.Created, entry.At
	found.DirectoryUser = after
	kept.entries = append(kept.entries, *entry)

	return after, nil
}

// DeleteDirectoryUser implements store.Directory.
func (kept *Directory) DeleteDirectoryUser(_ context.Context, identifier string, entry v1alpha1.AuditEntry) humane.Error {
	defer kept.mutex.Unlock()

	if problem := kept.begin("DeleteDirectoryUser"); problem != nil {
		return problem
	}

	found, findErr := kept.live(identifier)
	if findErr != nil {
		return findErr
	}

	found.deleted, found.Changed = true, entry.At

	for _, group := range kept.groups {
		delete(group.members, identifier)
	}

	kept.entries = append(kept.entries, entry)

	return nil
}

// CreateDirectoryGroup implements store.Directory.
func (kept *Directory) CreateDirectoryGroup(_ context.Context, group store.DirectoryGroup, members store.MemberChange, entry v1alpha1.AuditEntry) (store.DirectoryGroup, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("CreateDirectoryGroup"); problem != nil {
		return store.DirectoryGroup{}, problem
	}

	if kept.taken("", group) {
		return store.DirectoryGroup{}, store.Conflict("There is a group with this name or external ID already.", "Change the one that exists instead of creating it again.")
	}

	joined, joinErr := kept.join(nil, members, entry.At)
	if joinErr != nil {
		return store.DirectoryGroup{}, joinErr
	}

	group.ID, group.Created, group.Changed, group.Members, group.MemberCount = id.New(), entry.At, entry.At, nil, 0
	kept.groups[group.ID] = &circle{DirectoryGroup: group, members: joined}

	entry.Target = group.ID
	kept.entries = append(kept.entries, entry)

	return kept.shown(kept.groups[group.ID], false), nil
}

// taken reports whether another group has the name or the external ID.
func (kept *Directory) taken(own string, group store.DirectoryGroup) bool {
	for identifier, other := range kept.groups {
		if identifier != own && (strings.EqualFold(other.DisplayName, group.DisplayName) || (group.ExternalID != "" && other.ExternalID == group.ExternalID)) {
			return true
		}
	}

	return false
}

// shown returns a group as a caller sees it.
func (kept *Directory) shown(group *circle, members bool) store.DirectoryGroup {
	shown := group.DirectoryGroup
	shown.Members = nil

	for _, identifier := range slices.Sorted(maps.Keys(group.members)) {
		user := kept.users[identifier]
		if user.placeholder || user.deleted {
			continue
		}

		shown.MemberCount++

		if members {
			shown.Members = append(shown.Members, store.DirectoryMember{ID: identifier, Name: user.UserName})
		}
	}

	return shown
}

// DirectoryGroup implements store.Directory.
func (kept *Directory) DirectoryGroup(_ context.Context, identifier string, members bool) (store.DirectoryGroup, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("DirectoryGroup"); problem != nil {
		return store.DirectoryGroup{}, problem
	}

	found, known := kept.groups[identifier]
	if !known {
		return store.DirectoryGroup{}, noSuch("group")
	}

	return kept.shown(found, members), nil
}

// DirectoryGroups implements store.Directory.
func (kept *Directory) DirectoryGroups(_ context.Context, filter store.DirectoryFilter, members bool) ([]store.DirectoryGroup, int, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("DirectoryGroups"); problem != nil {
		return nil, 0, problem
	}

	found := []store.DirectoryGroup{}

	for _, identifier := range slices.Sorted(maps.Keys(kept.groups)) {
		group := kept.groups[identifier]
		if matches(filter, group.ID, group.ExternalID, group.DisplayName, "") {
			found = append(found, kept.shown(group, members))
		}
	}

	from, to := window(len(found), filter)

	return found[from:to], len(found), nil
}

// ChangeDirectoryGroup implements store.Directory.
func (kept *Directory) ChangeDirectoryGroup(_ context.Context, identifier string,
	change func(store.DirectoryGroup) (store.DirectoryGroup, store.MemberChange, *v1alpha1.AuditEntry, humane.Error),
) (store.DirectoryGroup, humane.Error) {
	defer kept.mutex.Unlock()

	if problem := kept.begin("ChangeDirectoryGroup"); problem != nil {
		return store.DirectoryGroup{}, problem
	}

	found, known := kept.groups[identifier]
	if !known {
		return store.DirectoryGroup{}, noSuch("group")
	}

	after, members, entry, changeErr := change(kept.shown(found, false))
	if changeErr != nil {
		return store.DirectoryGroup{}, changeErr
	}

	if entry == nil {
		return kept.shown(found, false), nil
	}

	if kept.taken(identifier, after) {
		return store.DirectoryGroup{}, store.Conflict("There is a group with this name or external ID already.", "Choose another.")
	}

	joined, joinErr := kept.join(found.members, members, entry.At)
	if joinErr != nil {
		return store.DirectoryGroup{}, joinErr
	}

	after.ID, after.Created, after.Changed = found.ID, found.Created, entry.At
	found.DirectoryGroup, found.members = after, joined
	kept.entries = append(kept.entries, *entry)

	return kept.shown(found, false), nil
}

// join applies a change to the members of a group and returns the new ones.
func (kept *Directory) join(before map[string]bool, change store.MemberChange, now time.Time) (map[string]bool, humane.Error) {
	after := map[string]bool{}

	if !change.Replace {
		for member := range before {
			after[member] = true
		}
	}

	maps.DeleteFunc(after, func(identifier string, _ bool) bool {
		return slices.ContainsFunc(change.Remove, func(leaving string) bool { return kept.isMeant(identifier, leaving) })
	})

	for _, member := range change.Add {
		known := kept.member(member)

		if known == "" && (change.Strict || strings.TrimSpace(member) == "") {
			return nil, store.Invalid("There is no user \""+member+"\" to add to the group.", "Create the user first.")
		}

		if known == "" {
			known = id.New()
			kept.users[known] = &person{ID: known, ExternalID: member, UserName: member, Created: now, Changed: now, placeholder: true}
		}

		after[known] = true
	}

	return after, nil
}

// isMeant reports whether a member value means a user, by ID, external ID or
// user name.
func (kept *Directory) isMeant(identifier, value string) bool {
	user := kept.users[identifier]

	return strings.EqualFold(identifier, value) || user.ExternalID == value || strings.EqualFold(user.UserName, value)
}

// member returns the ID of the user a member value means, or nothing.
func (kept *Directory) member(value string) string {
	if _, known := kept.users[value]; known {
		return value
	}

	found := ""

	for _, identifier := range slices.Sorted(maps.Keys(kept.users)) {
		user := kept.users[identifier]
		if (user.ExternalID == value || strings.EqualFold(user.UserName, value)) && (found == "" || !user.deleted) {
			found = identifier
		}
	}

	return found
}

// DeleteDirectoryGroup implements store.Directory.
func (kept *Directory) DeleteDirectoryGroup(_ context.Context, identifier string, entry v1alpha1.AuditEntry) humane.Error {
	defer kept.mutex.Unlock()

	if problem := kept.begin("DeleteDirectoryGroup"); problem != nil {
		return problem
	}

	if _, known := kept.groups[identifier]; !known {
		return noSuch("group")
	}

	delete(kept.groups, identifier)
	kept.entries = append(kept.entries, entry)

	return nil
}

// LinkDirectory implements store.Directory. It only records the call.
func (kept *Directory) LinkDirectory(context.Context, string) humane.Error {
	defer kept.mutex.Unlock()

	return kept.begin("LinkDirectory")
}

// RecordDirectoryAccess implements store.Directory.
func (kept *Directory) RecordDirectoryAccess(ctx context.Context, entry v1alpha1.AuditEntry) humane.Error {
	if problem := kept.begin("RecordDirectoryAccess"); problem != nil {
		kept.mutex.Unlock()

		return problem
	}

	record := kept.RecordFunc
	kept.mutex.Unlock()

	if record != nil {
		if recordErr := record(ctx, entry); recordErr != nil {
			return recordErr
		}
	}

	kept.mutex.Lock()
	defer kept.mutex.Unlock()

	kept.entries = append(kept.entries, entry)

	return nil
}

// PublishedDirectory implements store.Directory.
func (kept *Directory) PublishedDirectory(ctx context.Context, issuer string) (directory.Document, humane.Error) {
	if problem := kept.begin("PublishedDirectory"); problem != nil {
		kept.mutex.Unlock()

		return directory.Document{}, problem
	}

	if kept.PublishedFunc != nil {
		kept.mutex.Unlock()

		return kept.PublishedFunc(ctx, issuer)
	}

	defer kept.mutex.Unlock()

	document := directory.Document{}
	places := map[string]int{}

	for _, identifier := range slices.Sorted(maps.Keys(kept.groups)) {
		group := kept.groups[identifier]
		places[identifier] = len(document.Groups)
		document.Groups = append(document.Groups, directory.Group{ID: cmp.Or(group.ExternalID, group.ID), Name: group.DisplayName})
	}

	for _, identifier := range slices.Sorted(maps.Keys(kept.users)) {
		user := kept.users[identifier]
		entry := directory.User{ExternalID: user.ExternalID, UserName: user.UserName, Email: user.Email, Inactive: !user.Active && !user.placeholder, Deleted: user.deleted}

		for _, group := range slices.Sorted(maps.Keys(kept.groups)) {
			if kept.groups[group].members[identifier] {
				entry.Groups = append(entry.Groups, places[group])
			}
		}

		document.Users = append(document.Users, entry)
	}

	return document, nil
}
