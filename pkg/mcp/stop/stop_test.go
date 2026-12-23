package stop_test

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/stop"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
)

var noon = time.Date(2026, 12, 23, 12, 0, 0, 0, time.UTC)

func TestBoard(t *testing.T) {
	t.Parallel()

	stops := stop.Stops{Items: []stop.Stop{
		{Kind: stop.KindServer, Subject: "wiki", At: noon, Reason: "leak"},
		{Kind: stop.KindSession, Subject: "s-1", At: noon, Until: noon.Add(time.Hour)},
		{Kind: stop.KindSession, Subject: "s-old", At: noon.Add(-48 * time.Hour), Until: noon.Add(-24 * time.Hour)},
		{Kind: stop.KindCut, Subject: "eva", Scope: "tracker", At: noon, Until: noon.Add(stop.CutLifetime)},
		{Kind: stop.KindCut, Subject: "ben", At: noon, Until: noon.Add(stop.CutLifetime)},
	}}

	cases := []struct {
		name string
		now  time.Time
		ask  func(board *stop.Board) bool
		want bool
	}{
		{name: "nothing is off by itself", ask: func(board *stop.Board) bool { _, off := board.Off(); return off }},
		{name: "a server that is off", ask: func(board *stop.Board) bool { _, off := board.Disabled("wiki"); return off }, want: true},
		{name: "another server", ask: func(board *stop.Board) bool { _, off := board.Disabled("tracker"); return off }},
		{name: "an ended session", ask: func(board *stop.Board) bool { return board.Ended("s-1") }, want: true},
		{name: "an ending that is over", ask: func(board *stop.Board) bool { return board.Ended("s-old") }},
		{name: "a request without a session", ask: func(board *stop.Board) bool { return board.Ended("") }},
		{name: "an ending ends on the replica too", now: noon.Add(2 * time.Hour), ask: func(board *stop.Board) bool { return board.Ended("s-1") }},
		{name: "opened before the cut", ask: func(board *stop.Board) bool { return board.Cut("eva", "tracker", noon.Add(-time.Minute)) }, want: true},
		{name: "opened after the cut", ask: func(board *stop.Board) bool { return board.Cut("eva", "tracker", noon.Add(time.Minute)) }},
		{name: "opened a moment after, on a clock that may be ahead", ask: func(board *stop.Board) bool { return board.Cut("eva", "tracker", noon.Add(2*time.Second)) }, want: true},
		{name: "a cut at one server leaves the others", ask: func(board *stop.Board) bool { return board.Cut("eva", "wiki", noon.Add(-time.Minute)) }},
		{name: "a cut from everything", ask: func(board *stop.Board) bool { return board.Cut("ben", "wiki", noon.Add(-time.Minute)) }, want: true},
		{name: "somebody else", ask: func(board *stop.Board) bool { return board.Cut("sam", "wiki", noon.Add(-time.Minute)) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			now := tc.now
			if now.IsZero() {
				now = noon.Add(time.Minute)
			}

			board := stop.NewBoard(func() time.Time { return now })
			if loadErr := board.Load(stops.Encode()); loadErr != nil {
				t.Fatalf("Load() = %v", loadErr)
			}

			if got := tc.ask(board); got != tc.want {
				t.Fatalf("got %t, want %t", got, tc.want)
			}
		})
	}
}

func TestBoardKeepsWhatItHasWhenTheDocumentIsBroken(t *testing.T) {
	t.Parallel()

	board := stop.NewBoard(func() time.Time { return noon })

	if loadErr := board.Load(stop.Stops{Items: []stop.Stop{{Kind: stop.KindOff, At: noon, Reason: "incident"}}}.Encode()); loadErr != nil {
		t.Fatalf("Load() = %v", loadErr)
	}

	if loadErr := board.Load([]byte(`{"items":`)); loadErr == nil {
		t.Fatal("a broken document was loaded")
	}

	if off, isOff := board.Off(); !isOff || off.Reason != "incident" {
		t.Fatalf("Off() = %+v, %t; the switch was lost", off, isOff)
	}

	// An empty document is one: nothing is off.
	if loadErr := board.Load(nil); loadErr != nil {
		t.Fatalf("Load(nil) = %v", loadErr)
	}

	if _, isOff := board.Off(); isOff {
		t.Fatal("still off after an empty document")
	}
}

// shelf is a place for documents that can be away.
type shelf struct {
	statemocks.Jobs

	problem humane.Error
}

func (kept *shelf) Publish(ctx context.Context, document state.Document) humane.Error {
	if kept.problem != nil {
		return kept.problem
	}

	return kept.Jobs.Publish(ctx, document)
}

func published(t *testing.T, kept *shelf) stop.Stops {
	t.Helper()

	document, _ := kept.Published(t.Context(), state.DocumentStops)

	stops, parseErr := stop.Parse(document.Content)
	if parseErr != nil {
		t.Fatalf("Parse() = %v", parseErr)
	}

	return stops
}

func TestSwitch(t *testing.T) {
	t.Parallel()

	away := humane.New("Away.", "Wait.")
	server := stop.Stop{Kind: stop.KindServer, Subject: "wiki", At: noon, By: "admin", Reason: "leak"}
	entry := v1alpha1.AuditEntry{Action: "mcp.server.disable", Target: "wiki"}

	t.Run("a switch reaches the replicas and the database", func(t *testing.T) {
		t.Parallel()

		stored, kept := &storemocks.Stops{}, &shelf{}
		lever := stop.NewSwitch(stored, kept, func() time.Time { return noon })

		if setErr := lever.Set(t.Context(), server, entry); setErr != nil {
			t.Fatalf("Set() = %v", setErr)
		}

		if setErr := lever.Set(t.Context(), stop.Stop{Kind: stop.KindOff, At: noon}, v1alpha1.AuditEntry{Action: "mcp.off"}); setErr != nil {
			t.Fatalf("Set() = %v", setErr)
		}

		if got := published(t, kept); len(got.Items) != 2 {
			t.Fatalf("published %+v, want both switches", got)
		}

		current, _ := lever.Current(t.Context())
		if !reflect.DeepEqual(current.Sorted(), published(t, kept).Sorted()) {
			t.Fatalf("the database has %+v, the replicas %+v", current, published(t, kept))
		}

		wasOff, liftErr := lever.Lift(t.Context(), stop.Stop{Kind: stop.KindServer, Subject: "wiki"}, v1alpha1.AuditEntry{Action: "mcp.server.enable"})
		if liftErr != nil || !wasOff {
			t.Fatalf("Lift() = %t, %v", wasOff, liftErr)
		}

		if _, still := published(t, kept).Find(stop.KindServer, "wiki", ""); still {
			t.Fatal("the server is still off for the replicas")
		}

		// Lifting what is not off changes nothing, and writes no entry.
		wasOff, liftErr = lever.Lift(t.Context(), stop.Stop{Kind: stop.KindServer, Subject: "wiki"}, v1alpha1.AuditEntry{Action: "mcp.server.enable"})
		if liftErr != nil || wasOff {
			t.Fatalf("Lift() again = %t, %v", wasOff, liftErr)
		}

		if entries := stored.Recorded(); len(entries) != 3 {
			t.Fatalf("%d audit entries, want 3: %+v", len(entries), entries)
		}
	})

	t.Run("Redis away: nothing is switched and nothing is written down", func(t *testing.T) {
		t.Parallel()

		stored, kept := &storemocks.Stops{}, &shelf{problem: away}
		lever := stop.NewSwitch(stored, kept, func() time.Time { return noon })

		setErr := lever.Set(t.Context(), server, entry)
		if setErr == nil {
			t.Fatal("Set() = nil")
		}

		if _, notStored := errors.AsType[*stop.NotStoredError](setErr); notStored {
			t.Fatalf("Set() = %v, which says it is in effect", setErr)
		}

		if entries := stored.Recorded(); len(entries) != 0 {
			t.Fatalf("an audit entry for a switch that did nothing: %+v", entries)
		}
	})

	t.Run("Postgres away: it is in effect, and the error says which half failed", func(t *testing.T) {
		t.Parallel()

		stored, kept := &storemocks.Stops{Problem: away}, &shelf{}
		lever := stop.NewSwitch(stored, kept, func() time.Time { return noon })

		setErr := lever.Set(t.Context(), server, entry)
		if _, notStored := errors.AsType[*stop.NotStoredError](setErr); !notStored {
			t.Fatalf("Set() = %v, want a NotStoredError", setErr)
		}

		if _, off := published(t, kept).Find(stop.KindServer, "wiki", ""); !off {
			t.Fatal("the replicas were not told")
		}
	})

	t.Run("what ended by itself leaves the document with the next switch", func(t *testing.T) {
		t.Parallel()

		now := noon
		stored, kept := &storemocks.Stops{}, &shelf{}
		lever := stop.NewSwitch(stored, kept, func() time.Time { return now })

		cut := stop.Stop{Kind: stop.KindCut, Subject: "eva", At: noon, Until: noon.Add(stop.CutLifetime)}
		if setErr := lever.Set(t.Context(), cut, v1alpha1.AuditEntry{}); setErr != nil {
			t.Fatalf("Set() = %v", setErr)
		}

		now = noon.Add(time.Hour)

		if setErr := lever.Set(t.Context(), server, entry); setErr != nil {
			t.Fatalf("Set() = %v", setErr)
		}

		if got := published(t, kept); len(got.Items) != 1 || got.Items[0].Kind != stop.KindServer {
			t.Fatalf("published %+v, want the server alone", got)
		}
	})
}

// tokens are sign-ins that can be removed.
type tokens struct {
	held    map[string][]string
	silent  map[string]bool
	problem map[string]humane.Error
}

func (fake *tokens) Connections(_ context.Context, user string) ([]grant.Connection, humane.Error) {
	found := make([]grant.Connection, 0, len(fake.held[user]))
	for _, server := range fake.held[user] {
		found = append(found, grant.Connection{Server: server})
	}

	return found, nil
}

func (fake *tokens) Disconnect(_ context.Context, user, server string) (bool, humane.Error) {
	if problem := fake.problem[server]; problem != nil {
		return false, problem
	}

	kept := []string{}

	for _, held := range fake.held[user] {
		if held != server {
			kept = append(kept, held)
		}
	}

	fake.held[user] = kept

	return !fake.silent[server], nil
}

func TestControlDisconnect(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name, server string
		problem      map[string]humane.Error
		want         []stop.Removed
		wantLeft     []string
		wantErr      bool
	}{
		{name: "one server", server: "wiki", want: []stop.Removed{{Server: "wiki", Revoked: true}}, wantLeft: []string{"notes", "tracker"}},
		{name: "everything, and one server that stays silent", want: []stop.Removed{{Server: "notes", Revoked: false}, {Server: "tracker", Revoked: true}, {Server: "wiki", Revoked: true}}, wantLeft: []string{}},
		{name: "a server the person has no sign-in at", server: "mail", want: []stop.Removed{}, wantLeft: []string{"notes", "tracker", "wiki"}},
		{
			name: "one that fails ends the work and keeps what was done", problem: map[string]humane.Error{"tracker": humane.New("Away.", "Wait.")},
			want: []stop.Removed{{Server: "notes", Revoked: false}}, wantLeft: []string{"tracker", "wiki"}, wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &tokens{held: map[string][]string{"eva": {"notes", "tracker", "wiki"}}, silent: map[string]bool{"notes": true}, problem: tc.problem}
			control := stop.NewControl(nil, fake, []stop.Server{{Key: "wiki"}})

			removed, removeErr := control.Disconnect(t.Context(), "eva", tc.server)
			if (removeErr != nil) != tc.wantErr || !reflect.DeepEqual(removed, tc.want) {
				t.Fatalf("Disconnect() = %+v, %v; want %+v", removed, removeErr, tc.want)
			}

			if !reflect.DeepEqual(fake.held["eva"], tc.wantLeft) {
				t.Fatalf("left %v, want %v", fake.held["eva"], tc.wantLeft)
			}
		})
	}

	// Without servers people sign in to, there is nothing to remove.
	if removed, removeErr := stop.NewControl(nil, nil, nil).Disconnect(t.Context(), "eva", ""); removeErr != nil || len(removed) != 0 {
		t.Fatalf("Disconnect() without tokens = %+v, %v", removed, removeErr)
	}
}

// BenchmarkBoard is what every MCP request asks before it is passed on.
func BenchmarkBoard(b *testing.B) {
	items := make([]stop.Stop, 0, 201)
	items = append(items, stop.Stop{Kind: stop.KindServer, Subject: "wiki", At: noon})
	for index := range 200 {
		items = append(items, stop.Stop{Kind: stop.KindSession, Subject: "s-" + string(rune('a'+index%26)) + string(rune('a'+index/26)), At: noon, Until: noon.Add(time.Hour)})
	}

	board := stop.NewBoard(time.Now)
	if loadErr := board.Load(stop.Stops{Items: items}.Encode()); loadErr != nil {
		b.Fatalf("Load() = %v", loadErr)
	}

	b.ReportAllocs()

	for b.Loop() {
		_, off := board.Off()
		_, disabled := board.Disabled("tracker")

		if off || disabled || board.Ended("s-zz") {
			b.Fatal("stopped")
		}
	}
}
