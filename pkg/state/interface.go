// Package state defines what all replicas share: requests in flight, spend,
// sessions, quotas, and what workers publish for everyone.
//
//	interface.go  the interfaces, one per role
//	types.go      the types they speak
//	redis/        all of them in Redis or Valkey
//	grace/        keeps requests going while Redis is away
//	stateotel/    the request path's interface, wrapped with spans
//	mocks/        a hand-written mock
package state

import (
	"context"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

// ImportWithin is how long after its end a request may be charged from a
// log. The shared state remembers for longer than that which of them it has
// charged, so that charging one again changes nothing.
const ImportWithin = 7 * 24 * time.Hour

// Store is what the request path needs.
type Store interface {
	// Start checks the user's budgets, picks the upstream, reserves its
	// quota and records the request as in flight, all in one step.
	Start(ctx context.Context, start Start) (Started, humane.Error)

	// TakeBack takes back a request that was refused although the shared
	// state may have started it: its answer to Start never arrived. A
	// request nobody started is no error.
	TakeBack(ctx context.Context, start Start) humane.Error

	// Next picks another upstream for a running request after one failed.
	Next(ctx context.Context, start Start, tried []string) (Started, humane.Error)

	// Fail counts an error of an upstream, and takes it out after too many.
	Fail(ctx context.Context, failure Failure) humane.Error

	// Settle charges a request and frees what it held. It can run any
	// number of times: only the difference to what was already charged is
	// added, and an estimate never replaces a real cost.
	Settle(ctx context.Context, settlement Settlement) humane.Error

	// AutoModel returns the model an auto model stands for in a session,
	// and stores the proposed one if there is none yet.
	AutoModel(ctx context.Context, session, auto, proposed string) (string, humane.Error)
}

// Replica is what keeps a replica alive and informed.
type Replica interface {
	// Renew keeps the replica's lease for the given time.
	Renew(ctx context.Context, replica string, lease time.Duration) humane.Error

	// Snapshot returns everything workers published.
	Snapshot(ctx context.Context) (Snapshot, humane.Error)

	// Published returns a published document and its version. An unknown
	// one has the version 0.
	Published(ctx context.Context, name string) (Document, humane.Error)
}

// Counts takes the numbers of requests that leave no usage event.
type Counts interface {
	// Refused stores how many requests a source refused so far, per minute,
	// side and code. The counts are totals, so storing one twice changes
	// nothing.
	Refused(ctx context.Context, source string, counts []Refusal) humane.Error
}

// Jobs is what workers need.
type Jobs interface {
	// Ready reports whether the state is complete. An empty Redis isn't.
	Ready(ctx context.Context) (bool, humane.Error)

	// Remaining returns every usage event that is still in Redis, delivered
	// to a worker or not, and leaves them there. While the state isn't
	// complete no event is added, so the list stays true until Restore.
	Remaining(ctx context.Context) ([]Charged, humane.Error)

	// Restore fills an empty Redis and marks it as complete.
	Restore(ctx context.Context, restored Restored) humane.Error

	// Orphans returns the requests of replicas without a lease, ready to be
	// settled with their estimates.
	Orphans(ctx context.Context) ([]Settlement, humane.Error)

	// Settle is the same as for replicas.
	Settle(ctx context.Context, settlement Settlement) humane.Error

	// PublishProof shares what an upstream was found to keep.
	PublishProof(ctx context.Context, proof retention.Proof) humane.Error

	// Publish shares a document with every replica.
	Publish(ctx context.Context, document Document) humane.Error

	// Published returns a published document and its version.
	Published(ctx context.Context, name string) (Document, humane.Error)

	// Snapshot returns everything workers published.
	Snapshot(ctx context.Context) (Snapshot, humane.Error)

	// TrimTotals removes the totals of days long past.
	TrimTotals(ctx context.Context) humane.Error

	// Events waits for new usage events, or takes over those of a worker
	// that died. Acknowledge them once they are stored.
	Events(ctx context.Context, worker string, count int64, wait time.Duration) ([]Charged, humane.Error)

	// Acknowledge removes events that are stored.
	Acknowledge(ctx context.Context, identifiers []string) humane.Error

	// Backlog returns how many events wait, and how old the oldest is.
	Backlog(ctx context.Context) (int64, time.Duration, humane.Error)

	// Eviction returns what Redis does when its memory is full, in its own
	// words. Anything but EvictionNone means that it drops keys to make
	// room, and the gateway's keys are among them.
	Eviction(ctx context.Context) (string, humane.Error)

	// Breaks returns the oldest times a model was taken out that no worker
	// has stored yet. Storing one twice must change nothing, since two
	// workers can read the same ones.
	Breaks(ctx context.Context, count int64) ([]Break, humane.Error)

	// ForgetBreaks removes breaks that are stored.
	ForgetBreaks(ctx context.Context, identifiers []string) humane.Error

	// Refusals returns the counts of refused requests that replicas sent.
	Refusals(ctx context.Context) ([]Refusal, humane.Error)

	// ForgetRefusals removes the counts of minutes before the given time.
	// A minute that old doesn't change anymore.
	ForgetRefusals(ctx context.Context, before time.Time) humane.Error

	// Lock gives a job to one worker at a time. It reports whether this
	// worker has it, and renews it if so.
	Lock(ctx context.Context, job, worker string, lease time.Duration) (bool, humane.Error)
}

// Admin is what the admin API needs.
type Admin interface {
	// Budgets returns what the user spent in the current windows.
	Budgets(ctx context.Context, user string, budgets []Budget, now time.Time) ([]BudgetState, humane.Error)

	// Grant raises a budget's limit until its window ends. It returns when
	// that is. A negative amount takes a grant back.
	Grant(ctx context.Context, user string, budget Budget, amountMicros int64, now time.Time) (time.Time, humane.Error)

	// Block refuses the user's requests from now on.
	Block(ctx context.Context, user, reason string) humane.Error

	// Unblock lets the user in again.
	Unblock(ctx context.Context, user string) humane.Error

	// Snapshot returns everything workers published.
	Snapshot(ctx context.Context) (Snapshot, humane.Error)

	// Health returns the state of models at upstreams.
	Health(ctx context.Context, candidates []Candidate, now time.Time) ([]CandidateHealth, humane.Error)

	// Publish shares a document with every replica.
	Publish(ctx context.Context, document Document) humane.Error

	// Published returns a published document and its version.
	Published(ctx context.Context, name string) (Document, humane.Error)

	// Put keeps a small value for a while, such as a web session.
	Put(ctx context.Context, key string, value []byte, keep time.Duration) humane.Error

	// Take returns a value that was put, and removes it if asked to.
	Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error)
}

// Shared keeps small values that every replica has to agree on, such as
// the session a server opened for one client.
type Shared interface {
	// Take returns a value, and removes it if asked to. A missing one is
	// nil.
	Take(ctx context.Context, key string, remove bool) ([]byte, humane.Error)

	// PutNew keeps a value unless the key has one. It returns the value
	// that is there afterwards: the given one, or the one that was first.
	PutNew(ctx context.Context, key string, value []byte, keep time.Duration) ([]byte, humane.Error)

	// Extend keeps the value of a key for this long from now. A key
	// without a value stays without one.
	Extend(ctx context.Context, key string, keep time.Duration) humane.Error

	// Unset removes the value of a key if it is the given one. A value
	// another replica put there in the meantime stays.
	Unset(ctx context.Context, key string, value []byte) humane.Error
}

// Keyring is where every replica leaves the public half of the key it
// signs with, so that any replica can hand all of them to whoever checks a
// signature.
type Keyring interface {
	// PublishKey leaves a public key under its ID for this long. A replica
	// repeats it while it signs with the key.
	PublishKey(ctx context.Context, id string, key []byte, keep time.Duration) humane.Error

	// PublishedKeys returns the keys that are left there now, by ID.
	PublishedKeys(ctx context.Context) (map[string][]byte, humane.Error)
}

// Feed carries news from the process that causes it to every replica. It
// is for hints: news can be lost when Redis is, so nothing may depend on
// a piece of news arriving.
type Feed interface {
	// Announce adds a piece of news. Old news goes away by itself.
	Announce(ctx context.Context, news []byte) humane.Error

	// News returns what was announced after the cursor, oldest first,
	// and the cursor to ask with next time. An empty cursor returns no
	// news and the cursor of now.
	News(ctx context.Context, cursor string) ([][]byte, string, humane.Error)
}

// Mailbox passes small messages from one replica to another, such as a
// person's answer to a question that another replica's call waits for.
type Mailbox interface {
	// Post leaves a message at the key. Messages nobody picks up go away
	// after the given time.
	Post(ctx context.Context, key string, message []byte, keep time.Duration) humane.Error

	// Pick takes the oldest message at the key. Without one it returns
	// nil.
	Pick(ctx context.Context, key string) ([]byte, humane.Error)
}

// Tally counts things that happen within a stretch of time, across all
// replicas.
type Tally interface {
	// Hit adds one to the count of the key and returns the count. A key
	// that got no hit for the given time starts at one again.
	Hit(ctx context.Context, key string, keep time.Duration) (int64, humane.Error)
}

// Counters collects the numbers of shadow runs.
type Counters interface {
	// Count adds to fields of a counter that is kept for a while, and
	// remembers a few examples per field.
	Count(ctx context.Context, name string, fields map[string]int64, example string, keep time.Duration) humane.Error

	// Counted returns the fields of a counter and their examples.
	Counted(ctx context.Context, name string) (map[string]int64, map[string][]string, humane.Error)
}
