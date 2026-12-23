package portal_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/portal"
)

// only lets a person use the servers named for them.
type only map[string][]string

func (allowed only) Allows(principal identity.Principal, server string) bool {
	return slices.Contains(allowed[principal.ID], server)
}

// keeper has fixed sign-ins and records what was removed.
type keeper struct {
	held    map[string][]grant.Connection
	removed []string
}

func (kept *keeper) Connections(_ context.Context, user string) ([]grant.Connection, humane.Error) {
	return kept.held[user], nil
}

func (kept *keeper) Disconnect(_ context.Context, user, server string) (bool, humane.Error) {
	kept.removed = append(kept.removed, user+" "+server)

	return true, nil
}

// starter records who started a sign-in.
type starter struct{ started []string }

func (flow *starter) Begin(_ context.Context, user, server string) (string, humane.Error) {
	flow.started = append(flow.started, user+" "+server)

	return "https://issuer.example/authorize", nil
}

var (
	at      = time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)
	servers = []portal.Server{
		{Key: "docs", Title: "Docs"},
		{Key: "github", Title: "GitHub", Personal: true},
		{Key: "linear", Personal: true},
		{Key: "payroll", Personal: true},
	}
	access = only{"eva": {"docs", "github", "linear"}, "ben": {"docs"}}
)

func newPortal() (*portal.Portal, *keeper, *starter) {
	kept := &keeper{held: map[string][]grant.Connection{"eva": {
		{Server: "github", Scopes: []string{"repo"}, ConnectedAt: at, RenewedAt: at.Add(time.Hour)},
		{Server: "linear", Lost: true, Scopes: []string{"read"}, ConnectedAt: at},
		// A sign-in from before the server was taken away from her.
		{Server: "payroll", ConnectedAt: at},
	}}}
	flow := &starter{}

	return portal.New(servers, access, "https://gw.example/", portal.WithKeeper(kept), portal.WithStarter(flow)), kept, flow
}

func TestServers(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		user string
		want map[string]portal.Status
	}{
		{name: "what a person may use, with where they stand", user: "eva", want: map[string]portal.Status{
			"docs": portal.Ready, "github": portal.Connected, "linear": portal.Expired,
		}},
		{name: "nothing of the servers a person may not use", user: "ben", want: map[string]portal.Status{"docs": portal.Ready}},
		{name: "nothing for a stranger", user: "mallory", want: map[string]portal.Status{}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			people, _, _ := newPortal()

			entries, readErr := people.Servers(t.Context(), identity.Principal{ID: tc.user})
			if readErr != nil {
				t.Fatal(readErr)
			}

			if len(entries) != len(tc.want) {
				t.Fatalf("%d servers, want %d: %+v", len(entries), len(tc.want), entries)
			}

			for _, entry := range entries {
				if entry.Status != tc.want[entry.Key] {
					t.Errorf("%s is %q, want %q", entry.Key, entry.Status, tc.want[entry.Key])
				}

				if entry.URL != "https://gw.example/mcp/"+entry.Key {
					t.Errorf("%s is at %q", entry.Key, entry.URL)
				}

				if (entry.Status == portal.Connected) != (len(entry.Scopes) > 0) {
					t.Errorf("%s shows the scopes %v while %s", entry.Key, entry.Scopes, entry.Status)
				}
			}
		})
	}
}

func TestConnectAndDisconnect(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		user        string
		server      string
		wantUnknown bool
		wantNothing bool
	}{
		{name: "a server the person signs in to", user: "eva", server: "github"},
		{name: "a server that needs no sign-in", user: "eva", server: "docs", wantNothing: true},
		{name: "a server that does not exist", user: "eva", server: "jira", wantUnknown: true},
		// Nobody learns that the server exists.
		{name: "a server the person may not use", user: "ben", server: "github", wantUnknown: true},
		{name: "a server that was taken away, sign-in or not", user: "eva", server: "payroll", wantUnknown: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			people, kept, flow := newPortal()
			who := identity.Principal{ID: tc.user}

			_, connectErr := people.Connect(t.Context(), who, tc.server)
			_, disconnectErr := people.Disconnect(t.Context(), who, tc.server)

			for _, problem := range []humane.Error{connectErr, disconnectErr} {
				_, unknown := errors.AsType[*portal.UnknownError](problem)
				_, nothing := errors.AsType[*portal.NothingToDoError](problem)

				if unknown != tc.wantUnknown || nothing != tc.wantNothing {
					t.Fatalf("got %v", problem)
				}
			}

			did := !tc.wantUnknown && !tc.wantNothing
			if (len(flow.started) == 1) != did || (len(kept.removed) == 1) != did {
				t.Errorf("started %v, removed %v", flow.started, kept.removed)
			}
		})
	}
}
