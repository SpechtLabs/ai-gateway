package adminapi

import (
	"context"
	"net/http"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// An account the identity provider disabled or never sent has a token that
// is fine, so the answer is 403 with a code, and not the 401 that makes a
// client sign in again.
func TestAccountRefusals(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		problem    humane.Error
		wantStatus int
		wantCode   string
	}{
		{name: "disabled", problem: humane.Wrap(identity.ErrDeactivated, "Your account is disabled.", "Ask an administrator."), wantStatus: http.StatusForbidden, wantCode: "account_deactivated"},
		{name: "never sent", problem: humane.Wrap(identity.ErrNotProvisioned, "Your account isn't set up for this gateway.", "Ask an administrator."), wantStatus: http.StatusForbidden, wantCode: "account_not_provisioned"},
		{name: "signed out", problem: humane.New("You aren't signed in.", "Sign in."), wantStatus: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := newWorld()
			test.handler.callers = brokenCallers{problem: tc.problem}

			for _, path := range []string{"/api/v1/me", "/api/v1/users", "/api/v1/groups"} {
				status, body := send(t, test.handler, "", http.MethodGet, path, "", nil)

				var answer v1alpha1.Error
				decodeInto(t, body, &answer)

				if status != tc.wantStatus || answer.Code != tc.wantCode || answer.Message != tc.problem.Error() || len(answer.Advice) == 0 {
					t.Errorf("%s = %d %s, want %d with the code %q", path, status, body, tc.wantStatus, tc.wantCode)
				}

				if (tc.wantCode == "") == strings.Contains(body, `"code"`) {
					t.Errorf("%s: the code is in the answer = %t: %s", path, tc.wantCode != "", body)
				}
			}
		})
	}
}

func groupRules() *config.Config {
	return &config.Config{
		Auth:         config.Auth{AdminGroups: []string{"admin"}, ViewerGroups: []string{"viewer", "Engineering"}},
		Routes:       []config.Route{{Groups: []string{"Engineering"}}},
		DataPolicies: []config.DataPolicy{{Groups: []string{"group-1", "sales"}}},
		ModelAccess:  config.ModelAccess{Grants: []config.Grant{{Group: "Engineering"}, {Group: "group-1"}, {Group: "design-id"}, {User: "eva@example.com"}}},
		Budgets:      []config.Budget{{Name: "weekly", Limits: []config.BudgetLimit{{Group: "sales"}, {Group: "role.reader"}, {User: "eva@example.com"}}}},
	}
}

func TestNamedGroups(t *testing.T) {
	t.Parallel()

	want := map[string][]string{
		"admin":       {"auth.adminGroups"},
		"viewer":      {"auth.viewerGroups"},
		"Engineering": {"auth.viewerGroups", "modelAccess.grants", "routes"},
		"group-1":     {"dataPolicies", "modelAccess.grants"},
		"design-id":   {"modelAccess.grants"},
		"sales":       {"budgets.weekly", "dataPolicies"},
		"role.reader": {"budgets.weekly"},
	}

	got := NamedGroups(groupRules())
	if len(got) != len(want) {
		t.Errorf("groups = %v, want %v", got, want)
	}

	for name, places := range want {
		if !slices.Equal(got[name], places) {
			t.Errorf("%s is named by %v, want %v", name, got[name], places)
		}
	}
}

func groupWorld(known func(string) bool) *world {
	test := newWorld(WithConfig(ConfigView{YAML: "a: 1\n", Groups: NamedGroups(groupRules()), KnownGroup: known}))
	test.stored.Circles = []v1alpha1.GroupDetail{
		{ID: "0190", Name: "Design", Source: v1alpha1.GroupSourceSCIM},
		{ID: "0191", ExternalID: "group-1", Name: "Engineering", Source: v1alpha1.GroupSourceSCIM, Members: 2,
			People: []v1alpha1.GroupMember{{ID: "entra:ada", Name: "Ada", Active: true}, {ID: "scim:0192", Name: "Grace"}}},
		{ID: "token:role.reader", Name: "role.reader", Source: v1alpha1.GroupSourceSignIn, Members: 1},
		{ID: "token:group-1", Name: "group-1", Source: v1alpha1.GroupSourceSignIn},
	}

	return test
}

func TestGroups(t *testing.T) {
	t.Parallel()

	test := groupWorld(nil)

	status, body := send(t, test.handler, "viewer-1", http.MethodGet, "/api/v1/groups", "", nil)
	if status != http.StatusOK {
		t.Fatalf("status = %d: %s", status, body)
	}

	var list v1alpha1.GroupList
	decodeInto(t, body, &list)

	// A provisioned group is used by the rules that name it and by those
	// that name its ID. A token group has only its name.
	want := [][]string{{}, {"auth.viewerGroups", "dataPolicies", "modelAccess.grants", "routes"}, {"budgets.weekly"}, {"dataPolicies", "modelAccess.grants"}}

	for place, group := range list.Items {
		if !slices.Equal(group.UsedBy, want[place]) || group.UsedBy == nil {
			t.Errorf("%s is used by %v, want %v", group.Name, group.UsedBy, want[place])
		}
	}

	cases := []struct {
		name       string
		user       string
		path       string
		wantStatus int
		want       []string
	}{
		{name: "one group with its people", user: "viewer-1", path: "/api/v1/groups/0191", wantStatus: http.StatusOK,
			want: []string{`"id":"0191","externalId":"group-1","name":"Engineering","source":"scim","members":2`, `"usedBy":["auth.viewerGroups","dataPolicies","modelAccess.grants","routes"]`,
				`"people":[{"id":"entra:ada","name":"Ada","active":true},{"id":"scim:0192","name":"Grace","active":false}]`}},
		{name: "a group nobody is in has an empty list", user: "admin-1", path: "/api/v1/groups/0190", wantStatus: http.StatusOK, want: []string{`"people":[]`, `"usedBy":[]`}},
		{name: "a group of tokens", user: "viewer-1", path: "/api/v1/groups/token:role.reader", wantStatus: http.StatusOK, want: []string{`"source":"token"`, `"usedBy":["budgets.weekly"]`}},
		{name: "no such group", user: "viewer-1", path: "/api/v1/groups/nothing", wantStatus: http.StatusNotFound, want: []string{"There is no such group."}},
		{name: "a user may not list groups", user: "user-1", path: "/api/v1/groups", wantStatus: http.StatusForbidden, want: []string{"viewer or admin"}},
		{name: "a user may not read a group", user: "user-1", path: "/api/v1/groups/0191", wantStatus: http.StatusForbidden, want: []string{"viewer or admin"}},
		{name: "nobody is nobody", path: "/api/v1/groups", wantStatus: http.StatusUnauthorized, want: []string{"signed in"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, body := send(t, test.handler, tc.user, http.MethodGet, tc.path, "", nil)

			for _, want := range tc.want {
				if status != tc.wantStatus || !strings.Contains(body, want) {
					t.Errorf("%s = %d %s, want %d with %s", tc.path, status, body, tc.wantStatus, want)
				}
			}
		})
	}
}

// A rule for a group nobody has does nothing, and the name is the usual
// reason. Where no identity provider sends groups, nothing is said: a role
// nobody signed in with yet is no mistake.
func TestGroupWarnings(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		known    func(string) bool
		want     []string
		wantNone []string
	}{
		{name: "without SCIM", wantNone: []string{"nobody has the group"}},
		{name: "the directory knows some, and tokens some of the rest", known: func(group string) bool { return group == "Engineering" },
			want: []string{
				"auth.adminGroups: nobody has the group admin.", "modelAccess.grants: nobody has the group design-id.",
				"budgets.weekly: nobody has the group sales.", "dataPolicies: nobody has the group sales. The identity provider sent no group with this name or ID",
				"Check the name, or use the ID the identity provider has for the group.",
			},
			// The caller is a viewer, so somebody has that group.
			wantNone: []string{"the group Engineering", "the group group-1", "the group role.reader", "the group viewer"}},
		{name: "a directory that isn't loaded leaves it to the store", known: func(string) bool { return false }, wantNone: []string{"the group Engineering", "the group group-1"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			status, body := send(t, groupWorld(tc.known).handler, "viewer-1", http.MethodGet, "/api/v1/config", "", nil)
			if status != http.StatusOK {
				t.Fatalf("status = %d: %s", status, body)
			}

			var shown v1alpha1.Config
			decodeInto(t, body, &shown)

			warnings := strings.Join(shown.Warnings, "\n")

			for _, want := range tc.want {
				if !strings.Contains(warnings, want) {
					t.Errorf("the warnings lack %q:\n%s", want, warnings)
				}
			}

			for _, unwanted := range tc.wantNone {
				if strings.Contains(warnings, unwanted) {
					t.Errorf("the warnings have %q:\n%s", unwanted, warnings)
				}
			}
		})
	}
}

// linker records what it is asked to match.
type linker struct {
	asked   []string
	problem humane.Error
}

func (fake *linker) LinkDirectory(_ context.Context, issuer string) humane.Error {
	fake.asked = append(fake.asked, issuer)

	return fake.problem
}

// With SCIM, a list matches the provisioned users to the people who sent
// requests before it answers, and answers all the same if that fails.
func TestListsMatchProvisionedUsersFirst(t *testing.T) {
	t.Parallel()

	paths := []string{"/api/v1/users", "/api/v1/users/entra:user-1", "/api/v1/groups", "/api/v1/groups/0191"}

	cases := []struct {
		name    string
		linker  *linker
		problem humane.Error
		want    int
	}{
		{name: "without SCIM nothing is matched"},
		{name: "with SCIM every list asks once", linker: &linker{}, want: 1},
		{name: "a failure to match is no failure of the list", linker: &linker{problem: away()}, want: 1},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			test := groupWorld(nil)
			if tc.linker != nil {
				WithProvisioning(tc.linker, "entra")(test.handler)
			} else {
				tc.linker = &linker{}
			}

			for place, path := range paths {
				if status, body := send(t, test.handler, "viewer-1", http.MethodGet, path, "", nil); status != http.StatusOK {
					t.Errorf("%s = %d %s", path, status, body)
				}

				if len(tc.linker.asked) != tc.want*(place+1) {
					t.Errorf("after %s the store was asked to match %d times, want %d", path, len(tc.linker.asked), tc.want*(place+1))
				}
			}

			if slices.ContainsFunc(tc.linker.asked, func(issuer string) bool { return issuer != "entra" }) {
				t.Errorf("issuers = %v, want entra", tc.linker.asked)
			}
		})
	}
}
