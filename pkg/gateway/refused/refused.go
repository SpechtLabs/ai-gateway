// Package refused counts the requests the gateway refuses before they
// start: no sign-in, an unknown model, a used-up budget. Such a request
// leaves no usage event, and must not: anybody can send one, and an event
// for each would let strangers fill the database.
//
//	refused.go  the Tally, which counts every refusal
//	record.go   the Recorder, which keeps why a known person was refused
//
// A refusal adds one to a number in memory. A loop sends the numbers to the
// shared state every few seconds, so refusing costs no call to Redis, and a
// flood of refused requests costs Redis one command per interval.
package refused

import (
	"context"
	"net/http"
	"strconv"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// Interval is how often the numbers should be sent.
	Interval = 5 * time.Second

	// keep is how long a minute stays in memory after it ended. A send that
	// failed is tried again that long.
	keep = 5 * time.Minute
)

// Sink takes the numbers. state.Counts of Redis is one.
type Sink interface {
	// Refused stores how many requests a source refused so far, per minute,
	// side and code. The counts are totals, not additions, so that sending
	// one twice changes nothing.
	Refused(ctx context.Context, source string, counts []state.Refusal) humane.Error
}

// SideOf says whose a refusal is: the gateway's when it couldn't decide, a
// rule's when it decided against the person, and the request's otherwise.
func SideOf(status int) state.Side {
	switch {
	case status < http.StatusBadRequest:
		return ""
	case status >= http.StatusInternalServerError:
		return state.SideGateway
	case status == http.StatusForbidden || status == http.StatusTooManyRequests:
		return state.SideRule
	default:
		return state.SideRequest
	}
}

// cell is one number.
type cell struct {
	minute int64
	side   state.Side
	code   string
}

// Tally counts refusals of one process.
type Tally struct {
	sink   Sink
	source string
	clock  func() time.Time

	mutex  sync.Mutex
	counts map[cell]int64
	unsent map[cell]bool
}

// Option configures a Tally.
type Option func(*Tally)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(tally *Tally) { tally.clock = clock }
}

// New returns a tally. The replica names the process. Its numbers start at
// zero, so the source also has the time of the start in it: a process that
// comes back under the same name must not look like the old one.
func New(sink Sink, replica string, options ...Option) *Tally {
	tally := &Tally{sink: sink, clock: time.Now, counts: map[cell]int64{}, unsent: map[cell]bool{}}
	for _, option := range options {
		option(tally)
	}

	tally.source = replica + "@" + strconv.FormatInt(tally.clock().Unix(), 10)

	return tally
}

// Count notes a refused request. A nil tally counts nothing.
func (tally *Tally) Count(side state.Side, code string) {
	if tally == nil {
		return
	}

	key := cell{minute: tally.clock().Truncate(time.Minute).Unix(), side: side, code: code}

	tally.mutex.Lock()
	defer tally.mutex.Unlock()

	tally.counts[key]++
	tally.unsent[key] = true
}

// Flush sends the numbers that changed. What can't be sent stays and goes
// out with the next call.
func (tally *Tally) Flush(ctx context.Context) humane.Error {
	if tally == nil {
		return nil
	}

	changed := tally.changed()
	if len(changed) == 0 {
		return nil
	}

	if sendErr := tally.sink.Refused(ctx, tally.source, changed); sendErr != nil {
		tally.mutex.Lock()
		defer tally.mutex.Unlock()

		for _, count := range changed {
			tally.unsent[cell{minute: count.Minute, side: count.Side, code: count.Code}] = true
		}

		return humane.Wrap(sendErr, "The refused requests could not be counted.", "They are sent again in a few seconds. The provider page shows fewer until then.")
	}

	return nil
}

// changed takes the numbers to send, and forgets minutes long past.
func (tally *Tally) changed() []state.Refusal {
	tally.mutex.Lock()
	defer tally.mutex.Unlock()

	oldest := tally.clock().Add(-keep).Unix()
	changed := make([]state.Refusal, 0, len(tally.unsent))

	for key := range tally.unsent {
		// A minute that was forgotten while Redis was away has no number
		// anymore. Sending zero would replace the one that Redis has.
		if tally.counts[key] == 0 {
			continue
		}

		changed = append(changed, state.Refusal{Minute: key.minute, Side: key.side, Code: key.code, Count: tally.counts[key]})
	}

	clear(tally.unsent)

	for key := range tally.counts {
		if key.minute < oldest {
			delete(tally.counts, key)
		}
	}

	return changed
}
