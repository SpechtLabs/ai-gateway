// Package stop holds what administrators switched off about MCP: all of
// it, one server, one session of a client, or what one person had open.
//
// The switches are one small document that every replica loads again
// every two seconds. A replica needs no database for them, and a switch
// takes effect on all replicas within that time.
package stop

import (
	"cmp"
	"encoding/json"
	"slices"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Kind is what a stop is about.
type Kind string

// The kinds of stops.
const (
	// KindOff refuses every MCP request. Its subject is empty.
	KindOff Kind = "off"

	// KindServer refuses every request to one server. Its subject is the
	// key of the server.
	KindServer Kind = "server"

	// KindSession ends one session of a client of an older revision. Its
	// subject is the session ID.
	KindSession Kind = "session"

	// KindCut closes what a person has open right now, at one server or at
	// all of them. Its subject is the person, its scope the server or
	// empty. It refuses nothing afterwards: the person's token is deleted
	// separately, and a block keeps a person out for good.
	KindCut Kind = "cut"
)

// CutLifetime is how long a cut stays in the document. It has to outlast
// the time a replica needs to see it, and nothing more.
const CutLifetime = 10 * time.Minute

// clockSlack is how far the clock of the replica that opened a request may
// be ahead of the one that cut it. Within it a request counts as opened
// before the cut, and is closed once.
const clockSlack = 5 * time.Second

// Stop is one switch.
type Stop struct {
	// Kind, Subject and Scope say what is stopped.
	Kind    Kind   `json:"kind"`
	Subject string `json:"subject,omitempty"`
	Scope   string `json:"scope,omitempty"`

	// At is when it was switched, By the ID of who did it, and Reason
	// what they wrote.
	At     time.Time `json:"at"`
	By     string    `json:"by,omitempty"`
	Reason string    `json:"reason,omitempty"`

	// ByName is the name of who did it, where the database knows one. It
	// is for the people who look at the switches, and not published.
	ByName string `json:"-"`

	// Until is when it ends by itself. The zero time is never.
	Until time.Time `json:"until,omitzero"`
}

// same reports whether two stops are about the same thing.
func (stop Stop) same(other Stop) bool {
	return stop.Kind == other.Kind && stop.Subject == other.Subject && stop.Scope == other.Scope
}

// Stops are the switches that are on.
type Stops struct {
	// Items are sorted by kind, subject and scope.
	Items []Stop `json:"items"`
}

// Parse reads the document. An empty one has no stops.
func Parse(content []byte) (Stops, humane.Error) {
	var stops Stops

	if len(content) == 0 {
		return stops, nil
	}

	if decodeErr := json.Unmarshal(content, &stops); decodeErr != nil {
		return Stops{}, humane.Wrap(decodeErr, "The document with the MCP switches can't be read.", "Publish it again by switching something in the dashboard.")
	}

	return stops, nil
}

// Sorted returns the stops by kind, subject and scope.
func (stops Stops) Sorted() Stops {
	sorted := Stops{Items: slices.Clone(stops.Items)}
	if sorted.Items == nil {
		sorted.Items = []Stop{}
	}

	slices.SortFunc(sorted.Items, func(left, right Stop) int {
		return cmp.Or(cmp.Compare(left.Kind, right.Kind), cmp.Compare(left.Subject, right.Subject), cmp.Compare(left.Scope, right.Scope))
	})

	return sorted
}

// Encode writes the document. The same stops give the same bytes.
func (stops Stops) Encode() []byte {
	// A struct of strings and times always encodes.
	content, _ := json.Marshal(stops.Sorted())

	return content
}

// With returns the stops with one more, in place of one about the same
// thing.
func (stops Stops) With(added Stop) Stops {
	return Stops{Items: append(stops.Without(added).Items, added)}
}

// Without returns the stops without the one about the same thing.
func (stops Stops) Without(lifted Stop) Stops {
	kept := make([]Stop, 0, len(stops.Items)+1)

	for _, item := range stops.Items {
		if !item.same(lifted) {
			kept = append(kept, item)
		}
	}

	return Stops{Items: kept}
}

// At returns the stops that have not ended by now.
func (stops Stops) At(now time.Time) Stops {
	kept := make([]Stop, 0, len(stops.Items))

	for _, item := range stops.Items {
		if item.Until.IsZero() || item.Until.After(now) {
			kept = append(kept, item)
		}
	}

	return Stops{Items: kept}
}

// Find returns the stop about one thing.
func (stops Stops) Find(kind Kind, subject, scope string) (Stop, bool) {
	wanted := Stop{Kind: kind, Subject: subject, Scope: scope}

	for _, item := range stops.Items {
		if item.same(wanted) {
			return item, true
		}
	}

	return Stop{}, false
}

// table is the stops in the form a request asks them in.
type table struct {
	off      *Stop
	servers  map[string]Stop
	sessions map[string]Stop
	cuts     map[string][]Stop
}

// Board is the stops a replica knows of. It is safe for concurrent use,
// and an empty one stops nothing.
type Board struct {
	clock   func() time.Time
	current atomic.Pointer[table]
}

// NewBoard returns a board without stops.
func NewBoard(clock func() time.Time) *Board {
	board := &Board{clock: clock}
	board.current.Store(&table{})

	return board
}

// Load takes in a new version of the document.
func (board *Board) Load(content []byte) humane.Error {
	stops, parseErr := Parse(content)
	if parseErr != nil {
		return parseErr
	}

	next := &table{servers: map[string]Stop{}, sessions: map[string]Stop{}, cuts: map[string][]Stop{}}

	for _, item := range stops.Items {
		switch item.Kind {
		case KindOff:
			next.off = &item
		case KindServer:
			next.servers[item.Subject] = item
		case KindSession:
			next.sessions[item.Subject] = item
		case KindCut:
			next.cuts[item.Subject] = append(next.cuts[item.Subject], item)
		}
	}

	board.current.Store(next)

	return nil
}

// live reports whether a stop still counts.
func (board *Board) live(item Stop) bool {
	return item.Until.IsZero() || item.Until.After(board.clock())
}

// Off reports whether MCP is switched off, and the stop that says so.
func (board *Board) Off() (Stop, bool) {
	if off := board.current.Load().off; off != nil && board.live(*off) {
		return *off, true
	}

	return Stop{}, false
}

// Disabled reports whether a server is switched off.
func (board *Board) Disabled(server string) (Stop, bool) {
	item, found := board.current.Load().servers[server]

	return item, found && board.live(item)
}

// Ended reports whether a session was ended.
func (board *Board) Ended(session string) bool {
	if session == "" {
		return false
	}

	item, found := board.current.Load().sessions[session]

	return found && board.live(item)
}

// Cut reports whether what a person opened at a server at the given time
// is to be closed: a cut for the person and that server, or all servers,
// that came after it.
func (board *Board) Cut(user, server string, opened time.Time) bool {
	for _, item := range board.current.Load().cuts[user] {
		if (item.Scope == "" || item.Scope == server) && !opened.After(item.At.Add(clockSlack)) && board.live(item) {
			return true
		}
	}

	return false
}
