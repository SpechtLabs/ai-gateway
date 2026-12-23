package adminapi

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/portal"
)

// fakeTools is a portal with two servers.
type fakeTools struct {
	asked   []string
	revokes bool
}

func (tools *fakeTools) Servers(_ context.Context, principal identity.Principal) ([]portal.Entry, humane.Error) {
	tools.asked = append(tools.asked, principal.ID)

	return []portal.Entry{
		{Key: "docs", URL: "https://gw.example/mcp/docs", Status: portal.Ready},
		{
			Key: "github", Title: "GitHub", Description: "Issues and pull requests.", Personal: true,
			URL: "https://gw.example/mcp/github", Status: portal.Connected, Scopes: []string{"repo"}, ConnectedAt: noon.Add(-time.Hour),
		},
	}, nil
}

func (tools *fakeTools) Connect(_ context.Context, _ identity.Principal, key string) (string, humane.Error) {
	switch key {
	case "github":
		return "https://issuer.example/authorize?state=once", nil
	case "docs":
		return "", &portal.NothingToDoError{Server: key}
	}

	return "", &portal.UnknownError{Server: key}
}

func (tools *fakeTools) Disconnect(_ context.Context, _ identity.Principal, key string) (bool, humane.Error) {
	if key != "github" {
		return false, &portal.UnknownError{Server: key}
	}

	return tools.revokes, nil
}

func TestToolServers(t *testing.T) {
	t.Parallel()

	csrf := func(header http.Header) { header.Set(session.CSRFHeader, "1") }

	cases := []struct {
		name       string
		without    bool
		method     string
		path       string
		wantStatus int
		want       []string
	}{
		{name: "lists what the person may use", method: "GET", path: "/api/v1/mcp/servers", wantStatus: 200, want: []string{
			`"key":"docs","title":"docs","url":"https://gw.example/mcp/docs","signIn":"none","status":"ready"`,
			`"title":"GitHub"`, `"signIn":"personal","status":"connected","scopes":["repo"],"connectedAt":"`,
		}},
		{name: "an empty list without MCP servers", without: true, method: "GET", path: "/api/v1/mcp/servers", wantStatus: 200, want: []string{`{"items":[]}`}},
		{name: "starts a sign-in", method: "POST", path: "/api/v1/mcp/servers/github/connection", wantStatus: 200, want: []string{
			`"url":"https://issuer.example/authorize?state=once"`, `"expiresAt":"2026-`,
		}},
		{name: "nothing to sign in to", method: "POST", path: "/api/v1/mcp/servers/docs/connection", wantStatus: 409, want: []string{"needs no sign-in"}},
		{name: "a server nobody knows", method: "POST", path: "/api/v1/mcp/servers/jira/connection", wantStatus: 404, want: []string{"aigw mcp list"}},
		{name: "no servers at all", without: true, method: "DELETE", path: "/api/v1/mcp/servers/github/connection", wantStatus: 404},
		{name: "says that the server was not told", method: "DELETE", path: "/api/v1/mcp/servers/github/connection", wantStatus: 200, want: []string{`{"removed":true,"revoked":false}`}},
		{name: "a disconnect of a server nobody knows", method: "DELETE", path: "/api/v1/mcp/servers/jira/connection", wantStatus: 404},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			tools := &fakeTools{}
			options := []Option{WithToolServers(tools)}

			if tc.without {
				options = nil
			}

			test := newWorld(options...)

			status, body := send(t, test.handler, "user-1", tc.method, tc.path, "", csrf)
			if status != tc.wantStatus {
				t.Fatalf("status = %d, want %d: %s", status, tc.wantStatus, body)
			}

			// A sign-in that was removed is in the audit log, and nothing else is.
			recorded, removed := test.stored.Recorded(), strings.Contains(body, `"removed":true`)
			if removed != (len(recorded) == 1) || removed && (recorded[0].Action != ActionToolDisconnect || recorded[0].Target != "github" || recorded[0].Actor != "entra:user-1") {
				t.Errorf("the audit log has %+v", recorded)
			}

			for _, part := range tc.want {
				if !strings.Contains(body, part) {
					t.Errorf("the answer lacks %s:\n%s", part, body)
				}
			}

			// Nobody asks for another person's servers: there is no way to name one.
			for _, asked := range tools.asked {
				if asked != "entra:user-1" {
					t.Errorf("asked for %q", asked)
				}
			}
		})
	}
}
