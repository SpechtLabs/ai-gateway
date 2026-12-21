package admin_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
)

// gateway answers like the admin API and remembers what it was asked.
func gateway(t *testing.T, answers map[string]any) (*admin.Client, *[]string) { //nolint:golint-sl,nolintlint // The answers are whatever encodes to JSON.
	t.Helper()

	asked := []string{}

	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		asked = append(asked, request.URL.RequestURI())

		if request.Header.Get("Authorization") != "Bearer a-token" {
			writer.WriteHeader(http.StatusUnauthorized)

			return
		}

		answer, known := answers[request.URL.RequestURI()]
		if !known {
			writer.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(writer).Encode(v1alpha1.Error{Message: "Your account is disabled.", Advice: []string{"Ask an administrator."}, Code: "account_deactivated"})

			return
		}

		_ = json.NewEncoder(writer).Encode(answer)
	}))
	t.Cleanup(server.Close)

	return admin.New(server.URL, func(context.Context) (string, humane.Error) { return "a-token", nil }), &asked
}

func TestUsersFollowsThePages(t *testing.T) {
	t.Parallel()

	client, asked := gateway(t, map[string]any{
		"/api/v1/users?q=example.com":             v1alpha1.UserList{Items: []v1alpha1.User{{ID: "entra:a"}, {ID: "entra:b"}}, NextPage: "p 2"},
		"/api/v1/users?page=p+2&q=example.com":    v1alpha1.UserList{Items: []v1alpha1.User{{ID: "scim:c"}}, NextPage: "p3"},
		"/api/v1/users?page=p3&q=example.com":     v1alpha1.UserList{Items: []v1alpha1.User{}},
		"/api/v1/users/scim:c":                    v1alpha1.User{ID: "scim:c"},
		"/api/v1/groups":                          v1alpha1.GroupList{Items: []v1alpha1.Group{{ID: "token:role/reader"}}},
		"/api/v1/groups/token:role%2Freader":      v1alpha1.GroupDetail{Group: v1alpha1.Group{ID: "token:role/reader", Members: 1}},
		"/api/v1/groups/two%20words%3F":           v1alpha1.GroupDetail{Group: v1alpha1.Group{ID: "0190", Name: "two words?"}},
		"/api/v1/users?q=nobody%40example.com%26": v1alpha1.UserList{},
	})

	users, usersErr := client.Users(t.Context(), "example.com")
	if usersErr != nil {
		t.Fatal(usersErr.Display())
	}

	ids := make([]string, 0, len(users))
	for _, user := range users {
		ids = append(ids, user.ID)
	}

	if want := []string{"entra:a", "entra:b", "scim:c"}; !slices.Equal(ids, want) {
		t.Errorf("users = %v, want %v", ids, want)
	}

	if none, noneErr := client.Users(t.Context(), "nobody@example.com&"); noneErr != nil || none == nil || len(none) != 0 {
		t.Errorf("users = %v, %v, want an empty list", none, noneErr)
	}

	if user, userErr := client.User(t.Context(), "scim:c"); userErr != nil || user.ID != "scim:c" {
		t.Errorf("user = %+v, %v", user, userErr)
	}

	if list, listErr := client.Groups(t.Context()); listErr != nil || len(list.Items) != 1 {
		t.Errorf("groups = %+v, %v", list, listErr)
	}

	// A name with a slash or a question mark stays one part of the path.
	for identifier, want := range map[string]string{"token:role/reader": "token:role/reader", "two words?": "0190"} {
		if group, groupErr := client.Group(t.Context(), identifier); groupErr != nil || group.ID != want {
			t.Errorf("group %q = %+v, %v (asked %v)", identifier, group, groupErr, *asked)
		}
	}

	// What the gateway refuses is passed on in its words.
	_, refusedErr := client.User(t.Context(), "entra:gone")
	if refusedErr == nil || refusedErr.Error() != "Your account is disabled." || !slices.Equal(refusedErr.Advice(), []string{"Ask an administrator."}) {
		t.Errorf("error = %v", refusedErr)
	}
}

func TestRefusalsStopAtTheLimit(t *testing.T) {
	t.Parallel()

	from := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	item := func(id string) v1alpha1.RefusedRequest { return v1alpha1.RefusedRequest{RequestID: id} }

	client, asked := gateway(t, map[string]any{
		"/api/v1/refusals?from=2026-12-01T08%3A00%3A00Z&user=entra%3Aa":          v1alpha1.RefusedRequestList{Items: []v1alpha1.RefusedRequest{item("1"), item("2")}, NextPage: "p 2", NotListed: 7},
		"/api/v1/refusals?from=2026-12-01T08%3A00%3A00Z&page=p+2&user=entra%3Aa": v1alpha1.RefusedRequestList{Items: []v1alpha1.RefusedRequest{item("3"), item("4")}, NextPage: "p3", NotListed: 7},
		"/api/v1/refusals?from=2026-12-01T08%3A00%3A00Z&page=p3&user=entra%3Aa":  v1alpha1.RefusedRequestList{Items: []v1alpha1.RefusedRequest{item("5")}, NotListed: 7},
		"/api/v1/refusals?": v1alpha1.RefusedRequestList{},
	})

	cases := []struct {
		name      string
		limit     int
		want      []string
		wantMore  bool
		wantCalls int
	}{
		{name: "less than a page", limit: 1, want: []string{"1"}, wantMore: true, wantCalls: 1},
		{name: "a page exactly, with another behind it", limit: 2, want: []string{"1", "2"}, wantMore: true, wantCalls: 1},
		{name: "into the second page", limit: 3, want: []string{"1", "2", "3"}, wantMore: true, wantCalls: 2},
		{name: "all of them exactly", limit: 5, want: []string{"1", "2", "3", "4", "5"}, wantCalls: 3},
		{name: "more than there are", limit: 50, want: []string{"1", "2", "3", "4", "5"}, wantCalls: 3},
		{name: "no limit", want: []string{"1", "2", "3", "4", "5"}, wantCalls: 3},
	}

	for _, tc := range cases {
		// One after the other: they count the calls of one gateway.
		before := len(*asked)

		list, more, listErr := client.Refusals(t.Context(), admin.RefusalQuery{From: from, User: "entra:a", Limit: tc.limit})
		if listErr != nil {
			t.Fatalf("%s: %s", tc.name, listErr.Display())
		}

		ids := make([]string, 0, len(list.Items))
		for _, refused := range list.Items {
			ids = append(ids, refused.RequestID)
		}

		if !slices.Equal(ids, tc.want) || more != tc.wantMore || list.NotListed != 7 || list.NextPage != "" || len(*asked)-before != tc.wantCalls {
			t.Errorf("%s: got %v, more %v, %d not listed, next page %q after %d calls; want %v, more %v, 7 and %d calls",
				tc.name, ids, more, list.NotListed, list.NextPage, len(*asked)-before, tc.want, tc.wantMore, tc.wantCalls)
		}
	}

	if none, more, noneErr := client.Refusals(t.Context(), admin.RefusalQuery{}); noneErr != nil || none.Items == nil || len(none.Items) != 0 || more {
		t.Errorf("without refusals it returned %+v, %v, %v, want an empty list", none, more, noneErr)
	}
}
