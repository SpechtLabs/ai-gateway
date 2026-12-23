package adminapi

import (
	"context"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
)

// heldTokens are sign-ins at MCP servers that can be removed.
type heldTokens struct {
	held    map[string][]string
	problem humane.Error
	removed []string
}

func (fake *heldTokens) Connections(_ context.Context, user string) ([]grant.Connection, humane.Error) {
	found := make([]grant.Connection, 0, len(fake.held[user]))
	for _, server := range fake.held[user] {
		found = append(found, grant.Connection{Server: server})
	}

	return found, nil
}

func (fake *heldTokens) Disconnect(_ context.Context, user, server string) (bool, humane.Error) {
	if fake.problem != nil {
		return false, fake.problem
	}

	fake.removed = append(fake.removed, user+" "+server)

	return server != "tracker", nil
}

// control is a world with the switches of MCP.
type control struct {
	*world

	stops  *storemocks.Stops
	shelf  *statemocks.Jobs
	tokens *heldTokens
}

func newControl() *control {
	built := &control{stops: &storemocks.Stops{}, shelf: &statemocks.Jobs{}, tokens: &heldTokens{held: map[string][]string{"entra:user-1": {"tracker", "wiki"}, "entra:ben": {"wiki"}}}}
	lever := stop.NewSwitch(built.stops, built.shelf, func() time.Time { return noon })
	servers := []stop.Server{{Key: "tracker", Title: "Tracker"}, {Key: "wiki", Title: "Wiki", Personal: true}}

	built.world = newWorld(WithToolControl(stop.NewControl(lever, built.tokens, servers)))
	built.stored.SignedIn = []store.Connected{
		{User: "entra:ben", Server: "wiki", ConnectedAt: noon, RenewedAt: noon},
		{User: "entra:user-1", UserName: "Eva", Server: "wiki", Lost: true, ConnectedAt: noon, RenewedAt: noon},
	}
	built.stored.ToolCalls = []state.ToolCall{
		{ID: "1", At: noon.Add(-time.Hour), User: "entra:user-1", Client: "cursor", Session: "s-1", Server: "wiki", Decision: state.CallAllowed},
		{ID: "2", At: noon.Add(-time.Minute), User: "entra:user-1", Client: "cursor", Session: "s-1", Server: "wiki", Decision: state.CallDenied},
		{ID: "3", At: noon.Add(-30 * time.Hour), User: "entra:ben", Session: "s-old", Server: "wiki", Decision: state.CallAllowed},
	}

	return built
}

// replicas returns what the replicas were told.
func (built *control) replicas(t *testing.T) stop.Stops {
	t.Helper()

	document, _ := built.shelf.Published(t.Context(), state.DocumentStops)

	stops, parseErr := stop.Parse(document.Content)
	if parseErr != nil {
		t.Fatalf("Parse() = %v", parseErr)
	}

	return stops
}

// TestToolControlAccess checks who may pull a switch, and what a request
// has to say.
func TestToolControlAccess(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, user, method, path, body string
		wantStatus                     int
		wantText                       string
	}{
		{name: "a viewer reads the switches", user: "viewer-1", method: "GET", path: "/api/v1/mcp/control", wantStatus: http.StatusOK, wantText: `"key":"wiki"`},
		{name: "a user doesn't", user: "user-1", method: "GET", path: "/api/v1/mcp/control", wantStatus: http.StatusForbidden},
		{name: "a user doesn't see who is connected", user: "user-1", method: "GET", path: "/api/v1/mcp/connections", wantStatus: http.StatusForbidden},
		{name: "a user doesn't see sessions", user: "user-1", method: "GET", path: "/api/v1/mcp/sessions", wantStatus: http.StatusForbidden},
		{name: "a viewer pulls nothing", user: "viewer-1", method: "PUT", path: "/api/v1/mcp/control/off", body: `{"reason":"x"}`, wantStatus: http.StatusForbidden},
		{name: "a viewer ends no session", user: "viewer-1", method: "POST", path: "/api/v1/mcp/sessions/endings", body: `{"session":"s-1"}`, wantStatus: http.StatusForbidden},
		{name: "a viewer cuts nobody off", user: "viewer-1", method: "POST", path: "/api/v1/mcp/disconnections", body: `{"user":"entra:ben"}`, wantStatus: http.StatusForbidden},
		{name: "off needs a reason", user: "admin-1", method: "PUT", path: "/api/v1/mcp/control/off", body: `{"reason":"  "}`, wantStatus: http.StatusBadRequest, wantText: "reason"},
		{name: "a server needs a reason too", user: "admin-1", method: "PUT", path: "/api/v1/mcp/servers/wiki/disabled", body: `{}`, wantStatus: http.StatusBadRequest, wantText: "reason"},
		{name: "a server that is none", user: "admin-1", method: "PUT", path: "/api/v1/mcp/servers/mail/disabled", body: `{"reason":"x"}`, wantStatus: http.StatusNotFound, wantText: "no MCP server of that name"},
		{name: "a person cut off from a server that is none", user: "admin-1", method: "POST", path: "/api/v1/mcp/disconnections", body: `{"user":"entra:ben","server":"mail"}`, wantStatus: http.StatusNotFound},
		{name: "nobody named", user: "admin-1", method: "POST", path: "/api/v1/mcp/disconnections", body: `{}`, wantStatus: http.StatusBadRequest, wantText: `\"user\" is missing`},
		{name: "no session named", user: "admin-1", method: "POST", path: "/api/v1/mcp/sessions/endings", body: `{}`, wantStatus: http.StatusBadRequest, wantText: `\"session\" is missing`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newControl()

			status, body := send(t, built.handler, tc.user, tc.method, tc.path, tc.body, csrf)
			if status != tc.wantStatus || !strings.Contains(body, tc.wantText) {
				t.Fatalf("status = %d, want %d with %q: %s", status, tc.wantStatus, tc.wantText, body)
			}

			if tc.wantStatus != http.StatusOK && len(built.replicas(t).Items) != 0 {
				t.Fatalf("a refused request switched something: %+v", built.replicas(t))
			}
		})
	}

	// A gateway without MCP servers has no switches.
	if status, body := send(t, newWorld().handler, "admin-1", "GET", "/api/v1/mcp/control", "", nil); status != http.StatusNotFound {
		t.Fatalf("without servers: status %d: %s", status, body)
	}
}

// TestToolsOffAndOn switches MCP and one server off and on again, and
// checks what the replicas and the audit log got.
func TestToolsOffAndOn(t *testing.T) {
	t.Parallel()

	built := newControl()

	var answer v1alpha1.ToolControl

	status, body := send(t, built.handler, "admin-1", "PUT", "/api/v1/mcp/control/off", `{"reason":" incident 42 "}`, csrf)
	if status != http.StatusOK {
		t.Fatalf("off: status %d: %s", status, body)
	}

	decodeInto(t, body, &answer)

	if answer.Off == nil || answer.Off.Reason != "incident 42" || answer.Off.By != "entra:admin-1" || !answer.Off.At.Equal(noon) {
		t.Fatalf("off = %+v", answer.Off)
	}

	wantServers := []v1alpha1.ControlledServer{
		{Key: "tracker", Title: "Tracker", SignIn: "shared"},
		{Key: "wiki", Title: "Wiki", SignIn: "personal", Connected: 2},
	}
	if !reflect.DeepEqual(answer.Servers, wantServers) {
		t.Fatalf("servers = %+v", answer.Servers)
	}

	if _, off := built.replicas(t).Find(stop.KindOff, "", ""); !off {
		t.Fatal("the replicas were not told")
	}

	status, body = send(t, built.handler, "admin-1", "PUT", "/api/v1/mcp/servers/wiki/disabled", `{"reason":"leak","disconnect":true}`, csrf)
	if status != http.StatusOK {
		t.Fatalf("disable: status %d: %s", status, body)
	}

	answer = v1alpha1.ToolControl{}
	decodeInto(t, body, &answer)

	if answer.Servers[1].Disabled == nil || answer.Servers[1].Disabled.Reason != "leak" || answer.Disconnected != 2 {
		t.Fatalf("disable = %+v", answer)
	}

	if want := []string{"entra:ben wiki", "entra:user-1 wiki"}; !reflect.DeepEqual(built.tokens.removed, want) {
		t.Fatalf("removed %v, want %v", built.tokens.removed, want)
	}

	for _, path := range []string{"/api/v1/mcp/control/off", "/api/v1/mcp/servers/wiki/disabled"} {
		if status, body = send(t, built.handler, "admin-1", "DELETE", path, "", csrf); status != http.StatusOK {
			t.Fatalf("DELETE %s: status %d: %s", path, status, body)
		}
	}

	if left := built.replicas(t); len(left.Items) != 0 {
		t.Fatalf("still stopped for the replicas: %+v", left)
	}

	recorded := built.stops.Recorded()
	actions := make([]string, 0, len(recorded))

	for _, entry := range recorded {
		actions = append(actions, entry.Action+" "+entry.Target+" by "+entry.Actor)
	}

	want := []string{"mcp.off mcp by entra:admin-1", "mcp.server.disable wiki by entra:admin-1", "mcp.on mcp by entra:admin-1", "mcp.server.enable wiki by entra:admin-1"}
	if !reflect.DeepEqual(actions, want) {
		t.Fatalf("audit log:\n%v\nwant\n%v", actions, want)
	}
}

// TestAHalfDoneSwitchSaysWhichHalf checks the two ways a switch fails.
func TestAHalfDoneSwitchSaysWhichHalf(t *testing.T) {
	t.Parallel()

	built := newControl()
	built.stops.Problem = away()

	status, body := send(t, built.handler, "admin-1", "POST", "/api/v1/mcp/sessions/endings", `{"session":"s-1"}`, csrf)
	if status != http.StatusServiceUnavailable || !strings.Contains(body, "in effect on every replica, but the database did not store it") {
		t.Fatalf("status %d: %s", status, body)
	}

	if _, ended := built.replicas(t).Find(stop.KindSession, "s-1", ""); !ended {
		t.Fatal("the replicas were not told")
	}
}

// TestDisconnectPerson cuts a person off: the sign-ins go, and what they
// have open is closed for ten minutes' worth of looks.
func TestDisconnectPerson(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, body  string
		wantRemoved []v1alpha1.RemovedConnection
		wantScope   string
	}{
		{name: "from everything", body: `{"user":"entra:user-1","reason":"left"}`, wantRemoved: []v1alpha1.RemovedConnection{{Server: "tracker"}, {Server: "wiki", Revoked: true}}},
		{name: "from one server", body: `{"user":"entra:user-1","server":"wiki"}`, wantRemoved: []v1alpha1.RemovedConnection{{Server: "wiki", Revoked: true}}, wantScope: "wiki"},
		// A server with a shared credential has no sign-in to remove, and
		// what is open there is closed all the same.
		{name: "somebody without sign-ins", body: `{"user":"entra:sam","server":"tracker"}`, wantRemoved: []v1alpha1.RemovedConnection{}, wantScope: "tracker"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newControl()

			status, body := send(t, built.handler, "admin-1", "POST", "/api/v1/mcp/disconnections", tc.body, csrf)
			if status != http.StatusOK {
				t.Fatalf("status %d: %s", status, body)
			}

			var answer v1alpha1.ToolDisconnection

			decodeInto(t, body, &answer)

			if !reflect.DeepEqual(answer.Removed, tc.wantRemoved) {
				t.Fatalf("removed %+v, want %+v", answer.Removed, tc.wantRemoved)
			}

			told := built.replicas(t).Items
			if len(told) != 1 || told[0].Kind != stop.KindCut || told[0].Scope != tc.wantScope || !told[0].Until.Equal(noon.Add(stop.CutLifetime)) {
				t.Fatalf("the replicas got %+v", told)
			}

			if entries := built.stops.Recorded(); len(entries) != 1 || entries[0].Action != ActionDisconnect || entries[0].Target != told[0].Subject {
				t.Fatalf("audit log: %+v", entries)
			}
		})
	}

	// A sign-in that can't be removed: nothing is said to be done.
	built := newControl()
	built.tokens.problem = away()

	if status, body := send(t, built.handler, "admin-1", "POST", "/api/v1/mcp/disconnections", `{"user":"entra:user-1"}`, csrf); status == http.StatusOK || !strings.Contains(body, "Not every sign-in") {
		t.Fatalf("status %d: %s", status, body)
	}
}

// TestToolSessions lists the sessions of the last day and ends one.
func TestToolSessions(t *testing.T) {
	t.Parallel()

	built := newControl()

	list := func() []v1alpha1.ToolSession {
		t.Helper()

		status, body := send(t, built.handler, "viewer-1", "GET", "/api/v1/mcp/sessions", "", nil)
		if status != http.StatusOK {
			t.Fatalf("status %d: %s", status, body)
		}

		var sessions v1alpha1.ToolSessionList

		decodeInto(t, body, &sessions)

		return sessions.Items
	}

	want := []v1alpha1.ToolSession{{Session: "s-1", User: "entra:user-1", Server: "wiki", Client: "cursor", First: noon.Add(-time.Hour), Last: noon.Add(-time.Minute), Calls: 2, Denied: 1}}
	if got := list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("sessions =\n%+v\nwant\n%+v", got, want)
	}

	status, body := send(t, built.handler, "admin-1", "POST", "/api/v1/mcp/sessions/endings", `{"session":"s-1","reason":"stuck"}`, csrf)
	if status != http.StatusOK {
		t.Fatalf("ending: status %d: %s", status, body)
	}

	got := list()
	if len(got) != 1 || got[0].Ended == nil || got[0].Ended.Reason != "stuck" || got[0].Ended.By != "entra:admin-1" {
		t.Fatalf("after the ending: %+v", got)
	}

	told := built.replicas(t).Items
	if len(told) != 1 || told[0].Subject != "s-1" || !told[0].Until.Equal(noon.Add(24*time.Hour)) {
		t.Fatalf("the replicas got %+v", told)
	}

	// The entry names the person whose session it was.
	entries := built.stops.Recorded()
	if len(entries) != 1 || entries[0].Target != "entra:user-1" || entries[0].Details["session"] != "s-1" || entries[0].Details["server"] != "wiki" {
		t.Fatalf("audit log: %+v", entries)
	}
}

// TestABlockTakesTheSignInsAway checks that blocking somebody removes what
// they have at MCP servers.
func TestABlockTakesTheSignInsAway(t *testing.T) {
	t.Parallel()

	built := newControl()

	if status, body := send(t, built.handler, "admin-1", "POST", "/api/v1/users/entra:user-1/block", `{"reason":"left"}`, csrf); status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}

	if want := []string{"entra:user-1 tracker", "entra:user-1 wiki"}; !reflect.DeepEqual(built.tokens.removed, want) {
		t.Fatalf("removed %v, want %v", built.tokens.removed, want)
	}
}

func TestToolConnections(t *testing.T) {
	t.Parallel()

	built := newControl()

	status, body := send(t, built.handler, "viewer-1", "GET", "/api/v1/mcp/connections?server=wiki", "", nil)
	if status != http.StatusOK {
		t.Fatalf("status %d: %s", status, body)
	}

	var list v1alpha1.PersonConnectionList

	decodeInto(t, body, &list)

	want := []v1alpha1.PersonConnection{
		{User: "entra:ben", Server: "wiki", ConnectedAt: noon, RenewedAt: noon},
		{User: "entra:user-1", UserName: "Eva", Server: "wiki", Lost: true, ConnectedAt: noon, RenewedAt: noon},
	}
	if !reflect.DeepEqual(list.Items, want) || list.Truncated {
		t.Fatalf("connections = %+v", list)
	}
}

// TestPeopleSeeWhatIsOff checks that the list of servers says which ones
// an administrator switched off and why, and names the administrator only
// to those who may look at the switches.
func TestPeopleSeeWhatIsOff(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, caller string
		stops        []stop.Stop
		problem      humane.Error
		want         map[string]*v1alpha1.ToolStop
	}{
		{name: "nothing is off", caller: "user-1", want: map[string]*v1alpha1.ToolStop{"docs": nil, "github": nil}},
		{
			name: "one server, for a user", caller: "user-1", stops: []stop.Stop{{Kind: stop.KindServer, Subject: "github", At: noon, By: "entra:admin-1", Reason: "leak"}},
			want: map[string]*v1alpha1.ToolStop{"docs": nil, "github": {At: noon, Reason: "leak"}},
		},
		{
			name: "one server, for a viewer", caller: "viewer-1", stops: []stop.Stop{{Kind: stop.KindServer, Subject: "github", At: noon, By: "entra:admin-1", Reason: "leak"}},
			want: map[string]*v1alpha1.ToolStop{"docs": nil, "github": {At: noon, By: "entra:admin-1", Reason: "leak"}},
		},
		{
			name: "everything, which says more than one server", caller: "user-1",
			stops: []stop.Stop{{Kind: stop.KindOff, At: noon, Reason: "incident"}, {Kind: stop.KindServer, Subject: "github", At: noon, Reason: "leak"}},
			want:  map[string]*v1alpha1.ToolStop{"docs": {At: noon, Reason: "incident"}, "github": {At: noon, Reason: "incident"}},
		},
		{name: "the switches can't be read", caller: "user-1", problem: away(), want: map[string]*v1alpha1.ToolStop{"docs": nil, "github": nil}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			stored := &storemocks.Stops{}
			for _, item := range tc.stops {
				if setErr := stored.SetStop(t.Context(), item, v1alpha1.AuditEntry{}); setErr != nil {
					t.Fatalf("SetStop() = %v", setErr)
				}
			}

			stored.Problem = tc.problem

			lever := stop.NewSwitch(stored, &statemocks.Jobs{}, func() time.Time { return noon })
			test := newWorld(WithToolServers(&fakeTools{}), WithToolControl(stop.NewControl(lever, nil, nil)))

			status, body := send(t, test.handler, tc.caller, http.MethodGet, "/api/v1/mcp/servers", "", nil)
			if status != http.StatusOK {
				t.Fatalf("status %d: %s", status, body)
			}

			var list v1alpha1.ToolServerList

			decodeInto(t, body, &list)

			got := map[string]*v1alpha1.ToolStop{}
			for _, server := range list.Items {
				got[server.Key] = server.Off
			}

			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("off = %+v, want %+v", got, tc.want)
			}
		})
	}
}
