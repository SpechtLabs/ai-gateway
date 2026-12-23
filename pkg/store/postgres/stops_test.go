package postgres_test

import (
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres/postgrestest"
)

// TestStops stores MCP switches with their audit entries, replaces one,
// lifts one, and lets one end by itself.
func TestStops(t *testing.T) {
	database := postgrestest.New(t)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	entry := func(action, target string) v1alpha1.AuditEntry {
		return v1alpha1.AuditEntry{At: now, Actor: "entra:admin", Action: action, Target: target}
	}

	off := stop.Stop{Kind: stop.KindOff, At: now, By: "entra:admin", Reason: "incident"}
	server := stop.Stop{Kind: stop.KindServer, Subject: "wiki", At: now, By: "entra:admin", Reason: "first"}
	cut := stop.Stop{Kind: stop.KindCut, Subject: "entra:eva", Scope: "wiki", At: now, By: "entra:admin", Until: now.Add(stop.CutLifetime)}

	for _, item := range []stop.Stop{off, server, cut} {
		if setErr := database.SetStop(t.Context(), item, entry("set", item.Subject)); setErr != nil {
			t.Fatalf("SetStop(%+v) = %v", item, setErr)
		}
	}

	// The same switch again replaces the reason, and is one row.
	server.Reason = "se\x00cond"
	if setErr := database.SetStop(t.Context(), server, entry("set", "wiki")); setErr != nil {
		t.Fatalf("SetStop() again = %v", setErr)
	}

	server.Reason = "second"

	read := func(at time.Time) []stop.Stop {
		t.Helper()

		items, readErr := database.Stops(t.Context(), at)
		if readErr != nil {
			t.Fatalf("Stops() = %v", readErr)
		}

		return items
	}

	if got, want := read(now), []stop.Stop{cut, off, server}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Stops() =\n%+v\nwant\n%+v", got, want)
	}

	// The cut has ended: it is not read, and then not there.
	later := now.Add(time.Hour)
	if got, want := read(later), []stop.Stop{off, server}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Stops() later =\n%+v\nwant\n%+v", got, want)
	}

	if expireErr := database.ExpireStops(t.Context(), later); expireErr != nil {
		t.Fatalf("ExpireStops() = %v", expireErr)
	}

	if got := read(now); len(got) != 2 {
		t.Fatalf("after the expiry: %+v", got)
	}

	lifted, liftErr := database.LiftStop(t.Context(), stop.Stop{Kind: stop.KindOff}, entry("lift", "mcp"))
	if liftErr != nil || !lifted {
		t.Fatalf("LiftStop() = %t, %v", lifted, liftErr)
	}

	// What is not off is not lifted, and leaves no entry.
	lifted, liftErr = database.LiftStop(t.Context(), stop.Stop{Kind: stop.KindOff}, entry("lift", "mcp"))
	if liftErr != nil || lifted {
		t.Fatalf("LiftStop() again = %t, %v", lifted, liftErr)
	}

	if got, want := read(now), []stop.Stop{server}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Stops() at the end =\n%+v\nwant\n%+v", got, want)
	}

	log, logErr := database.Audit(t.Context(), "")
	if logErr != nil || len(log.Items) != 5 {
		t.Fatalf("Audit() = %d entries, %v; want 4 sets and 1 lift", len(log.Items), logErr)
	}
}

// TestConnectedAndSessions lists who has a sign-in at MCP servers and the
// sessions the calls show.
func TestConnectedAndSessions(t *testing.T) {
	database := postgrestest.New(t)
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.UTC)

	entries := []state.Vaulted{
		{Kind: state.KindGrant, User: "entra:eva", Server: "wiki", State: state.GrantConnected, ConnectedAt: now, UpdatedAt: now.Add(time.Minute), Version: 1, Sealed: "sealed-eva"},
		{Kind: state.KindGrant, User: "entra:ben", Server: "wiki", State: state.GrantLost, ConnectedAt: now, UpdatedAt: now, Version: 1, Sealed: "sealed-ben"},
		{Kind: state.KindGrant, User: "entra:eva", Server: "tracker", State: state.GrantConnected, ConnectedAt: now, UpdatedAt: now, Version: 1, Sealed: "sealed"},
		{Kind: state.KindGrant, User: "entra:sam", Server: "wiki", UpdatedAt: now, Version: 2, Deleted: true},
		{Kind: state.KindClient, Server: "wiki", ConnectedAt: now, UpdatedAt: now, Version: 1, Sealed: "client"},
	}
	if saveErr := database.SaveVault(t.Context(), entries); saveErr != nil {
		t.Fatalf("SaveVault() = %v", saveErr)
	}

	everyone, readErr := database.Connected(t.Context(), "")
	if readErr != nil {
		t.Fatalf("Connected() = %v", readErr)
	}

	want := []store.Connected{
		{User: "entra:eva", Server: "tracker", ConnectedAt: now, RenewedAt: now},
		{User: "entra:ben", Server: "wiki", Lost: true, ConnectedAt: now, RenewedAt: now},
		{User: "entra:eva", Server: "wiki", ConnectedAt: now, RenewedAt: now.Add(time.Minute)},
	}
	if !reflect.DeepEqual(everyone, want) {
		t.Fatalf("Connected() =\n%+v\nwant\n%+v", everyone, want)
	}

	if one, _ := database.Connected(t.Context(), "tracker"); !reflect.DeepEqual(one, want[:1]) {
		t.Fatalf("Connected(tracker) = %+v", one)
	}

	call := func(session, user, decision string, ago time.Duration) state.ToolCall {
		return state.ToolCall{
			ID: uuid.Must(uuid.NewV7()).String(), At: now.Add(-ago), User: user, Client: "claude-code", Session: session,
			Server: "wiki", Tool: "search", Decision: decision, Status: 200,
		}
	}

	calls := []state.ToolCall{
		call("s-1", "entra:eva", state.CallAllowed, 3*time.Hour),
		call("s-1", "entra:eva", state.CallDenied, 2*time.Hour),
		call("s-1", "entra:eva", state.CallAllowed, time.Hour),
		call("s-2", "entra:ben", state.CallAllowed, 10*time.Minute),
		call("s-old", "entra:ben", state.CallAllowed, 30*time.Hour),
		// A client of the newest revision has no session.
		call("", "entra:ben", state.CallAllowed, time.Minute),
	}
	if saveErr := database.SaveCalls(t.Context(), calls); saveErr != nil {
		t.Fatalf("SaveCalls() = %v", saveErr)
	}

	sessions, sessionsErr := database.CallSessions(t.Context(), now.Add(-24*time.Hour))
	if sessionsErr != nil {
		t.Fatalf("CallSessions() = %v", sessionsErr)
	}

	wantSessions := []store.CallSession{
		{Session: "s-2", User: "entra:ben", Server: "wiki", Client: "claude-code", First: now.Add(-10 * time.Minute), Last: now.Add(-10 * time.Minute), Calls: 1},
		{Session: "s-1", User: "entra:eva", Server: "wiki", Client: "claude-code", First: now.Add(-3 * time.Hour), Last: now.Add(-time.Hour), Calls: 3, Denied: 1},
	}
	if !reflect.DeepEqual(sessions, wantSessions) {
		t.Fatalf("CallSessions() =\n%+v\nwant\n%+v", sessions, wantSessions)
	}
}
