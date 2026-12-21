package scim_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity/scim"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

const secret = "a-static-token-for-the-test"

// tenant is a server on an empty database, and a client that has its token.
type tenant struct {
	t        *testing.T
	server   *scim.Server
	database *postgres.Database
	changes  atomic.Int64
}

func newTenant(t *testing.T, options ...scim.Option) *tenant {
	t.Helper()

	made := &tenant{t: t, database: postgrestest.New(t)}
	access := scim.NewAccess(scim.WithSecrets(func(context.Context) (string, humane.Error) { return secret, nil }))
	made.server = scim.New(made.database, access, append(options, scim.WithChanged(func() { made.changes.Add(1) }))...)

	return made
}

// answer is what the server said.
type answer struct {
	status int
	header http.Header
	body   map[string]any
}

func (got answer) text(name string) string {
	value, _ := got.body[name].(string)

	return value
}

func (got answer) resources() []any {
	resources, _ := got.body["Resources"].([]any)

	return resources
}

// send sends a request. A body that starts with `@` is a file of
// testdata/entra, with texts replaced in pairs.
func (made *tenant) send(method, target, body string, replace ...string) answer {
	made.t.Helper()

	if name, isFile := strings.CutPrefix(body, "@"); isFile {
		content, readErr := os.ReadFile(filepath.Join("testdata", "entra", name))
		if readErr != nil {
			made.t.Fatal(readErr)
		}

		body = strings.NewReplacer(replace...).Replace(string(content))
	}

	request := httptest.NewRequestWithContext(made.t.Context(), method, "https://gateway.example.com"+target, strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+secret)
	request.Header.Set("Content-Type", scim.ContentType)

	recorder := httptest.NewRecorder()
	made.server.ServeHTTP(recorder, request)

	got := answer{status: recorder.Code, header: recorder.Header()}

	if recorder.Body.Len() > 0 {
		if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &got.body); decodeErr != nil {
			made.t.Fatalf("%s %s answered %q, which is not JSON", method, target, recorder.Body.String())
		}

		if recorder.Header().Get("Content-Type") != scim.ContentType {
			made.t.Errorf("%s %s answered as %q", method, target, recorder.Header().Get("Content-Type"))
		}
	}

	return got
}

// want sends a request and fails unless the status is the expected one.
func (made *tenant) want(status int, method, target, body string, replace ...string) answer {
	made.t.Helper()

	got := made.send(method, target, body, replace...)
	if got.status != status {
		made.t.Fatalf("%s %s = %d %v, want %d", method, target, got.status, got.body, status)
	}

	return got
}

func filter(resource, expression string) string {
	return scim.Path + resource + "?filter=" + url.QueryEscape(expression)
}

func dig(holder any, keys ...string) any {
	for _, key := range keys {
		inner, _ := holder.(map[string]any)
		holder = inner[key]
	}

	return holder
}

// The requests of Microsoft's tutorial, in the order of a provisioning
// cycle, each with the answer the tutorial shows.
func TestEntraUsers(t *testing.T) {
	t.Parallel()

	made := newTenant(t)
	users := scim.Path + "Users"

	// "Test Connection queries the SCIM endpoint for a user that doesn't
	// exist ... The expected correct response is HTTP 200 OK with an empty
	// SCIM ListResponse message."
	probe := made.want(http.StatusOK, http.MethodGet, filter("Users", `userName eq "non-existent user"`), "")
	if probe.body["totalResults"] != float64(0) || probe.resources() == nil || len(probe.resources()) != 0 || probe.body["startIndex"] != float64(1) {
		t.Fatalf("the probe for nobody = %v, want an empty list", probe.body)
	}

	created := made.want(http.StatusCreated, http.MethodPost, users, "@create-user.json")
	id := created.text("id")

	if id == "" || created.header.Get("Location") != "https://gateway.example.com/scim/v2/Users/"+id || dig(created.body, "meta", "location") != created.header.Get("Location") {
		t.Fatalf("created = %v, location %q", created.body, created.header.Get("Location"))
	}

	if created.text("externalId") != "0a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef" || created.body["active"] != true || dig(created.body, "name", "familyName") != "familyName" ||
		dig(created.body, "meta", "resourceType") != "User" || !slices.Contains(created.body["schemas"].([]any), any("urn:ietf:params:scim:schemas:core:2.0:User")) {
		t.Errorf("created = %v", created.body)
	}

	if again := made.want(http.StatusConflict, http.MethodPost, users, "@create-user.json"); again.text("scimType") != "uniqueness" || again.text("status") != "409" {
		t.Errorf("a second create = %v", again.body)
	}

	if read := made.want(http.StatusOK, http.MethodGet, users+"/"+id, ""); read.text("userName") != "Test_User_00aa00aa-bb11-cc22-dd33-44ee44ee44ee" {
		t.Errorf("read = %v", read.body)
	}

	// The ID of the tutorial, which is not one of ours.
	missing := made.want(http.StatusNotFound, http.MethodGet, users+"/5171a35d82074e068ce2", "")
	if missing.text("status") != "404" || !slices.Contains(missing.body["schemas"].([]any), any("urn:ietf:params:scim:api:messages:2.0:Error")) {
		t.Errorf("missing = %v", missing.body)
	}

	for _, expression := range []string{
		`userName eq "Test_User_00aa00aa-bb11-cc22-dd33-44ee44ee44ee"`,
		`userName eq "test_user_00AA00AA-bb11-cc22-dd33-44ee44ee44ee"`,
		`externalId eq 0a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef`,
		`emails[type eq "work"].value eq "Test_User_11bb11bb-cc22-dd33-ee44-55ff55ff55ff@testuser.com"`,
		`userName eq "Test_User_00aa00aa-bb11-cc22-dd33-44ee44ee44ee" and externalId eq "0a21f0f2-8d2a-4f8e-bf98-7363c4aed4ef"`,
	} {
		found := made.want(http.StatusOK, http.MethodGet, filter("Users", expression), "")
		if found.body["totalResults"] != float64(1) || len(found.resources()) != 1 || dig(found.resources()[0], "id") != id {
			t.Errorf("filter %s = %v", expression, found.body)
		}
	}

	patched := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, "@update-user-multi-valued.json")
	if dig(patched.body, "name", "familyName") != "updatedFamilyName" || dig(patched.body, "name", "givenName") != "givenName" ||
		dig(patched.body["emails"].([]any)[0], "value") != "updatedEmail@microsoft.com" || dig(patched.body["emails"].([]any)[0], "primary") != true {
		t.Errorf("after the update of two attributes = %v", patched.body)
	}

	if renamed := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, "@update-user-single-valued.json"); renamed.text("userName") != "5b50642d-79fc-4410-9e90-4c077cdd1a59@testuser.com" {
		t.Errorf("after the rename = %v", renamed.body)
	}

	managed := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, "@update-user-manager.json")
	if dig(managed.body["manager"].([]any)[0], "value") != "00aa00aa-bb11-cc22-dd33-44ee44ee44ee" {
		t.Errorf("after the manager was set = %v", managed.body)
	}

	nicknamed := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, "@add-attribute-default.json")
	if nicknamed.text("nickName") != "Babs" {
		t.Errorf("after the nickname was added = %v", nicknamed.body)
	}

	// Disabling, in the three forms Entra has for it, and enabling again.
	for _, form := range []string{"@disable-user.json", "@disable-user-default.json", "@disable-user-flag.json"} {
		if disabled := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, form); disabled.body["active"] != false {
			t.Errorf("%s: active = %v", form, disabled.body["active"])
		}

		// "The user object should be returned in a request whether or not
		// the user is active."
		made.want(http.StatusOK, http.MethodGet, users+"/"+id, "")

		enabled := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, `{"Operations":[{"op":"Replace","path":"active","value":"True"}]}`)
		if enabled.body["active"] != true {
			t.Errorf("after enabling: active = %v", enabled.body["active"])
		}
	}

	several := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, "@replace-attributes-default.json")
	enterprise := "urn:ietf:params:scim:schemas:extension:enterprise:2.0:User"

	if several.text("displayName") != "Pvlo" || several.text("externalId") != "Eqpj" || dig(several.body, "name", "givenName") != "Gtfd" || dig(several.body, enterprise, "employeeNumber") != "Eqpj" ||
		!slices.Contains(several.body["schemas"].([]any), any(enterprise)) {
		t.Errorf("after the replace of several attributes = %v", several.body)
	}

	flagged := made.want(http.StatusOK, http.MethodPatch, users+"/"+id, "@replace-attributes-flag.json")
	if flagged.text("displayName") != "Bjfe" || dig(flagged.body, "name", "givenName") != "Kkom" || dig(flagged.body, "name", "familyName") != "Unua" ||
		dig(flagged.body, enterprise, "employeeNumber") != "Aklq" || dig(flagged.body["emails"].([]any)[0], "value") != "TestMhvaes@test.microsoft.com" {
		t.Errorf("after the replace with the flag = %v", flagged.body)
	}

	if _, dotted := flagged.body["name.givenName"]; dotted {
		t.Error("a dotted key was kept as an attribute of its own")
	}

	// The older example, with nulls and a schema URN that lacks a colon.
	older := made.want(http.StatusCreated, http.MethodPost, users, "@create-user-with-nulls.json")
	if _, kept := older.body["title"]; kept || older.text("displayName") != "Joy Young" {
		t.Errorf("created from the older example = %v", older.body)
	}

	made.want(http.StatusNoContent, http.MethodDelete, users+"/"+id, "")
	made.want(http.StatusNotFound, http.MethodGet, users+"/"+id, "")
	made.want(http.StatusNotFound, http.MethodDelete, users+"/"+id, "")

	if gone := made.want(http.StatusOK, http.MethodGet, filter("Users", `externalId eq "Eqpj"`), ""); gone.body["totalResults"] != float64(0) {
		t.Errorf("a deleted user is still found: %v", gone.body)
	}

	if made.changes.Load() == 0 {
		t.Error("the server never said that something changed")
	}

	audited, auditErr := made.database.Audit(t.Context(), "")
	if auditErr != nil {
		t.Fatal(auditErr.Display())
	}

	for _, action := range []string{"scim.user.create", "scim.user.update", "scim.user.deactivate", "scim.user.reactivate", "scim.user.delete"} {
		if !slices.ContainsFunc(audited.Items, func(item v1alpha1.AuditEntry) bool {
			return item.Action == action && item.Actor == "scim:token-1" && item.Target == id
		}) {
			t.Errorf("the audit log has no %s of the client for the user", action)
		}
	}
}

func TestEntraGroups(t *testing.T) {
	t.Parallel()

	made := newTenant(t)
	groups, users := scim.Path+"Groups", scim.Path+"Users"

	first := made.want(http.StatusCreated, http.MethodPost, users, "@create-user.json").text("id")
	second := made.want(http.StatusCreated, http.MethodPost, users, "@create-user-with-nulls.json").text("id")

	created := made.want(http.StatusCreated, http.MethodPost, groups, "@create-group.json")
	id := created.text("id")

	// "Groups are created with an empty members list."
	if members, isList := created.body["members"].([]any); !isList || len(members) != 0 || created.text("externalId") != "8aa1a0c0-c4c3-4bc0-b4a5-2ef676900159" ||
		created.header.Get("Location") != "https://gateway.example.com/scim/v2/Groups/"+id {
		t.Fatalf("created = %v", created.body)
	}

	if again := made.want(http.StatusConflict, http.MethodPost, groups, "@create-group.json"); again.text("scimType") != "uniqueness" {
		t.Errorf("a second create = %v", again.body)
	}

	members := func() []string {
		t.Helper()

		read := made.want(http.StatusOK, http.MethodGet, groups+"/"+id, "")

		listed, _ := read.body["members"].([]any)
		found := make([]string, 0, len(listed))

		for _, member := range listed {
			found = append(found, dig(member, "value").(string))
		}

		slices.Sort(found)

		return found
	}

	both := []string{first, second}
	slices.Sort(both)

	if read := made.want(http.StatusOK, http.MethodGet, groups+"/"+id+"?excludedAttributes=members", ""); read.body["members"] != nil || read.text("displayName") != "displayName" {
		t.Errorf("read without members = %v", read.body)
	}

	byName := made.want(http.StatusOK, http.MethodGet, filter("Groups", `displayName eq "displayName"`)+"&excludedAttributes=members", "")
	if byName.body["totalResults"] != float64(1) || dig(byName.resources()[0], "id") != id || dig(byName.resources()[0], "members") != nil {
		t.Errorf("found by name = %v", byName.body)
	}

	if nobody := made.want(http.StatusOK, http.MethodGet, filter("Groups", `displayName eq "no such group"`), ""); nobody.body["totalResults"] != float64(0) {
		t.Errorf("found = %v", nobody.body)
	}

	// "Update to the group PATCH request should yield an HTTP 204 No
	// Content in the response."
	made.want(http.StatusNoContent, http.MethodPatch, groups+"/"+id, "@rename-group.json")

	if read := made.want(http.StatusOK, http.MethodGet, groups+"/"+id, ""); read.text("displayName") != "1879db59-3bdf-4490-ad68-ab880a269474updatedDisplayName" {
		t.Errorf("after the rename = %v", read.body)
	}

	// Adding twice is adding once.
	for range 2 {
		made.want(http.StatusNoContent, http.MethodPatch, groups+"/"+id, "@add-member.json", "f648f8d5ea4e4cd38e9c", first)
	}

	made.want(http.StatusNoContent, http.MethodPatch, groups+"/"+id, "@add-member.json", "f648f8d5ea4e4cd38e9c", second)

	if got := members(); !slices.Equal(got, both) {
		t.Fatalf("members = %v, want %v", got, both)
	}

	// The remove Entra sends by itself has the path `members` and the
	// member in the value. Read by the RFC alone it would empty the group.
	for _, form := range []struct{ file, placeholder string }{
		{file: "@remove-member.json", placeholder: "f648f8d5ea4e4cd38e9c"},
		{file: "@remove-member-default.json", placeholder: "u1091"},
		{file: "@remove-member-flag.json", placeholder: "7f4bc1a3-285e-48ae-8202-5accb43efb0e"},
	} {
		for range 2 {
			made.want(http.StatusNoContent, http.MethodPatch, groups+"/"+id, form.file, form.placeholder, first)
		}

		if got := members(); !slices.Equal(got, []string{second}) {
			t.Fatalf("%s: members = %v, want only %s", form.file, got, second)
		}

		made.want(http.StatusNoContent, http.MethodPatch, groups+"/"+id, "@add-member.json", "f648f8d5ea4e4cd38e9c", first)
	}

	// Only a remove with neither a value nor a filter means everyone.
	made.want(http.StatusNoContent, http.MethodPatch, groups+"/"+id, `{"Operations":[{"op":"remove","path":"members"}]}`)

	if got := members(); len(got) != 0 {
		t.Fatalf("members = %v, want none", got)
	}

	// A deleted user leaves their groups.
	made.want(http.StatusNoContent, http.MethodPatch, groups+"/"+id, "@add-member.json", "f648f8d5ea4e4cd38e9c", first)
	made.want(http.StatusNoContent, http.MethodDelete, users+"/"+first, "")

	if got := members(); len(got) != 0 {
		t.Errorf("members = %v after the user was deleted", got)
	}

	audited, auditErr := made.database.Audit(t.Context(), "")
	if auditErr != nil {
		t.Fatal(auditErr.Display())
	}

	if !slices.ContainsFunc(audited.Items, func(item v1alpha1.AuditEntry) bool {
		return item.Action == "scim.group.rename" && item.Target == id && item.Details["from"] == "displayName" &&
			item.Details["to"] == "1879db59-3bdf-4490-ad68-ab880a269474updatedDisplayName"
	}) {
		t.Errorf("the audit log doesn't say what the group was called before: %+v", audited.Items)
	}

	made.want(http.StatusNoContent, http.MethodDelete, groups+"/"+id, "")
	made.want(http.StatusNotFound, http.MethodGet, groups+"/"+id, "")
	made.want(http.StatusNotFound, http.MethodPatch, groups+"/"+id, "@rename-group.json")
}

func TestRequests(t *testing.T) {
	t.Parallel()

	made := newTenant(t, scim.WithStrictMembers(true))
	users, groups := scim.Path+"Users", scim.Path+"Groups"

	user := made.want(http.StatusCreated, http.MethodPost, users, `{"userName":"ada@example.com","password":"never kept"}`).text("id")
	group := made.want(http.StatusCreated, http.MethodPost, groups, `{"displayName":"Engineering","members":[{"value":"`+user+`"}]}`)

	if members := group.body["members"].([]any); len(members) != 1 || dig(members[0], "display") != "ada@example.com" {
		t.Errorf("a group created with a member = %v", group.body)
	}

	cases := []struct {
		name         string
		method       string
		target       string
		body         string
		wantStatus   int
		wantScimType string
	}{
		{name: "a filter with another operator", method: http.MethodGet, target: filter("Users", `userName sw "a"`), wantStatus: http.StatusBadRequest, wantScimType: "invalidFilter"},
		{name: "a filter on another attribute", method: http.MethodGet, target: filter("Users", `title eq "a"`), wantStatus: http.StatusBadRequest, wantScimType: "invalidFilter"},
		{name: "a filter with or", method: http.MethodGet, target: filter("Users", `userName eq "a" or userName eq "b"`), wantStatus: http.StatusBadRequest, wantScimType: "invalidFilter"},
		{name: "a user without a name", method: http.MethodPost, target: users, body: `{"externalId":"x"}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidValue"},
		{name: "a body that is no object", method: http.MethodPost, target: users, body: `[]`, wantStatus: http.StatusBadRequest, wantScimType: "invalidSyntax"},
		{name: "a group without a name", method: http.MethodPost, target: groups, body: `{}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidValue"},
		{name: "a remove without a path", method: http.MethodPatch, target: users + "/" + user, body: `{"Operations":[{"op":"remove"}]}`, wantStatus: http.StatusBadRequest, wantScimType: "noTarget"},
		{name: "an unknown operation", method: http.MethodPatch, target: users + "/" + user, body: `{"Operations":[{"op":"move","path":"title"}]}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidSyntax"},
		{name: "a path that is none", method: http.MethodPatch, target: users + "/" + user, body: `{"Operations":[{"op":"add","path":"emails[type eq","value":"x"}]}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidPath"},
		{name: "no operations", method: http.MethodPatch, target: users + "/" + user, body: `{"Operations":[]}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidSyntax"},
		{name: "a patch that removes the user name", method: http.MethodPatch, target: users + "/" + user, body: `{"Operations":[{"op":"remove","path":"userName"}]}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidValue"},
		{name: "an unknown member, on a strict server", method: http.MethodPatch, target: groups + "/" + group.text("id"), body: `{"Operations":[{"op":"add","path":"members","value":[{"value":"nobody"}]}]}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidValue"},
		{name: "a new group with an unknown member, on a strict server", method: http.MethodPost, target: groups, body: `{"displayName":"Security","members":[{"value":"nobody"}]}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidValue"},
		{name: "a member without a value", method: http.MethodPatch, target: groups + "/" + group.text("id"), body: `{"Operations":[{"op":"add","path":"members","value":[{}]}]}`, wantStatus: http.StatusBadRequest, wantScimType: "invalidValue"},
		{name: "an address that doesn't exist", method: http.MethodGet, target: scim.Path + "Devices", wantStatus: http.StatusNotFound},
		{name: "a count that is no number", method: http.MethodGet, target: users + "?count=many", wantStatus: http.StatusBadRequest, wantScimType: "invalidValue"},
	}

	for _, tc := range cases {
		got := made.want(tc.wantStatus, tc.method, tc.target, tc.body)
		if got.text("scimType") != tc.wantScimType || got.text("detail") == "" {
			t.Errorf("%s: answer = %v, want scimType %q and a detail", tc.name, got.body, tc.wantScimType)
		}
	}

	t.Run("a group that was refused doesn't exist", func(t *testing.T) {
		if found := made.want(http.StatusOK, http.MethodGet, filter("Groups", `displayName eq "Security"`), ""); len(found.resources()) != 0 {
			t.Errorf("the group exists without the member that was refused: %v", found.body)
		}
	})

	t.Run("a refused patch changes nothing", func(t *testing.T) {
		made.want(http.StatusBadRequest, http.MethodPatch, users+"/"+user, `{"Operations":[{"op":"replace","path":"title","value":"Engineer"},{"op":"remove"}]}`)

		if read := made.want(http.StatusOK, http.MethodGet, users+"/"+user, ""); read.body["title"] != nil {
			t.Errorf("the first operation of a refused patch was kept: %v", read.body)
		}
	})

	t.Run("the password is not kept", func(t *testing.T) {
		if read := made.want(http.StatusOK, http.MethodGet, users+"/"+user, ""); read.body["password"] != nil {
			t.Error("the server gave a password back")
		}
	})

	t.Run("a put replaces the user and the members of a group", func(t *testing.T) {
		other := made.want(http.StatusCreated, http.MethodPost, users, `{"userName":"grace@example.com","title":"Admiral"}`).text("id")

		replaced := made.want(http.StatusOK, http.MethodPut, users+"/"+other, `{"userName":"grace@example.com","displayName":"Grace"}`)
		if replaced.body["title"] != nil || replaced.text("displayName") != "Grace" || replaced.text("id") != other {
			t.Errorf("after the put = %v", replaced.body)
		}

		put := made.want(http.StatusOK, http.MethodPut, groups+"/"+group.text("id"), `{"displayName":"Engineering","members":[{"value":"`+other+`"}]}`)
		if members := put.body["members"].([]any); len(members) != 1 || dig(members[0], "value") != other {
			t.Errorf("after the put of the group = %v", put.body)
		}
	})

	t.Run("pages", func(t *testing.T) {
		page := made.want(http.StatusOK, http.MethodGet, users+"?startIndex=2&count=1", "")
		if page.body["totalResults"] != float64(2) || page.body["itemsPerPage"] != float64(1) || page.body["startIndex"] != float64(2) {
			t.Errorf("page = %v", page.body)
		}

		if total := made.want(http.StatusOK, http.MethodGet, users+"?count=0", ""); total.body["totalResults"] != float64(2) || len(total.resources()) != 0 {
			t.Errorf("total alone = %v", total.body)
		}
	})

	t.Run("discovery", func(t *testing.T) {
		config := made.want(http.StatusOK, http.MethodGet, scim.Path+"ServiceProviderConfig", "")
		if dig(config.body, "patch", "supported") != true || dig(config.body, "bulk", "supported") != false {
			t.Errorf("config = %v", config.body)
		}

		if types := made.want(http.StatusOK, http.MethodGet, scim.Path+"ResourceTypes", ""); types.body["totalResults"] != float64(2) {
			t.Errorf("resource types = %v", types.body)
		}

		made.want(http.StatusOK, http.MethodGet, scim.Path+"ResourceTypes/User", "")

		schemas := made.want(http.StatusOK, http.MethodGet, scim.Path+"Schemas", "")
		if schemas.body["totalResults"] != float64(3) || len(schemas.resources()) != 3 {
			t.Errorf("schemas = %v", schemas.body)
		}

		made.want(http.StatusOK, http.MethodGet, scim.Path+"Schemas/urn:ietf:params:scim:schemas:core:2.0:Group", "")
		made.want(http.StatusNotFound, http.MethodGet, scim.Path+"Schemas/urn:example:none", "")
	})
}

// Whether somebody may come in is never guessed. A value that is neither
// true nor false is refused, and a request that doesn't say it changes
// nothing.
func TestActive(t *testing.T) {
	t.Parallel()

	made := newTenant(t)
	users := scim.Path + "Users"

	patch := func(value string) string {
		return `{"Operations":[{"op":"replace","path":"active","value":` + value + `}]}`
	}

	for number, value := range []string{`0`, `1`, `""`, `"no"`, `[{"value":"False"}]`, `{"value":false}`, `[]`} {
		made.want(http.StatusBadRequest, http.MethodPost, users, `{"userName":"refused-`+strconv.Itoa(number)+`@example.com","active":`+value+`}`)
	}

	created := made.want(http.StatusCreated, http.MethodPost, users, `{"userName":"ada@example.com"}`)
	if created.body["active"] != true {
		t.Errorf("a new user that says nothing = %v, want an active one", created.body)
	}

	user := users + "/" + created.text("id")

	steps := []struct {
		name       string
		method     string
		body       string
		wantStatus int
		want       bool
	}{
		{name: "text, as Microsoft Entra sends it", method: http.MethodPatch, body: patch(`"False"`), wantStatus: http.StatusOK},
		{name: "a put without it", method: http.MethodPut, body: `{"userName":"ada@example.com","title":"Engineer"}`, wantStatus: http.StatusOK},
		{name: "a put with null", method: http.MethodPut, body: `{"userName":"ada@example.com","active":null}`, wantStatus: http.StatusOK},
		{name: "a patch of something else", method: http.MethodPatch, body: `{"Operations":[{"op":"replace","path":"title","value":"Admiral"}]}`, wantStatus: http.StatusOK},
		{name: "a patch that removes it", method: http.MethodPatch, body: `{"Operations":[{"op":"remove","path":"active"}]}`, wantStatus: http.StatusOK},
		{name: "a patch to null", method: http.MethodPatch, body: patch(`null`), wantStatus: http.StatusOK},
		{name: "a patch to a number", method: http.MethodPatch, body: patch(`1`), wantStatus: http.StatusBadRequest},
		{name: "a patch to a list", method: http.MethodPatch, body: patch(`[{"value":"False"}]`), wantStatus: http.StatusBadRequest},
		{name: "a put with a word", method: http.MethodPut, body: `{"userName":"ada@example.com","active":"yes"}`, wantStatus: http.StatusBadRequest},
		{name: "enabled again", method: http.MethodPatch, body: patch(`"TRUE"`), wantStatus: http.StatusOK, want: true},
		{name: "a put without it, for an active user", method: http.MethodPut, body: `{"userName":"ada@example.com"}`, wantStatus: http.StatusOK, want: true},
		{name: "a put with a boolean", method: http.MethodPut, body: `{"userName":"ada@example.com","active":false}`, wantStatus: http.StatusOK},
	}

	for _, step := range steps {
		if got := made.want(step.wantStatus, step.method, user, step.body); step.wantStatus == http.StatusBadRequest && got.text("scimType") != "invalidValue" {
			t.Errorf("%s: %v, want invalidValue", step.name, got.body)
		}

		if read := made.want(http.StatusOK, http.MethodGet, user, ""); read.body["active"] != step.want {
			t.Errorf("%s: active = %v, want %t", step.name, read.body["active"], step.want)
		}
	}
}

// repeating is a directory whose database stopped the first attempt of
// every change, as Postgres does when two of them wait for each other.
type repeating struct {
	*storemocks.Directory
}

func (kept repeating) ChangeDirectoryGroup(ctx context.Context, identifier string,
	change func(store.DirectoryGroup) (store.DirectoryGroup, store.MemberChange, *v1alpha1.AuditEntry, humane.Error),
) (store.DirectoryGroup, humane.Error) {
	return kept.Directory.ChangeDirectoryGroup(ctx, identifier, func(before store.DirectoryGroup) (store.DirectoryGroup, store.MemberChange, *v1alpha1.AuditEntry, humane.Error) {
		_, _, _, _ = change(before)

		return change(before)
	})
}

// A change of a group is worked out again when the database starts over, and
// has to come out the same.
func TestRepeatedGroupChange(t *testing.T) {
	t.Parallel()

	kept := repeating{Directory: &storemocks.Directory{}}
	made := &tenant{t: t, server: scim.New(kept, scim.NewAccess(scim.WithSecrets(fixed(secret))))}

	user := made.want(http.StatusCreated, http.MethodPost, scim.Path+"Users", `{"userName":"ada@example.com"}`).text("id")
	group := made.want(http.StatusCreated, http.MethodPost, scim.Path+"Groups", `{"displayName":"Engineering"}`).text("id")

	for _, step := range []struct {
		method, body string
		wantStatus   int
	}{
		{method: http.MethodPut, wantStatus: http.StatusOK, body: `{"displayName":"Platform","members":[{"value":"` + user + `"}]}`},
		{method: http.MethodPatch, wantStatus: http.StatusNoContent, body: `{"Operations":[{"op":"add","path":"members","value":[{"value":"` + user + `"}]}]}`},
	} {
		made.want(step.wantStatus, step.method, scim.Path+"Groups/"+group, step.body)

		read := made.want(http.StatusOK, http.MethodGet, scim.Path+"Groups/"+group, "")
		if members, _ := read.body["members"].([]any); len(members) != 1 || read.text("displayName") != "Platform" {
			t.Errorf("after a repeated %s = %v, want the name and the member", step.method, read.body)
		}
	}
}

// A member the identity provider names before it sent the user is kept, and
// is the user once they arrive.
func TestMemberBeforeUser(t *testing.T) {
	t.Parallel()

	made := newTenant(t)
	group := made.want(http.StatusCreated, http.MethodPost, scim.Path+"Groups", `{"displayName":"Engineering","externalId":"group-object-id"}`).text("id")

	made.want(http.StatusNoContent, http.MethodPatch, scim.Path+"Groups/"+group, `{"Operations":[{"op":"Add","path":"members","value":[{"value":"user-object-id"}]}]}`)

	if listed := made.want(http.StatusOK, http.MethodGet, scim.Path+"Users", ""); listed.body["totalResults"] != float64(0) {
		t.Errorf("the placeholder is listed as a user: %v", listed.body)
	}

	user := made.want(http.StatusCreated, http.MethodPost, scim.Path+"Users", `{"userName":"ada@example.com","externalId":"user-object-id"}`).text("id")
	read := made.want(http.StatusOK, http.MethodGet, scim.Path+"Groups/"+group, "")

	if members := read.body["members"].([]any); len(members) != 1 || dig(members[0], "value") != user {
		t.Errorf("members = %v, want the user who arrived", read.body["members"])
	}
}
