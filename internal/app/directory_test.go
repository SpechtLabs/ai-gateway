package app_test

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

const inferenceBody = `{"model":"claude-haiku-5-5","max_tokens":64,"messages":[{"role":"user","content":"hello"}]}`

// provisioned is a gateway whose only model is for the group `engineers`,
// which no token carries: it comes from SCIM.
func provisioned(t *testing.T, create string) *gateway {
	t.Helper()

	return startWith(t, func(content string) string {
		content = strings.Replace(content, `modelAccess: { default: [general] }`,
			`modelAccess: { default: [], restricted: [general], grants: [{ group: engineers, models: [general] }] }`, 1)
		content = strings.Replace(content, "auth:\n", "auth:\n  users: { create: "+create+", serviceAccounts: [robot] }\n", 1)

		return content + "scim: { issuer: mock, tokens: [\"env://TEST_SCIM_TOKEN\"] }\n"
	})
}

// scim sends one SCIM request and returns the status and the decoded answer.
func (gateway *gateway) scim(t *testing.T, method, path, body string) (int, map[string]any) {
	t.Helper()

	status, answer := gateway.send(t, method, gateway.address+"/scim/v2/"+path, scimToken, body, "")

	decoded := map[string]any{}
	if answer != "" {
		if decodeErr := json.Unmarshal([]byte(answer), &decoded); decodeErr != nil {
			t.Fatalf("%s %s answered %d with %q, which is not JSON", method, path, status, answer)
		}
	}

	return status, decoded
}

// answers waits until an inference request of the caller gets this status
// with this code in the answer. Changes reach a replica within seconds, so
// the answer before that is the old one.
func (gateway *gateway) answers(t *testing.T, bearer string, want int, wantCode string) {
	t.Helper()

	last := ""

	defer func() {
		if t.Failed() {
			t.Logf("the last answer was %s", last)
		}
	}()

	gateway.eventually(t, "the inference API answers "+http.StatusText(want)+" "+wantCode, func() bool {
		status, answer := gateway.send(t, http.MethodPost, gateway.address+"/v1/messages", bearer, inferenceBody, "")
		last = answer

		return status == want && strings.Contains(answer, wantCode)
	})
}

// What an identity provider sends by SCIM decides within seconds who gets
// in and which models they get, without a new token.
func TestAllFollowsTheDirectory(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	running := provisioned(t, "signIn")
	bearer := running.token(t, "eva")

	if status, _ := running.send(t, http.MethodGet, running.address+"/scim/v2/Users", "", "", ""); status != http.StatusUnauthorized {
		t.Fatalf("SCIM without a token answered %d", status)
	}

	// Signed in and in no group yet.
	running.answers(t, bearer, http.StatusForbidden, "model_not_allowed")

	status, user := running.scim(t, http.MethodPost, "Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"eva","externalId":"eva-nickname","active":true}`)
	if status != http.StatusCreated {
		t.Fatalf("create user = %d %v", status, user)
	}

	userID, _ := user["id"].(string)

	status, group := running.scim(t, http.MethodPost, "Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"engineers","externalId":"9f6c1b1e-0000-4000-8000-000000000001","members":[]}`)
	if status != http.StatusCreated {
		t.Fatalf("create group = %d %v", status, group)
	}

	groupID, _ := group["id"].(string)

	member := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Add","path":"members","value":[{"value":"` + userID + `"}]}]}`
	if status, answer := running.scim(t, http.MethodPatch, "Groups/"+groupID, member); status != http.StatusNoContent {
		t.Fatalf("add member = %d %v", status, answer)
	}

	running.answers(t, bearer, http.StatusOK, "")

	steps := []struct {
		name     string
		method   string
		path     string
		body     string
		wantSCIM int
		want     int
		wantCode string
	}{
		{name: "disabled", method: http.MethodPatch, path: "Users/" + userID, wantSCIM: http.StatusOK, want: http.StatusForbidden, wantCode: "account_deactivated",
			body: `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`},
		{name: "enabled again", method: http.MethodPatch, path: "Users/" + userID, wantSCIM: http.StatusOK, want: http.StatusOK,
			body: `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"True"}]}`},
		{name: "the group is renamed", method: http.MethodPatch, path: "Groups/" + groupID, wantSCIM: http.StatusNoContent, want: http.StatusForbidden, wantCode: "model_not_allowed",
			body: `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"displayName","value":"builders"}]}`},
		{name: "and gets its name back", method: http.MethodPatch, path: "Groups/" + groupID, wantSCIM: http.StatusNoContent, want: http.StatusOK,
			body: `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"displayName","value":"engineers"}]}`},
		{name: "removed from the group", method: http.MethodPatch, path: "Groups/" + groupID, wantSCIM: http.StatusNoContent, want: http.StatusForbidden, wantCode: "model_not_allowed",
			body: `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Remove","path":"members","value":[{"value":"` + userID + `"}]}]}`},
		{name: "deleted", method: http.MethodDelete, path: "Users/" + userID, wantSCIM: http.StatusNoContent, want: http.StatusForbidden, wantCode: "account_deactivated"},
	}

	for _, step := range steps {
		if status, answer := running.scim(t, step.method, step.path, step.body); status != step.wantSCIM {
			t.Fatalf("%s: SCIM answered %d %v, want %d", step.name, status, answer, step.wantSCIM)
		}

		t.Log(step.name)
		running.answers(t, bearer, step.want, step.wantCode)
	}
}

// With `create: provisioned`, a valid token alone is not enough.
func TestAllLetsInOnlyTheProvisioned(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	running := provisioned(t, "provisioned")
	stranger, robot := running.token(t, "eva"), running.token(t, "robot")

	running.answers(t, stranger, http.StatusForbidden, "account_not_provisioned")

	// A service account gets in, and then lacks the group like anyone.
	running.answers(t, robot, http.StatusForbidden, "model_not_allowed")

	if status, user := running.scim(t, http.MethodPost, "Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"EVA","active":true}`); status != http.StatusCreated {
		t.Fatalf("create user = %d %v", status, user)
	}

	running.answers(t, stranger, http.StatusForbidden, "model_not_allowed")
}

// The admin API shows who the identity provider sent, also before they
// sign in, which groups there are and which rules name them, and it refuses
// a disabled account with the code the inference API uses.
func TestAllShowsWhoWasProvisioned(t *testing.T) { //nolint:paralleltest // It starts a gateway on the shared test Valkey.
	running := startWith(t, func(content string) string {
		content = strings.Replace(content, `modelAccess: { default: [general] }`,
			`modelAccess: { default: [], restricted: [general], grants: [{ group: engineers, models: [general] }, { group: nobody-has-this, models: [general] }] }`, 1)
		content = strings.Replace(content, "auth:\n", "auth:\n  adminGroups: [admins]\n", 1)

		return content + "scim: { issuer: mock, tokens: [\"env://TEST_SCIM_TOKEN\"] }\n"
	})

	status, admin := running.send(t, http.MethodGet, running.mock+"/token?user=root&name=root&groups=admins", "", "", "")
	if status != http.StatusOK {
		t.Fatalf("the mock issuer answered %d: %s", status, admin)
	}

	bearer := running.token(t, "eva")

	create := func(resource, body string) string {
		t.Helper()

		status, made := running.scim(t, http.MethodPost, resource, body)
		if status != http.StatusCreated {
			t.Fatalf("create in %s = %d %v", resource, status, made)
		}

		identifier, _ := made["id"].(string)

		return identifier
	}

	eva := create("Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"eva","externalId":"object-eva","active":true}`)
	group := create("Groups", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:Group"],"displayName":"engineers","externalId":"9f6c1b1e-0000-4000-8000-000000000001",
		"members":[{"value":"`+eva+`"}]}`)

	grace := create("Users", `{"schemas":["urn:ietf:params:scim:schemas:core:2.0:User"],"userName":"grace","displayName":"Grace H.","externalId":"object-grace","active":true}`)

	// Eva sends her first request after everything the identity provider
	// sent, so nothing but the list itself can find out that she and the
	// provisioned user are one.
	running.answers(t, bearer, http.StatusOK, "")

	last := ""

	defer func() {
		if t.Failed() {
			t.Logf("the last answer was %s", last)
		}
	}()

	sees := func(what, path string, wants ...string) {
		t.Helper()

		running.eventually(t, what, func() bool {
			status, answer := running.get(t, path, admin)
			last = answer

			for _, want := range wants {
				if !strings.Contains(answer, want) {
					return false
				}
			}

			return status == http.StatusOK
		})
	}

	sees("both people are listed, each once", "/api/v1/users",
		`"id":"mock:eva","source":"both","active":true,"provisionedGroups":[{"id":"`+group+`","name":"engineers"}],"externalId":"object-eva","userName":"eva"`,
		`"id":"scim:`+grace+`","source":"scim","active":true,"provisionedGroups":[],"externalId":"object-grace","userName":"grace"`, `"name":"Grace H."`)

	if strings.Contains(last, `"id":"scim:`+eva) {
		t.Errorf("Eva is listed twice: %s", last)
	}

	// From her first appearance in the list on she is there once: the wait
	// is for the worker to store the request, not for the directory.
	running.eventually(t, "Eva's request is stored", func() bool {
		_, answer := running.get(t, "/api/v1/users?q=eva", admin)
		last = answer

		return strings.Contains(answer, `"id":"mock:eva"`)
	})

	sees("someone who never signed in can be read", "/api/v1/users/scim:"+grace, `"source":"scim"`)
	sees("the group says who uses it", "/api/v1/groups",
		`"id":"`+group+`","externalId":"9f6c1b1e-0000-4000-8000-000000000001","name":"engineers","source":"scim","members":1`, `"usedBy":["modelAccess.grants"]`)
	sees("the group lists its people", "/api/v1/groups/engineers", `"people":[{"id":"mock:eva","name":"eva@example.com","active":true}]`)
	sees("the rule for a group nobody has is a warning", "/api/v1/config", "modelAccess.grants: nobody has the group nobody-has-this.")

	if strings.Contains(last, "the group engineers") || strings.Contains(last, "the group admins") {
		t.Errorf("a group somebody has is a warning: %s", last)
	}

	disable := `{"schemas":["urn:ietf:params:scim:api:messages:2.0:PatchOp"],"Operations":[{"op":"Replace","path":"active","value":"False"}]}`
	if status, answer := running.scim(t, http.MethodPatch, "Users/"+eva, disable); status != http.StatusOK {
		t.Fatalf("disable = %d %v", status, answer)
	}

	running.eventually(t, "the admin API refuses the disabled account with its code", func() bool {
		status, answer := running.get(t, "/api/v1/me", bearer)
		last = answer

		return status == http.StatusForbidden && strings.Contains(answer, `"code":"account_deactivated"`)
	})

	sees("the list says that she is not active", "/api/v1/users/mock:eva", `"source":"both","active":false`)
}
