package scim_test

import (
	"fmt"
	"net/http"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/identity/directory"
)

// A first sync as Microsoft Entra does it: for every user and group a query
// by its key and then a create, and the members of each group in requests of
// their own. AIGW_SCIM_USERS sets the size; `mise run test` uses a small
// one, and a run with 5,000 users and 300 groups is the check that a large
// organization finishes its first cycle.
func TestInitialSync(t *testing.T) { //nolint:paralleltest // It measures time.
	users, groups := 200, 12

	if size, sizeErr := strconv.Atoi(os.Getenv("AIGW_SCIM_USERS")); sizeErr == nil && size > 0 {
		users, groups = size, max(size*300/5000, 1)
	}

	made := newTenant(t)
	started := time.Now()
	identifiers := make([]string, 0, users)

	var slowest time.Duration

	timed := func(status int, method, target, body string) answer {
		t.Helper()

		before := time.Now()
		got := made.want(status, method, target, body)
		slowest = max(slowest, time.Since(before))

		return got
	}

	for user := range users {
		name := fmt.Sprintf("person.%d@example.com", user)

		if found := timed(http.StatusOK, http.MethodGet, filter("Users", `userName eq "`+name+`"`), ""); len(found.resources()) != 0 {
			t.Fatalf("%s exists before it was created", name)
		}

		created := timed(http.StatusCreated, http.MethodPost, "/scim/v2/Users", fmt.Sprintf(
			`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User","urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"],"externalId":"11111111-0000-4000-8000-%012d","userName":%q,"active":true,"displayName":"Person %d","emails":[{"primary":true,"type":"work","value":%q}],"name":{"givenName":"Person","familyName":"%d"}}`,
			user, name, user, name, user))

		identifiers = append(identifiers, created.text("id"))
	}

	usersDone := time.Since(started)

	// Every person is in three groups, and the members arrive twenty at a
	// time.
	const batch = 20

	requests := 2 * users

	for group := range groups {
		name := fmt.Sprintf("team-%d", group)

		timed(http.StatusOK, http.MethodGet, filter("Groups", `displayName eq "`+name+`"`)+"&excludedAttributes=members", "")

		created := timed(http.StatusCreated, http.MethodPost, "/scim/v2/Groups", fmt.Sprintf(
			`{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"externalId":"00000000-0000-4000-8000-%012d","displayName":%q,"members":[]}`, group, name))

		requests += 2

		var members []string

		for user := range users {
			if user%groups == group || (user+7)%groups == group || (user+31)%groups == group {
				members = append(members, identifiers[user])
			}
		}

		for len(members) > 0 {
			count := min(batch, len(members))
			values := ""

			for _, member := range members[:count] {
				values += `,{"value":"` + member + `"}`
			}

			timed(http.StatusNoContent, http.MethodPatch, "/scim/v2/Groups/"+created.text("id"),
				`{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Add","path":"members","value":[`+values[1:]+`]}]}`)

			members = members[count:]
			requests++
		}
	}

	total := time.Since(started)

	before := time.Now()

	document, readErr := made.database.PublishedDirectory(t.Context(), "entra")
	if readErr != nil {
		t.Fatal(readErr.Display())
	}

	content, encodeErr := document.Encode()
	if encodeErr != nil {
		t.Fatal(encodeErr.Display())
	}

	read := time.Since(before)

	if len(document.Users) != users || len(document.Groups) != groups {
		t.Fatalf("the directory holds %d users and %d groups, want %d and %d", len(document.Users), len(document.Groups), users, groups)
	}

	memberships := 0
	for _, user := range document.Users {
		memberships += len(user.Groups)
	}

	if groups > 31 && memberships != 3*users {
		t.Errorf("%d memberships, want %d", memberships, 3*users)
	}

	loaded := directory.NewBook()
	if loadErr := loaded.Load(content); loadErr != nil {
		t.Fatal(loadErr.Display())
	}

	t.Logf("%d users in %s, %d groups with %d memberships in %s, %d requests, %.0f a second, the slowest took %s",
		users, usersDone.Round(time.Millisecond), groups, memberships, (total - usersDone).Round(time.Millisecond), requests, float64(requests)/total.Seconds(), slowest.Round(time.Millisecond))
	t.Logf("the directory is %d bytes, read from Postgres and encoded in %s", len(content), read.Round(time.Millisecond))

	// Microsoft asks for 25 requests a second of a server in its gallery.
	if rate := float64(requests) / total.Seconds(); rate < 25 {
		t.Errorf("%.0f requests a second, and Microsoft Entra expects 25", rate)
	}
}
