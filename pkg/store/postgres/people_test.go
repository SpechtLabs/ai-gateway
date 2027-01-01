package postgres_test

import (
	"errors"
	"slices"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// town is a gateway with people of every kind: Ada signed in and was sent by
// the identity provider, Grace was only sent, Linus only signed in, Mary was
// sent and disabled, and Ken signed in and was then deleted.
type town struct {
	database *postgres.Database
	ids      map[string]string
	team     store.DirectoryGroup
	empty    store.DirectoryGroup
}

func newTown(t *testing.T) town {
	t.Helper()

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

	seen := []struct {
		identifier, name string
		groups           []string
	}{
		{identifier: "entra:object-ada", name: "ada@example.com", groups: []string{"Engineering", "group-1", "role.admin"}},
		{identifier: "entra:object-linus", name: "linus@example.com", groups: []string{"role.admin", "role.reader"}},
		{identifier: "entra:object-ken", name: "ken@example.com", groups: []string{}},
	}

	for _, person := range seen {
		if _, insertErr := raw.Exec(t.Context(), `INSERT INTO users (id, name, groups, first_seen, last_seen) VALUES ($1, $2, $3, now(), now())`,
			person.identifier, person.name, person.groups); insertErr != nil {
			t.Fatal(insertErr)
		}
	}

	made := town{database: database, ids: map[string]string{}}

	for _, name := range []string{"ada", "grace", "mary", "ken"} {
		sent := person(name+"@example.com", "object-"+name)
		sent.DisplayName = ""

		if name == "grace" {
			sent.DisplayName = "Grace H."
		}

		made.ids[name] = mustUser(t, database, sent).ID
	}

	made.team = mustGroup(t, database, "Engineering", "group-1", made.ids["ada"], made.ids["grace"], made.ids["mary"], made.ids["ken"], "object-later")
	made.empty = mustGroup(t, database, "Design", "")

	_, disableErr := database.ChangeDirectoryUser(t.Context(), made.ids["mary"], func(before store.DirectoryUser) (store.DirectoryUser, *v1alpha1.AuditEntry, humane.Error) {
		before.Active = false
		recorded := entry("scim.user.disable")
		recorded.At = recorded.At.Add(time.Hour)

		return before, &recorded, nil
	})
	if disableErr != nil {
		t.Fatal(disableErr.Display())
	}

	// Publishing is what links the people who signed in.
	if _, publishErr := database.PublishedDirectory(t.Context(), "entra"); publishErr != nil {
		t.Fatal(publishErr.Display())
	}

	if deleteErr := database.DeleteDirectoryUser(t.Context(), made.ids["ken"], entry("scim.user.delete")); deleteErr != nil {
		t.Fatal(deleteErr.Display())
	}

	return made
}

func TestUsersFromSignInAndSCIM(t *testing.T) {
	t.Parallel()

	made := newTown(t)
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	team := []v1alpha1.GroupReference{{ID: made.team.ID, Name: "Engineering"}}

	cases := []struct {
		id       string
		name     string
		source   v1alpha1.UserSource
		active   bool
		groups   []v1alpha1.GroupReference
		external string
		userName string
		synced   bool
		seen     bool
	}{
		{id: "entra:object-ada", name: "ada@example.com", source: v1alpha1.UserSourceBoth, active: true, groups: team, external: "object-ada", userName: "ada@example.com", synced: true, seen: true},
		{id: "scim:" + made.ids["grace"], name: "Grace H.", source: v1alpha1.UserSourceSCIM, active: true, groups: team, external: "object-grace", userName: "grace@example.com", synced: true},
		{id: "entra:object-ken", name: "ken@example.com", source: v1alpha1.UserSourceBoth, groups: []v1alpha1.GroupReference{}, external: "object-ken", userName: "ken@example.com", synced: true, seen: true},
		{id: "entra:object-linus", name: "linus@example.com", source: v1alpha1.UserSourceSignIn, active: true, groups: []v1alpha1.GroupReference{}, seen: true},
		{id: "scim:" + made.ids["mary"], name: "mary@example.com", source: v1alpha1.UserSourceSCIM, groups: team, external: "object-mary", userName: "mary@example.com", synced: true},
	}

	list, listErr := made.database.Users(t.Context(), store.UserFilter{Now: now})
	if listErr != nil {
		t.Fatal(listErr.Display())
	}

	if len(list.Items) != len(cases) {
		t.Fatalf("%d users, want %d: %+v", len(list.Items), len(cases), list.Items)
	}

	for place, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			single, readErr := made.database.User(t.Context(), tc.id, now)
			if readErr != nil {
				t.Fatal(readErr.Display())
			}

			for _, got := range []v1alpha1.User{list.Items[place], single} {
				if got.ID != tc.id || got.Name != tc.name || got.Source != tc.source || got.Active != tc.active || got.ExternalID != tc.external || got.UserName != tc.userName {
					t.Errorf("user = %+v, want %+v", got, tc)
				}

				if !slices.Equal(got.ProvisionedGroups, tc.groups) || got.ProvisionedGroups == nil {
					t.Errorf("provisioned groups = %+v, want %+v", got.ProvisionedGroups, tc.groups)
				}

				if (got.LastSync != nil) != tc.synced || (got.FirstSeen != nil) != tc.seen || (got.LastSeen != nil) != tc.seen {
					t.Errorf("last sync %v, first seen %v, last seen %v", got.LastSync, got.FirstSeen, got.LastSeen)
				}
			}
		})
	}

	t.Run("the first ID of someone who signed in later still finds them", func(t *testing.T) {
		found, readErr := made.database.User(t.Context(), "scim:"+made.ids["ada"], now)
		if readErr != nil || found.ID != "entra:object-ada" {
			t.Errorf("user = %+v, %v", found, readErr)
		}
	})

	t.Run("nobody else exists", func(t *testing.T) {
		for _, unknown := range []string{"scim:" + made.ids["ken"] + "x", "scim:object-later", "entra:object-later", "scim:", ""} {
			_, readErr := made.database.User(t.Context(), unknown, now)
			if _, missing := errors.AsType[*store.NotFoundError](readErr); !missing {
				t.Errorf("user %q = %v, want not found", unknown, readErr)
			}
		}
	})

	t.Run("the search reads what the identity provider sent", func(t *testing.T) {
		for text, want := range map[string]string{"OBJECT-GRACE": "Grace H.", "grace@": "Grace H.", "h.": "Grace H.", "object-linus": "linus@example.com"} {
			found, findErr := made.database.Users(t.Context(), store.UserFilter{Text: text, Now: now})
			if findErr != nil || len(found.Items) != 1 || found.Items[0].Name != want {
				t.Errorf("search %q = %+v, %v, want %s", text, found.Items, findErr, want)
			}
		}
	})
}

func TestGroupsFromSCIMAndTokens(t *testing.T) {
	t.Parallel()

	made := newTown(t)

	groups, listErr := made.database.Groups(t.Context())
	if listErr != nil {
		t.Fatal(listErr.Display())
	}

	want := []v1alpha1.Group{
		{ID: made.empty.ID, Name: "Design", Source: v1alpha1.GroupSourceSCIM},
		{ID: made.team.ID, ExternalID: "group-1", Name: "Engineering", Source: v1alpha1.GroupSourceSCIM, Members: 3},
		{ID: "token:role.admin", Name: "role.admin", Source: v1alpha1.GroupSourceSignIn, Members: 2},
		{ID: "token:role.reader", Name: "role.reader", Source: v1alpha1.GroupSourceSignIn, Members: 1},
	}

	if len(groups) != len(want) {
		t.Fatalf("%d groups, want %d: %+v", len(groups), len(want), groups)
	}

	for place, group := range groups {
		synced := group.LastSync != nil
		group.LastSync, group.UsedBy = nil, nil

		if group.ID != want[place].ID || group.ExternalID != want[place].ExternalID || group.Name != want[place].Name || group.Source != want[place].Source || group.Members != want[place].Members {
			t.Errorf("group = %+v, want %+v", group, want[place])
		}

		if synced != (group.Source == v1alpha1.GroupSourceSCIM) {
			t.Errorf("group %s: last sync is set = %t", group.Name, synced)
		}
	}

	details := []struct {
		name       string
		identifier string
		id         string
		people     []v1alpha1.GroupMember
	}{
		{name: "by the gateway's ID", identifier: made.team.ID, id: made.team.ID, people: []v1alpha1.GroupMember{
			{ID: "entra:object-ada", Name: "ada@example.com", Active: true},
			{ID: "scim:" + made.ids["grace"], Name: "Grace H.", Active: true},
			{ID: "scim:" + made.ids["mary"], Name: "mary@example.com"},
		}},
		{name: "by the identity provider's ID", identifier: "group-1", id: made.team.ID},
		{name: "by name", identifier: "Engineering", id: made.team.ID},
		{name: "a group without members", identifier: made.empty.ID, id: made.empty.ID, people: []v1alpha1.GroupMember{}},
		{name: "a group of tokens", identifier: "token:role.admin", id: "token:role.admin", people: []v1alpha1.GroupMember{
			{ID: "entra:object-ada", Name: "ada@example.com", Active: true},
			{ID: "entra:object-linus", Name: "linus@example.com", Active: true},
		}},
		{name: "a group of tokens by name", identifier: "role.reader", id: "token:role.reader"},
	}

	for _, tc := range details {
		t.Run(tc.name, func(t *testing.T) {
			detail, readErr := made.database.Group(t.Context(), tc.identifier)
			if readErr != nil {
				t.Fatal(readErr.Display())
			}

			if detail.ID != tc.id || detail.People == nil || detail.Members != len(detail.People) {
				t.Errorf("group = %+v", detail)
			}

			if tc.people != nil && !slices.Equal(detail.People, tc.people) {
				t.Errorf("people = %+v, want %+v", detail.People, tc.people)
			}
		})
	}

	t.Run("a provisioned group is no group of tokens, and nothing else is a group", func(t *testing.T) {
		for _, unknown := range []string{"token:Engineering", "token:group-1", "token:", "sales", ""} {
			_, readErr := made.database.Group(t.Context(), unknown)
			if _, missing := errors.AsType[*store.NotFoundError](readErr); !missing {
				t.Errorf("group %q = %v, want not found", unknown, readErr)
			}
		}
	})

	t.Run("a display name that looks like an object ID is a name nobody has", func(t *testing.T) {
		const disguised = "0A21F0F2-8d2a-4f8e-bf98-7363c4aed4ef"

		group := mustGroup(t, made.database, disguised, "group-3")

		unused, unusedErr := made.database.UnusedGroups(t.Context(), []string{disguised, "group-3"})
		if unusedErr != nil || !slices.Equal(unused, []string{disguised}) {
			t.Errorf("unused = %v, %v, want the display name", unused, unusedErr)
		}

		if deleteErr := made.database.DeleteDirectoryGroup(t.Context(), group.ID, entry("scim.group.delete")); deleteErr != nil {
			t.Fatal(deleteErr.Display())
		}
	})

	t.Run("names nobody has", func(t *testing.T) {
		unused, unusedErr := made.database.UnusedGroups(t.Context(), []string{"Engineering", "group-1", made.empty.ID, "Design", "role.reader", "engineering", "sales", made.team.ID})
		if unusedErr != nil {
			t.Fatal(unusedErr.Display())
		}

		// The name of a group counts as it is written, and the gateway's own
		// ID only for a group without one of the identity provider.
		if want := []string{"engineering", "sales", made.team.ID}; !slices.Equal(unused, slices.Sorted(slices.Values(want))) {
			t.Errorf("unused = %v, want %v", unused, want)
		}
	})
}

func TestRecordDirectoryAccess(t *testing.T) {
	t.Parallel()

	database := postgrestest.New(t)

	recorded := entry("scim.token.issue")
	recorded.Target, recorded.Details = "aigw-scim", map[string]string{"source": "192.0.2.7"}

	if recordErr := database.RecordDirectoryAccess(t.Context(), recorded); recordErr != nil {
		t.Fatal(recordErr.Display())
	}

	log, logErr := database.Audit(t.Context(), "")
	if logErr != nil || len(log.Items) != 1 {
		t.Fatalf("audit log = %+v, %v", log, logErr)
	}

	if got := log.Items[0]; got.Action != "scim.token.issue" || got.Actor != "scim:entra" || got.Target != "aigw-scim" || got.Details["source"] != "192.0.2.7" {
		t.Errorf("entry = %+v", got)
	}
}

// Someone the identity provider sent who then sends a request is two users
// until the two are matched, and one from then on. Matching is by the rule
// of the directory, so a person of another issuer with the same name stays
// someone else.
func TestLinkDirectoryMakesOneUser(t *testing.T) {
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

	sent := mustUser(t, database, person("ada@example.com", "object-ada"))

	raw := postgrestest.Connect(t, settings)
	if _, insertErr := raw.Exec(t.Context(), `INSERT INTO users (id, name, first_seen, last_seen) VALUES
		('entra:object-ada', 'ada@example.com', now(), now()), ('github:ada@example.com', 'ada@example.com', now(), now())`); insertErr != nil {
		t.Fatal(insertErr)
	}

	ids := func() []string {
		t.Helper()

		list, listErr := database.Users(t.Context(), store.UserFilter{Now: time.Now()})
		if listErr != nil {
			t.Fatal(listErr.Display())
		}

		found := make([]string, 0, len(list.Items))
		for _, user := range list.Items {
			found = append(found, user.ID+" "+string(user.Source))
		}

		return found
	}

	if got, want := ids(), []string{"entra:object-ada signIn", "github:ada@example.com signIn", "scim:" + sent.ID + " scim"}; !slices.Equal(got, want) {
		t.Fatalf("before: %v, want %v", got, want)
	}

	for range 2 {
		if linkErr := database.LinkDirectory(t.Context(), "entra"); linkErr != nil {
			t.Fatal(linkErr.Display())
		}
	}

	if got, want := ids(), []string{"entra:object-ada both", "github:ada@example.com signIn"}; !slices.Equal(got, want) {
		t.Errorf("after: %v, want %v", got, want)
	}
}

// A gateway without SCIM knows nobody before their first request, unless a
// sign-in to the web UI makes them a user.
func TestSignInMakesAUser(t *testing.T) {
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

	morning := noon.Add(-3 * time.Hour)

	steps := []struct {
		name    string
		do      func(t *testing.T)
		shown   string
		groups  []string
		request bool
	}{
		{
			name: "a sign-in makes the person a user without a request",
			do: func(t *testing.T) {
				t.Helper()

				if signErr := database.SignedIn(t.Context(), "entra:11", "eva@example.com", []string{"admins"}, morning); signErr != nil {
					t.Fatal(signErr.Display())
				}
			},
			shown: "eva@example.com", groups: []string{"admins"},
		},
		{
			name: "a sign-in without groups and without a name keeps the name",
			do: func(t *testing.T) {
				t.Helper()

				if signErr := database.SignedIn(t.Context(), "entra:11", "", nil, morning.Add(time.Hour)); signErr != nil {
					t.Fatal(signErr.Display())
				}
			},
			shown: "eva@example.com", groups: []string{},
		},
		{
			name:  "the first request brings its name and groups, and its time",
			do:    func(t *testing.T) { t.Helper(); ingest(t, database, charged(1, "a", state.KindFinal, 80, 80)) },
			shown: "Eva Example", groups: []string{"engineering"}, request: true,
		},
		{
			name: "a later sign-in keeps the requests",
			do: func(t *testing.T) {
				t.Helper()

				if signErr := database.SignedIn(t.Context(), "entra:11", "eva@example.com", []string{"admins"}, noon.Add(time.Hour)); signErr != nil {
					t.Fatal(signErr.Display())
				}
			},
			shown: "eva@example.com", groups: []string{"admins"}, request: true,
		},
	}

	for _, step := range steps { // In order: each one builds on the one before.
		step.do(t)

		found, readErr := database.User(t.Context(), "entra:11", noon)
		if readErr != nil {
			t.Fatalf("%s: %s", step.name, readErr.Display())
		}

		if found.Name != step.shown || !slices.Equal(found.Groups, step.groups) || found.Source != v1alpha1.UserSourceSignIn || !found.Active {
			t.Errorf("%s: user = %+v", step.name, found)
		}

		if (found.FirstSeen != nil) != step.request || (found.LastSeen != nil) != step.request {
			t.Errorf("%s: first request %v, last request %v", step.name, found.FirstSeen, found.LastSeen)
		}

		if step.request && (!found.FirstSeen.Equal(noon) || !found.LastSeen.Equal(noon)) {
			t.Errorf("%s: first request %v, last request %v, want %v", step.name, found.FirstSeen, found.LastSeen, noon)
		}
	}

	list, listErr := database.Users(t.Context(), store.UserFilter{Now: noon})
	if listErr != nil || len(list.Items) != 1 || list.Items[0].ID != "entra:11" {
		t.Errorf("users = %+v, %v", list.Items, listErr)
	}
}
