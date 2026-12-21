package directory_test

import (
	"errors"
	"slices"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
	"github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
)

const (
	objectID = "0a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef"
	otherID  = "0a21f0f2-8d2a-4f8e-bf98-7363c4aed4f0"
	signIn   = "Ada.Example@example.com"
)

func book(t *testing.T, document directory.Document) *directory.Book {
	t.Helper()

	content, encodeErr := document.Encode()
	if encodeErr != nil {
		t.Fatal(encodeErr.Display())
	}

	loaded := directory.NewBook()
	if loadErr := loaded.Load(content); loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	return loaded
}

func groups() []directory.Group {
	return []directory.Group{
		{ID: "11111111-0000-0000-0000-000000000001", Name: "Engineering"}, {ID: "11111111-0000-0000-0000-000000000002", Name: "Security"},
		{ID: "11111111-0000-0000-0000-000000000003", Name: "11111111-0000-0000-0000-000000000002"},
	}
}

// One person is one user, whichever attribute the identity provider sends
// and whether the token or the SCIM request came first. The order doesn't
// show here at all, because a replica matches again for every request: the
// case "nobody provisioned" is the token that comes first.
func TestOnePersonIsOneUser(t *testing.T) {
	t.Parallel()

	person := identity.Principal{ID: "entra:" + objectID, Name: signIn, Issuer: "entra", Groups: []string{"role-a"}}
	both := []string{"11111111-0000-0000-0000-000000000001", "Engineering", "role-a"}

	cases := []struct {
		name       string
		users      []directory.User
		principal  identity.Principal
		wantGroups []string
		wantFound  bool
	}{
		{name: "nobody is provisioned yet", principal: person, wantGroups: []string{"role-a"}},
		{name: "the object ID is the external ID", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{ExternalID: objectID, UserName: "someone-else@example.com", Groups: []int{0}}}},
		{name: "the object ID is the user name", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{UserName: objectID, Groups: []int{0}}}},
		{name: "the default mapping: the user name is the sign-in name, in another case", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{ExternalID: "ada", UserName: "ada.example@EXAMPLE.com", Groups: []int{0}}}},
		{name: "only the work email is the sign-in name", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{ExternalID: "ada", UserName: "ada", Email: "ada.example@example.com", Groups: []int{0}}}},
		{name: "the object ID wins over somebody who has the sign-in name", principal: person, wantFound: true, wantGroups: []string{"11111111-0000-0000-0000-000000000002", "Security", "role-a"},
			users: []directory.User{{UserName: signIn, Groups: []int{0}}, {ExternalID: objectID, UserName: "renamed@example.com", Groups: []int{1}}}},
		{name: "a user name wins over somebody else's email", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{UserName: "other", Email: signIn, Groups: []int{1}}, {UserName: signIn, Groups: []int{0}}}},
		{name: "a deleted entry doesn't hide the one that replaced it", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{UserName: signIn, Deleted: true}, {ExternalID: objectID, UserName: "new@example.com", Groups: []int{0}}}},
		{name: "the linked user, although the sign-in name is another one by now", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{ExternalID: "ada", UserName: "renamed@example.com", Linked: "entra:" + objectID, Groups: []int{0}}}},
		{name: "the linked user wins over somebody who has the sign-in name now", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{ExternalID: "new", UserName: signIn, Groups: []int{1}}, {ExternalID: "ada", UserName: "renamed@example.com", Linked: "ENTRA:" + objectID, Groups: []int{0}}}},
		{name: "of two linked users, the one with the object ID", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{UserName: "other", Email: signIn, Linked: "entra:" + objectID, Groups: []int{1}}, {ExternalID: objectID, UserName: "x", Linked: "entra:" + objectID, Groups: []int{0}}}},
		{name: "of two linked users, the one with the sign-in name", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{UserName: "other", Email: signIn, Linked: "entra:" + objectID, Groups: []int{1}}, {UserName: signIn, Linked: "entra:" + objectID, Groups: []int{0}}}},
		{name: "of two linked users, the one that isn't deleted", principal: person, wantFound: true, wantGroups: both,
			users: []directory.User{{UserName: "old", Deleted: true, Linked: "entra:" + objectID}, {UserName: "new", Linked: "entra:" + objectID, Groups: []int{0}}}},
		{name: "a sign-in name that went to somebody else is not the user of the one before", principal: person, wantGroups: []string{"role-a"},
			users: []directory.User{{ExternalID: otherID, UserName: signIn, Groups: []int{0}}}},
		{name: "nor is an email", principal: person, wantGroups: []string{"role-a"},
			users: []directory.User{{ExternalID: otherID, UserName: "x", Email: signIn, Groups: []int{0}}}},
		{name: "nor the name next to an object ID that is the user name", principal: person, wantGroups: []string{"role-a"},
			users: []directory.User{{UserName: otherID, Email: signIn, Groups: []int{0}}}},
		{name: "a display name that looks like an object ID is ignored", principal: person, wantFound: true, wantGroups: []string{"11111111-0000-0000-0000-000000000003", "role-a"},
			users: []directory.User{{ExternalID: objectID, UserName: "x", Groups: []int{2}}}},
		{name: "an application has no sign-in name and matches nobody by it", principal: identity.Principal{ID: "entra:app-object-id", Issuer: "entra"},
			users: []directory.User{{UserName: "", Email: ""}, {UserName: signIn}}},
		{name: "a group in a token and in the directory counts once", principal: identity.Principal{ID: "entra:" + objectID, Issuer: "entra", Groups: []string{"Engineering"}},
			wantFound: true, wantGroups: []string{"11111111-0000-0000-0000-000000000001", "Engineering"},
			users: []directory.User{{ExternalID: objectID, UserName: "x", Groups: []int{0}}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			loaded := book(t, directory.Document{Groups: groups(), Users: tc.users})

			if _, found := loaded.Find(tc.principal); found != tc.wantFound {
				t.Fatalf("found = %t, want %t", found, tc.wantFound)
			}

			verifier := directory.NewVerifier(&mocks.Verifier{Principals: map[string]identity.Principal{"token": tc.principal}}, loaded, directory.Settings{Issuer: "entra"})

			got, verifyErr := verifier.Verify(t.Context(), "token")
			if verifyErr != nil {
				t.Fatal(verifyErr.Display())
			}

			if got.ID != tc.principal.ID || (len(tc.wantGroups) > 0 && !slices.Equal(got.Groups, tc.wantGroups)) {
				t.Errorf("principal = %+v, want groups %v", got, tc.wantGroups)
			}
		})
	}
}

func TestWhoGetsIn(t *testing.T) {
	t.Parallel()

	person := identity.Principal{ID: "entra:" + objectID, Name: signIn, Issuer: "entra"}
	application := identity.Principal{ID: "entra:22222222-0000-0000-0000-000000000000", Issuer: "entra"}

	cases := []struct {
		name      string
		settings  directory.Settings
		users     []directory.User
		principal identity.Principal
		want      humane.Error
	}{
		{name: "sign-in creates users by default", settings: directory.Settings{Issuer: "entra"}, principal: person},
		{name: "a disabled user is refused", settings: directory.Settings{Issuer: "entra"}, principal: person, want: identity.ErrDeactivated,
			users: []directory.User{{ExternalID: objectID, UserName: "x", Inactive: true}}},
		{name: "a deleted user is refused although sign-in creates users", settings: directory.Settings{Issuer: "entra"}, principal: person, want: identity.ErrDeactivated,
			users: []directory.User{{UserName: signIn, Deleted: true}}},
		{name: "a disabled user is refused although the sign-in name was changed with it", settings: directory.Settings{Issuer: "entra"}, principal: person, want: identity.ErrDeactivated,
			users: []directory.User{{ExternalID: "ada", UserName: "disabled-ada@example.com", Linked: "entra:" + objectID, Inactive: true}}},
		{name: "a deleted user isn't a colleague whose email is their sign-in name", settings: directory.Settings{Issuer: "entra"}, principal: person, want: identity.ErrDeactivated,
			users: []directory.User{{ExternalID: "ada", UserName: signIn, Deleted: true}, {ExternalID: "ben", UserName: "ben@example.com", Email: signIn}}},
		{name: "enabled again", settings: directory.Settings{Issuer: "entra"}, principal: person,
			users: []directory.User{{ExternalID: objectID, UserName: "x"}}},
		{name: "only provisioned people: a stranger is refused", settings: directory.Settings{Issuer: "entra", Create: directory.CreateProvisioned}, principal: person,
			want: identity.ErrNotProvisioned},
		{name: "only provisioned people: a provisioned one gets in", settings: directory.Settings{Issuer: "entra", Create: directory.CreateProvisioned}, principal: person,
			users: []directory.User{{UserName: signIn}}},
		{name: "only provisioned people: an application is refused", settings: directory.Settings{Issuer: "entra", Create: directory.CreateProvisioned}, principal: application,
			want: identity.ErrNotProvisioned},
		{name: "only provisioned people: a listed service account gets in, by ID without the issuer",
			settings:  directory.Settings{Issuer: "entra", Create: directory.CreateProvisioned, ServiceAccounts: []string{"22222222-0000-0000-0000-000000000000"}},
			principal: application},
		{name: "another issuer is not the directory's business",
			settings:  directory.Settings{Issuer: "entra", Create: directory.CreateProvisioned},
			principal: identity.Principal{ID: "github:example/repository", Issuer: "github"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			verifier := directory.NewVerifier(&mocks.Verifier{Principals: map[string]identity.Principal{"token": tc.principal}}, book(t, directory.Document{Users: tc.users}), tc.settings)

			_, verifyErr := verifier.Verify(t.Context(), "token")
			if tc.want == nil && verifyErr != nil {
				t.Fatal(verifyErr.Display())
			}

			if tc.want != nil && !errors.Is(verifyErr, tc.want) {
				t.Fatalf("error = %v, want %v", verifyErr, tc.want)
			}
		})
	}
}

// Whoever names a group at the identity provider must not become an admin of
// the gateway by that. A role of the token goes on counting by its name, and
// a group of the directory by its ID.
func TestGroupsThatGiveARole(t *testing.T) {
	t.Parallel()

	const engineering = "11111111-0000-0000-0000-000000000001"

	users := []directory.User{{ExternalID: objectID, UserName: signIn, Groups: []int{0, 2}}}

	cases := []struct {
		name     string
		token    []string
		lists    []string
		wantRole bool
	}{
		{name: "the display name of a group", lists: []string{"Engineering"}},
		{name: "the ID of a group", lists: []string{engineering}, wantRole: true},
		{name: "a role of the token", token: []string{"admin"}, lists: []string{"admin"}, wantRole: true},
		{name: "a role of the token with the display name of a group", token: []string{"Engineering"}, lists: []string{"Engineering"}, wantRole: true},
		{name: "a display name that is the ID of another group", lists: []string{"11111111-0000-0000-0000-000000000002"}},
		{name: "one of several", lists: []string{"Engineering", "admin", engineering}, wantRole: true},
		{name: "no list"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			verifier := directory.NewVerifier(nil, book(t, directory.Document{Groups: groups(), Users: users}), directory.Settings{Issuer: "entra"})

			principal := identity.Principal{ID: "entra:" + objectID, Name: signIn, Issuer: "entra", Groups: tc.token}

			// A caller can pass twice, at the sign-in and in the session.
			for range 2 {
				var applyErr humane.Error
				if principal, applyErr = verifier.Apply(principal); applyErr != nil {
					t.Fatal(applyErr.Display())
				}

				if principal.HasRole(tc.lists) != tc.wantRole {
					t.Errorf("a role by %v = %t, want %t: %+v", tc.lists, !tc.wantRole, tc.wantRole, principal)
				}
			}

			if !principal.InAny([]string{"Engineering"}) || !principal.InAny([]string{engineering}) {
				t.Errorf("the group counts no longer for models and budgets: %+v", principal)
			}
		})
	}
}

func TestBook(t *testing.T) {
	t.Parallel()

	t.Run("an empty book knows nobody and no group", func(t *testing.T) {
		t.Parallel()

		empty := directory.NewBook()
		if _, found := empty.Find(identity.Principal{ID: "entra:x", Name: "x"}); found || empty.Loaded() || empty.Known("Engineering") {
			t.Error("an empty book found something")
		}
	})

	t.Run("a broken document is refused and the last one stays", func(t *testing.T) {
		t.Parallel()

		loaded := book(t, directory.Document{Groups: groups(), Users: []directory.User{{UserName: signIn, Groups: []int{1}}}})

		for _, broken := range []string{`{`, `{"groups":[],"users":[{"userName":"x","groups":[4]}]}`} {
			if loadErr := loaded.Load([]byte(broken)); loadErr == nil {
				t.Errorf("%s was loaded", broken)
			}
		}

		if loaded.OnlyNamed("11111111-0000-0000-0000-000000000001") || !loaded.OnlyNamed("Security") || loaded.OnlyNamed("nobody") {
			t.Error("a name and an ID aren't told apart")
		}

		if !loaded.Known("Security") || !loaded.Known("11111111-0000-0000-0000-000000000001") || loaded.Known("security") {
			t.Error("the groups of the last valid document are gone")
		}
	})

	t.Run("the same directory has the same bytes", func(t *testing.T) {
		t.Parallel()

		first, _ := directory.Document{}.Encode()
		second, _ := directory.Document{Groups: []directory.Group{}, Users: []directory.User{}}.Encode()

		if string(first) != string(second) || string(first) != `{"groups":[],"users":[]}` {
			t.Errorf("%s and %s", first, second)
		}
	})
}
