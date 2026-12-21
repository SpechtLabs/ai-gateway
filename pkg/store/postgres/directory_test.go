package postgres_test

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

func entry(action string) v1alpha1.AuditEntry {
	return v1alpha1.AuditEntry{At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC), Actor: "scim:entra", Action: action}
}

func person(name, external string) store.DirectoryUser {
	return store.DirectoryUser{ExternalID: external, UserName: name, Email: name, Active: true, Resource: []byte(`{"userName":"` + name + `"}`)}
}

func mustUser(t *testing.T, database *postgres.Database, user store.DirectoryUser) store.DirectoryUser {
	t.Helper()

	created, createErr := database.CreateDirectoryUser(t.Context(), user, entry("scim.user.create"))
	if createErr != nil {
		t.Fatal(createErr.Display())
	}

	return created
}

func mustGroup(t *testing.T, database *postgres.Database, name, external string, members ...string) store.DirectoryGroup {
	t.Helper()

	created, createErr := database.CreateDirectoryGroup(t.Context(), store.DirectoryGroup{ExternalID: external, DisplayName: name, Resource: []byte(`{}`)}, store.MemberChange{}, entry("scim.group.create"))
	if createErr != nil {
		t.Fatal(createErr.Display())
	}

	if len(members) > 0 {
		if joinErr := join(t, database, created.ID, store.MemberChange{Add: members}); joinErr != nil {
			t.Fatal(joinErr.Display())
		}
	}

	return created
}

func join(t *testing.T, database *postgres.Database, group string, change store.MemberChange) humane.Error {
	t.Helper()

	_, changeErr := database.ChangeDirectoryGroup(t.Context(), group, func(before store.DirectoryGroup) (store.DirectoryGroup, store.MemberChange, *v1alpha1.AuditEntry, humane.Error) {
		recorded := entry("scim.group.members")

		return before, change, &recorded, nil
	})

	return changeErr
}

func memberNames(t *testing.T, database *postgres.Database, group string) []string {
	t.Helper()

	found, readErr := database.DirectoryGroup(t.Context(), group, true)
	if readErr != nil {
		t.Fatal(readErr.Display())
	}

	names := make([]string, 0, len(found.Members))
	for _, member := range found.Members {
		names = append(names, member.Name)
	}

	slices.Sort(names)

	if found.MemberCount != len(names) {
		t.Errorf("the group counts %d members and lists %d", found.MemberCount, len(names))
	}

	return names
}

func TestDirectoryUsers(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	ada := mustUser(t, database, person("ada@example.com", "object-ada"))

	t.Run("a second user with the name in another case, or with the external ID, is a conflict", func(t *testing.T) {
		for _, again := range []store.DirectoryUser{person("ADA@example.com", "other"), person("other@example.com", "object-ada")} {
			_, createErr := database.CreateDirectoryUser(t.Context(), again, entry("scim.user.create"))
			if _, isConflict := errors.AsType[*store.ConflictError](createErr); !isConflict {
				t.Errorf("creating %+v = %v, want a conflict", again, createErr)
			}
		}
	})

	t.Run("filters", func(t *testing.T) {
		mustUser(t, database, person("grace@example.com", "object-grace"))

		cases := []struct {
			name   string
			filter store.DirectoryFilter
			want   int
		}{
			{name: "everyone", filter: store.DirectoryFilter{}, want: 2},
			{name: "user name without case", filter: store.DirectoryFilter{Name: "Ada@Example.com"}, want: 1},
			{name: "external ID", filter: store.DirectoryFilter{ExternalID: "object-ada"}, want: 1},
			{name: "email", filter: store.DirectoryFilter{Email: "ADA@example.com"}, want: 1},
			{name: "both have to match", filter: store.DirectoryFilter{Name: "ada@example.com", ExternalID: "object-grace"}, want: 0},
			{name: "an ID that is no UUID", filter: store.DirectoryFilter{ID: "23B51B0E5D7AE9110A49411D@7cca"}, want: 0},
			{name: "nobody", filter: store.DirectoryFilter{Name: "non-existent user"}, want: 0},
		}

		for _, tc := range cases {
			users, total, findErr := database.DirectoryUsers(t.Context(), tc.filter)
			if findErr != nil || len(users) != tc.want || total != tc.want {
				t.Errorf("%s: %d users of %d, %v, want %d", tc.name, len(users), total, findErr, tc.want)
			}
		}

		page, total, _ := database.DirectoryUsers(t.Context(), store.DirectoryFilter{Start: 2, Count: 1})
		if len(page) != 1 || total != 2 {
			t.Errorf("the second page has %d of %d", len(page), total)
		}
	})

	t.Run("a change without an entry stores nothing, one with an entry does", func(t *testing.T) {
		same, changeErr := database.ChangeDirectoryUser(t.Context(), ada.ID, func(before store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error) {
			before.Active = false

			return before, nil, nil
		})
		if changeErr != nil || !same.Active {
			t.Fatalf("user = %+v, %v", same, changeErr)
		}

		disabled, changeErr := database.ChangeDirectoryUser(t.Context(), ada.ID, func(before store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error) {
			before.Active = false
			recorded := entry("scim.user.deactivate")
			recorded.Target = before.ID

			return before, &recorded, nil
		})
		if changeErr != nil || disabled.Active || disabled.ID != ada.ID {
			t.Fatalf("user = %+v, %v", disabled, changeErr)
		}

		audited, auditErr := database.Audit(t.Context(), "")
		if auditErr != nil || !slices.ContainsFunc(audited.Items, func(item v1alpha1.AuditEntry) bool {
			return item.Action == "scim.user.deactivate" && item.Target == ada.ID && item.Actor == "scim:entra"
		}) {
			t.Errorf("the audit log lacks the change: %+v, %v", audited.Items, auditErr)
		}
	})

	t.Run("renaming a user to a name that is taken is a conflict", func(t *testing.T) {
		_, changeErr := database.ChangeDirectoryUser(t.Context(), ada.ID, func(before store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error) {
			before.UserName = "GRACE@example.com"
			recorded := entry("scim.user.update")

			return before, &recorded, nil
		})
		if _, isConflict := errors.AsType[*store.ConflictError](changeErr); !isConflict {
			t.Errorf("error = %v, want a conflict", changeErr)
		}
	})

	t.Run("unknown IDs are not found", func(t *testing.T) {
		for _, unknown := range []string{"5171a35d82074e068ce2", "01900000-0000-7000-8000-000000000000"} {
			_, readErr := database.DirectoryUser(t.Context(), unknown)
			deleteErr := database.DeleteDirectoryUser(t.Context(), unknown, entry("scim.user.delete"))
			_, changeErr := database.ChangeDirectoryUser(t.Context(), unknown, nil)

			for _, problem := range []humane.Error{readErr, deleteErr, changeErr} {
				if _, missing := errors.AsType[*store.NotFoundError](problem); !missing {
					t.Errorf("%s: error = %v, want not found", unknown, problem)
				}
			}
		}
	})
}

// A deleted user stays as a mark, leaves their groups, and comes back under
// the same ID when the identity provider creates them again.
func TestDirectoryUserDeletedAndBack(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	ada := mustUser(t, database, person("ada@example.com", "object-ada"))
	team := mustGroup(t, database, "Engineering", "group-1", ada.ID)

	if deleteErr := database.DeleteDirectoryUser(t.Context(), ada.ID, entry("scim.user.delete")); deleteErr != nil {
		t.Fatal(deleteErr.Display())
	}

	if _, readErr := database.DirectoryUser(t.Context(), ada.ID); readErr == nil {
		t.Error("a deleted user can still be read")
	}

	if second := database.DeleteDirectoryUser(t.Context(), ada.ID, entry("scim.user.delete")); second == nil {
		t.Error("a user was deleted twice")
	}

	if names := memberNames(t, database, team.ID); len(names) != 0 {
		t.Errorf("a deleted user is still in a group: %v", names)
	}

	document, readErr := database.PublishedDirectory(t.Context(), "entra")
	if readErr != nil || len(document.Users) != 1 || !document.Users[0].Deleted {
		t.Fatalf("directory = %+v, %v, want the deleted user in it", document, readErr)
	}

	back := mustUser(t, database, person("Ada@example.com", "object-ada-2"))
	if back.ID != ada.ID || !back.Active || back.ExternalID != "object-ada-2" {
		t.Errorf("the user came back as %+v, want the ID %s", back, ada.ID)
	}

	document, _ = database.PublishedDirectory(t.Context(), "entra")
	if len(document.Users) != 1 || document.Users[0].Deleted {
		t.Errorf("directory = %+v, want one user who isn't deleted", document.Users)
	}
}

func TestDirectoryGroups(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	ada, grace := mustUser(t, database, person("ada@example.com", "object-ada")), mustUser(t, database, person("grace@example.com", "object-grace"))
	team := mustGroup(t, database, "Engineering", "group-1")

	t.Run("a second group with the name or the external ID is a conflict", func(t *testing.T) {
		for _, again := range []store.DirectoryGroup{{DisplayName: "engineering", Resource: []byte(`{}`)}, {DisplayName: "Other", ExternalID: "group-1", Resource: []byte(`{}`)}} {
			_, createErr := database.CreateDirectoryGroup(t.Context(), again, store.MemberChange{}, entry("scim.group.create"))
			if _, isConflict := errors.AsType[*store.ConflictError](createErr); !isConflict {
				t.Errorf("creating %+v = %v, want a conflict", again, createErr)
			}
		}
	})

	t.Run("members change step by step, and every step can be repeated", func(t *testing.T) {
		steps := []struct {
			name   string
			change store.MemberChange
			want   []string
		}{
			{name: "add one", change: store.MemberChange{Add: []string{ada.ID}}, want: []string{"ada@example.com"}},
			{name: "add the same one and another", change: store.MemberChange{Add: []string{ada.ID, grace.ID}}, want: []string{"ada@example.com", "grace@example.com"}},
			{name: "remove one, and one who isn't there, and something that is no ID", change: store.MemberChange{Remove: []string{ada.ID, "01900000-0000-7000-8000-000000000000", "u1091"}},
				want: []string{"grace@example.com"}},
			{name: "replace all", change: store.MemberChange{Replace: true, Add: []string{ada.ID}}, want: []string{"ada@example.com"}},
			{name: "a member by external ID is the user who has it", change: store.MemberChange{Add: []string{"object-grace"}}, want: []string{"ada@example.com", "grace@example.com"}},
			{name: "a member who joined by external ID leaves by it", change: store.MemberChange{Remove: []string{"object-grace"}}, want: []string{"ada@example.com"}},
			{name: "or by user name, in any case", change: store.MemberChange{Remove: []string{"ADA@example.com"}}, want: []string{}},
			{name: "or by ID, in any case", change: store.MemberChange{Add: []string{ada.ID, grace.ID}, Remove: []string{strings.ToUpper(ada.ID)}}, want: []string{"ada@example.com", "grace@example.com"}},
			{name: "remove all", change: store.MemberChange{Replace: true}, want: []string{}},
		}

		for _, step := range steps {
			for range 2 {
				if changeErr := join(t, database, team.ID, step.change); changeErr != nil {
					t.Fatalf("%s: %s", step.name, changeErr.Display())
				}

				if got := memberNames(t, database, team.ID); !slices.Equal(got, step.want) {
					t.Fatalf("%s: members = %v, want %v", step.name, got, step.want)
				}
			}
		}
	})

	t.Run("a member nobody sent yet is refused when strict, and a placeholder otherwise", func(t *testing.T) {
		strictErr := join(t, database, team.ID, store.MemberChange{Add: []string{"object-later"}, Strict: true})
		if _, isInvalid := errors.AsType[*store.InvalidError](strictErr); !isInvalid {
			t.Fatalf("error = %v, want an invalid request", strictErr)
		}

		if changeErr := join(t, database, team.ID, store.MemberChange{Add: []string{"object-later"}}); changeErr != nil {
			t.Fatal(changeErr.Display())
		}

		if _, total, _ := database.DirectoryUsers(t.Context(), store.DirectoryFilter{}); total != 2 {
			t.Errorf("a placeholder shows as a user: %d users", total)
		}

		// A token with that ID is in the group already.
		loaded := directory.NewBook()
		document, _ := database.PublishedDirectory(t.Context(), "entra")
		content, _ := document.Encode()

		if loadErr := loaded.Load(content); loadErr != nil {
			t.Fatal(loadErr.Display())
		}

		inTeam := func() bool {
			published, publishErr := database.PublishedDirectory(t.Context(), "entra")
			if publishErr != nil {
				t.Fatal(publishErr.Display())
			}

			return slices.ContainsFunc(published.Users, func(user directory.User) bool { return user.ExternalID == "object-later" && len(user.Groups) > 0 })
		}

		// Whoever adds a member by an ID the gateway doesn't know removes
		// them by the same one.
		if !inTeam() {
			t.Fatal("the placeholder isn't in the group")
		}

		if changeErr := join(t, database, team.ID, store.MemberChange{Remove: []string{"object-later"}}); changeErr != nil || inTeam() {
			t.Fatalf("the placeholder is still in the group: %v", changeErr)
		}

		if changeErr := join(t, database, team.ID, store.MemberChange{Add: []string{"object-later"}}); changeErr != nil {
			t.Fatal(changeErr.Display())
		}

		// The user arrives, and is the placeholder with its membership.
		later := mustUser(t, database, person("later@example.com", "object-later"))
		if got := memberNames(t, database, team.ID); !slices.Equal(got, []string{"later@example.com"}) {
			t.Errorf("members = %v, want the user who arrived", got)
		}

		if _, total, _ := database.DirectoryUsers(t.Context(), store.DirectoryFilter{ID: later.ID}); total != 1 {
			t.Error("the user who arrived can't be found by ID")
		}
	})

	t.Run("a rename keeps the ID and the members, and deleting removes both", func(t *testing.T) {
		renamed, changeErr := database.ChangeDirectoryGroup(t.Context(), team.ID, func(before store.DirectoryGroup) (store.DirectoryGroup, store.MemberChange, *v1alpha1.AuditEntry, humane.Error) {
			before.DisplayName = "Platform"
			recorded := entry("scim.group.rename")

			return before, store.MemberChange{}, &recorded, nil
		})
		if changeErr != nil || renamed.DisplayName != "Platform" || renamed.ID != team.ID || renamed.MemberCount != 1 {
			t.Fatalf("group = %+v, %v", renamed, changeErr)
		}

		if _, total, _ := database.DirectoryGroups(t.Context(), store.DirectoryFilter{Name: "platform"}, false); total != 1 {
			t.Error("the group can't be found by its new name")
		}

		if deleteErr := database.DeleteDirectoryGroup(t.Context(), team.ID, entry("scim.group.delete")); deleteErr != nil {
			t.Fatal(deleteErr.Display())
		}

		if second := database.DeleteDirectoryGroup(t.Context(), team.ID, entry("scim.group.delete")); second == nil {
			t.Error("a group was deleted twice")
		}

		document, _ := database.PublishedDirectory(t.Context(), "entra")
		if len(document.Groups) != 0 || slices.ContainsFunc(document.Users, func(user directory.User) bool { return len(user.Groups) > 0 }) {
			t.Errorf("directory = %+v, want no group and no membership", document)
		}
	})
}

// A group and its members are one thing: if a member can't be added, there is
// no group, and creating it again isn't a conflict.
func TestGroupWithMembersIsOneStep(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)
	ada := mustUser(t, database, person("ada@example.com", "object-ada"))
	team := store.DirectoryGroup{DisplayName: "Engineering", Resource: []byte(`{}`)}

	_, refusedErr := database.CreateDirectoryGroup(t.Context(), team, store.MemberChange{Add: []string{ada.ID, "nobody"}, Strict: true}, entry("scim.group.create"))
	if _, isInvalid := errors.AsType[*store.InvalidError](refusedErr); !isInvalid {
		t.Fatalf("error = %v, want an invalid request", refusedErr)
	}

	if _, total, _ := database.DirectoryGroups(t.Context(), store.DirectoryFilter{}, false); total != 0 {
		t.Errorf("%d groups exist after a create that was refused", total)
	}

	created, createErr := database.CreateDirectoryGroup(t.Context(), team, store.MemberChange{Add: []string{ada.ID}, Strict: true}, entry("scim.group.create"))
	if createErr != nil {
		t.Fatal(createErr.Display())
	}

	if names := memberNames(t, database, created.ID); created.MemberCount != 1 || !slices.Equal(names, []string{"ada@example.com"}) {
		t.Errorf("the group = %+v with %v, want one member", created, names)
	}
}

// A group and its member can be stored while the directory is read. The
// member must not end up in another group for that.
func TestDirectoryIsReadAtOnce(t *testing.T) {
	t.Parallel()

	settings, password := postgrestest.Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, password)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}

	t.Cleanup(database.Close)

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	ada := mustUser(t, database, person("ada@example.com", "object-ada"))
	mustGroup(t, database, "Admins", "group-admins")

	// The lock stops the reader between the groups and the members.
	writer, watcher := postgrestest.Connect(t, settings), postgrestest.Connect(t, settings)

	transaction, beginErr := writer.Begin(t.Context())
	if beginErr != nil {
		t.Fatal(beginErr)
	}

	if _, lockErr := transaction.Exec(t.Context(), `LOCK TABLE directory_members IN ACCESS EXCLUSIVE MODE`); lockErr != nil {
		t.Fatal(lockErr)
	}

	read := make(chan directory.Document, 1)

	go func() {
		document, readErr := database.PublishedDirectory(t.Context(), "entra")
		if readErr != nil {
			t.Error(readErr.Display())
		}

		read <- document
	}()

	for waiting := 0; waiting == 0; time.Sleep(5 * time.Millisecond) {
		if countErr := watcher.QueryRow(t.Context(), `SELECT count(*) FROM pg_locks WHERE NOT granted AND relation = 'directory_members'::regclass`).Scan(&waiting); countErr != nil {
			t.Fatal(countErr)
		}
	}

	if _, insertErr := transaction.Exec(t.Context(), `
		WITH made AS (INSERT INTO directory_groups (id, created_at, changed_at, display_name) VALUES (gen_random_uuid(), now(), now(), 'Engineering') RETURNING id)
		INSERT INTO directory_members (group_id, member, added_at) SELECT id, $1::uuid, now() FROM made`, ada.ID); insertErr != nil {
		t.Fatal(insertErr)
	}

	if commitErr := transaction.Commit(t.Context()); commitErr != nil {
		t.Fatal(commitErr)
	}

	document := <-read
	if len(document.Groups) != 1 || len(document.Users) != 1 || len(document.Users[0].Groups) != 0 {
		t.Errorf("directory = %+v, want one group and nobody in it", document)
	}

	document, _ = database.PublishedDirectory(t.Context(), "entra")
	if len(document.Groups) != 2 || len(document.Users[0].Groups) != 1 || document.Groups[document.Users[0].Groups[0]].Name != "Engineering" {
		t.Errorf("directory = %+v, want the user in the new group", document)
	}
}

// The link is what lets a replica find somebody after a rename, so it must
// stay with the person and never go to somebody else.
func TestLinksStayWithThePerson(t *testing.T) {
	t.Parallel()

	const (
		ada = "0a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef"
		ben = "0a21f0f2-8d2a-4f8e-bf98-7363c4aed4f0"
	)

	change := func(t *testing.T, database *postgres.Database, identifier string, work func(user *store.DirectoryUser)) {
		t.Helper()

		_, changeErr := database.ChangeDirectoryUser(t.Context(), identifier, func(before store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error) {
			recorded := entry("scim.user.update")

			work(&before)

			return before, &recorded, nil
		})
		if changeErr != nil {
			t.Fatal(changeErr.Display())
		}
	}

	remove := func(t *testing.T, database *postgres.Database, identifier string) {
		t.Helper()

		if deleteErr := database.DeleteDirectoryUser(t.Context(), identifier, entry("scim.user.delete")); deleteErr != nil {
			t.Fatal(deleteErr.Display())
		}
	}

	// Ada signed in as ada@example.com. first is the user the identity
	// provider sent for her, who is linked before anything else happens.
	cases := []struct {
		name  string
		first store.DirectoryUser
		then  func(t *testing.T, database *postgres.Database, first string)
		want  map[string]string
	}{
		{name: "a rename keeps it", first: person("ada@example.com", "ada"),
			then: func(t *testing.T, database *postgres.Database, first string) {
				t.Helper()
				change(t, database, first, func(user *store.DirectoryUser) {
					user.UserName, user.Email, user.ExternalID = "left@example.com", "", "left"
				})
			},
			want: map[string]string{"left@example.com": "entra:" + ada}},
		{name: "the object ID of somebody else ends it", first: person("ada@example.com", "ada"),
			then: func(t *testing.T, database *postgres.Database, first string) {
				t.Helper()
				change(t, database, first, func(user *store.DirectoryUser) { user.ExternalID = ben })
			},
			want: map[string]string{"ada@example.com": ""}},
		{name: "a new person with the name of a deleted one doesn't get it", first: person("ada@example.com", ada),
			then: func(t *testing.T, database *postgres.Database, first string) {
				t.Helper()
				remove(t, database, first)
				mustUser(t, database, person("ada@example.com", ben))
			},
			want: map[string]string{"ada@example.com": ""}},
		{name: "nor does one whose external ID is no object ID", first: person("ada@example.com", "ada"),
			then: func(t *testing.T, database *postgres.Database, first string) {
				t.Helper()
				change(t, database, first, func(user *store.DirectoryUser) { user.UserName, user.Email = "team-lead@example.com", "" })
				remove(t, database, first)
				mustUser(t, database, person("team-lead@example.com", "ben"))
			},
			want: map[string]string{"team-lead@example.com": ""}},
		{name: "the same person gets it back", first: person("ada@example.com", "ada"),
			then: func(t *testing.T, database *postgres.Database, first string) {
				t.Helper()
				remove(t, database, first)
				mustUser(t, database, person("new@example.com", "ada"))
			},
			want: map[string]string{"new@example.com": "entra:" + ada}},
		{name: "somebody whose email is the name of a deleted person doesn't get it", first: person("ada@example.com", "ada"),
			then: func(t *testing.T, database *postgres.Database, first string) {
				t.Helper()
				remove(t, database, first)
				mustUser(t, database, store.DirectoryUser{ExternalID: "ben", UserName: "ben@example.com", Email: "ada@example.com", Active: true, Resource: []byte(`{}`)})
			},
			want: map[string]string{"ada@example.com": "entra:" + ada, "ben@example.com": ""}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			settings, password := postgrestest.Empty(t)

			database, openErr := postgres.Open(t.Context(), settings, password)
			if openErr != nil {
				t.Fatal(openErr.Display())
			}

			t.Cleanup(database.Close)

			if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
				t.Fatal(migrateErr.Display())
			}

			if _, insertErr := postgrestest.Connect(t, settings).Exec(t.Context(),
				`INSERT INTO users (id, name, first_seen, last_seen) VALUES ($1, 'ada@example.com', now(), now())`, "entra:"+ada); insertErr != nil {
				t.Fatal(insertErr)
			}

			first := mustUser(t, database, tc.first)

			document, readErr := database.PublishedDirectory(t.Context(), "entra")
			if readErr != nil || len(document.Users) != 1 || document.Users[0].Linked != "entra:"+ada {
				t.Fatalf("directory = %+v, %v, want Ada linked", document, readErr)
			}

			tc.then(t, database, first.ID)

			document, readErr = database.PublishedDirectory(t.Context(), "entra")
			if readErr != nil {
				t.Fatal(readErr.Display())
			}

			got := map[string]string{}
			for _, user := range document.Users {
				got[user.UserName] = user.Linked
			}

			if !maps.Equal(got, tc.want) {
				t.Errorf("links = %v, want %v", got, tc.want)
			}
		})
	}
}

// The link between a provisioned user and the user who sent requests is
// found for every mapping, and only for users of the issuer.
func TestDirectoryLinks(t *testing.T) {
	t.Parallel()

	settings, password := postgrestest.Empty(t)

	database, openErr := postgres.Open(t.Context(), settings, password)
	if openErr != nil {
		t.Fatal(openErr.Display())
	}

	t.Cleanup(database.Close)

	if migrateErr := database.Migrate(t.Context()); migrateErr != nil {
		t.Fatal(migrateErr.Display())
	}

	raw := postgrestest.Connect(t, settings)

	seen := map[string]string{
		"entra:0A21F0F2-external": "one@example.com",
		"entra:object-username":   "two@example.com",
		"entra:object-three":      "Three@Example.com",
		"entra:object-four":       "four@example.com",
		"entra:app-without-name":  "",
		"github:five@example.com": "five@example.com",
	}

	for identifier, name := range seen {
		if _, insertErr := raw.Exec(t.Context(), `INSERT INTO users (id, name, first_seen, last_seen) VALUES ($1, $2, now(), now())`, identifier, name); insertErr != nil {
			t.Fatal(insertErr)
		}
	}

	cases := []struct {
		name string
		user store.DirectoryUser
		want string
	}{
		{name: "object ID as external ID", user: store.DirectoryUser{ExternalID: "0a21f0f2-external", UserName: "elsewhere-1"}, want: "entra:0A21F0F2-external"},
		{name: "object ID as user name", user: store.DirectoryUser{UserName: "object-username"}, want: "entra:object-username"},
		{name: "sign-in name as user name", user: store.DirectoryUser{ExternalID: "nick3", UserName: "three@example.com"}, want: "entra:object-three"},
		{name: "sign-in name as email", user: store.DirectoryUser{ExternalID: "nick4", UserName: "nick4", Email: "FOUR@example.com"}, want: "entra:object-four"},
		{name: "a user of another issuer", user: store.DirectoryUser{UserName: "five@example.com"}, want: ""},
		{name: "nobody signed in yet", user: store.DirectoryUser{UserName: "six@example.com", Email: ""}, want: ""},
	}

	created := map[string]string{}

	for _, tc := range cases {
		tc.user.Active, tc.user.Resource = true, []byte(`{}`)
		created[tc.name] = mustUser(t, database, tc.user).ID
	}

	for range 2 {
		if _, readErr := database.PublishedDirectory(t.Context(), "entra"); readErr != nil {
			t.Fatal(readErr.Display())
		}
	}

	for _, tc := range cases {
		found, readErr := database.DirectoryUser(t.Context(), created[tc.name])
		if readErr != nil || found.Linked != tc.want {
			t.Errorf("%s: linked to %q, %v, want %q", tc.name, found.Linked, readErr, tc.want)
		}
	}
}
