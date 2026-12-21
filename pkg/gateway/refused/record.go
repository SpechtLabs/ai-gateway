package refused

import (
	"context"
	"maps"
	"slices"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// DefaultPerMinute is how many refusals of one person a replica keeps
	// a record of in a minute. The rest is counted and nothing more.
	DefaultPerMinute = 6

	// maxPeople bounds what the limit remembers. Beyond it, a person who
	// isn't known yet gets no record until the minute is over.
	maxPeople = 10_000

	// handOver is how long handing a record to Redis may take.
	handOver = time.Second

	// atOnce is how many records may be on their way to Redis at the same
	// time. Beyond it, a refusal is only counted.
	atOnce = 32
)

// Recorder keeps a short record of why a request was refused, for the
// person who sent it and for administrators. It records only refusals of
// people the gateway knows, and only a few of each person in a minute: a
// program that asks again and again must not fill a database with the same
// answer. The ones beyond that are counted: after the minute the person's
// last record is handed over again, with how many more there were, so that
// a list can say "and 40 more". A nil recorder keeps nothing.
type Recorder struct {
	denials state.Denials
	most    int
	clock   func() time.Time
	logger  *otelzap.Logger

	dropped func(ctx context.Context)

	mutex  sync.Mutex
	minute int64
	people map[string]*person

	// unsent are the last records of earlier minutes, each with the number
	// of refusals that followed it and were only counted. Flush hands
	// them over.
	unsent []state.Denial

	// busy has one entry for each record that is on its way.
	busy chan struct{}
}

// person is what the recorder knows about somebody in the current minute.
type person struct {
	// recorded counts the refusals that got a record, and last is the
	// newest of them.
	recorded int
	last     state.Denial

	// more counts the refusals after it, which got none.
	more int
}

// RecorderOption configures a Recorder.
type RecorderOption func(*Recorder)

// WithRecorderClock injects the clock.
func WithRecorderClock(clock func() time.Time) RecorderOption {
	return func(recorder *Recorder) { recorder.clock = clock }
}

// WithRecorderLogger injects the logger.
func WithRecorderLogger(logger *otelzap.Logger) RecorderOption {
	return func(recorder *Recorder) { recorder.logger = logger }
}

// WithPerMinute sets how many refusals of one person are recorded in a
// minute.
func WithPerMinute(most int) RecorderOption {
	return func(recorder *Recorder) { recorder.most = most }
}

// WithDropped is called for every record that was meant to be kept and
// wasn't, because Redis was slow or away. A metric counts them.
func WithDropped(dropped func(ctx context.Context)) RecorderOption {
	return func(recorder *Recorder) { recorder.dropped = dropped }
}

// NewRecorder returns a recorder that hands its records to the workers.
func NewRecorder(denials state.Denials, options ...RecorderOption) *Recorder {
	recorder := &Recorder{denials: denials, most: DefaultPerMinute, clock: time.Now, logger: otelzap.New(zap.NewNop()), people: map[string]*person{}, dropped: func(context.Context) {}, busy: make(chan struct{}, atOnce)}
	for _, option := range options {
		option(recorder)
	}

	return recorder
}

// Record keeps a refusal, and reports whether it took it. A refusal without
// a person is never kept: anybody can send a request without a token. The
// call to Redis happens after Record has returned, so that the client never
// waits for it with its error. That matters most when Redis is the reason
// for the refusal.
func (recorder *Recorder) Record(ctx context.Context, denial state.Denial) bool {
	if recorder == nil || recorder.denials == nil || denial.User == "" || !recorder.admit(denial) {
		return false
	}

	select {
	case recorder.busy <- struct{}{}:
	default:
		recorder.dropped(ctx)

		return false
	}

	go func() { //nolint:golint-sl,nolintlint // It ends by itself after handOver at the latest, and Wait waits for it.
		defer func() { <-recorder.busy }()

		handCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), handOver)
		defer cancel()

		if keepErr := recorder.denials.KeepDenial(handCtx, denial); keepErr != nil {
			recorder.dropped(handCtx)
			recorder.logger.Ctx(handCtx).Warn("a refusal was not recorded", zap.String("request_id", denial.RequestID), zap.Error(keepErr))
		}
	}()

	return true
}

// Flush hands over how many refusals of earlier minutes were only counted.
// What can't be sent stays and goes out with the next call. A loop calls it
// every few seconds.
func (recorder *Recorder) Flush(ctx context.Context) humane.Error {
	return recorder.flush(ctx, false)
}

// Finish does what Flush does, and takes the current minute along. A
// replica calls it before it stops.
func (recorder *Recorder) Finish(ctx context.Context) humane.Error {
	return recorder.flush(ctx, true)
}

func (recorder *Recorder) flush(ctx context.Context, all bool) humane.Error {
	if recorder == nil || recorder.denials == nil {
		return nil
	}

	recorder.mutex.Lock()
	recorder.roll(all)
	unsent := recorder.unsent
	recorder.unsent = nil
	recorder.mutex.Unlock()

	for index, summary := range unsent {
		if keepErr := recorder.denials.KeepDenial(ctx, summary); keepErr != nil {
			recorder.mutex.Lock()
			recorder.unsent = append(unsent[index:], recorder.unsent...)
			recorder.unsent = recorder.unsent[:min(len(recorder.unsent), maxPeople)]
			recorder.mutex.Unlock()

			return humane.Wrap(keepErr, "How many refusals were only counted could not be handed over.", "It is sent again in a few seconds. The list of refusals shows fewer until then.")
		}
	}

	return nil
}

// Wait returns when every record that was taken before the call has been
// handed over, or when ctx ends. A nil recorder has nothing to wait for.
func (recorder *Recorder) Wait(ctx context.Context) {
	if recorder == nil {
		return
	}

	held := 0
	defer func() {
		for range held {
			<-recorder.busy
		}
	}()

	for held < cap(recorder.busy) {
		select {
		case recorder.busy <- struct{}{}:
			held++
		case <-ctx.Done():
			return
		}
	}
}

// admit counts a person's refusal in this minute, and reports whether it
// gets a record.
func (recorder *Recorder) admit(denial state.Denial) bool {
	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()

	recorder.roll(false)

	known := recorder.people[denial.User]

	switch {
	case known == nil && len(recorder.people) >= maxPeople:
		return false
	case known == nil:
		known = &person{}
		recorder.people[denial.User] = known
	}

	if known.recorded >= recorder.most {
		known.more++

		return false
	}

	known.recorded++
	known.last = denial

	return true
}

// roll ends the minute when the clock has left it, or at once if asked to:
// whoever was refused more often than recorded has their last record put
// up for Flush, with the count. The caller holds the mutex.
func (recorder *Recorder) roll(now bool) {
	minute := recorder.clock().Unix() / 60 //nolint:mnd // Seconds in a minute.
	if minute == recorder.minute && !now {
		return
	}

	for _, user := range slices.Sorted(maps.Keys(recorder.people)) {
		if known := recorder.people[user]; known.more > 0 && len(recorder.unsent) < maxPeople {
			summary := known.last
			summary.More = known.more
			recorder.unsent = append(recorder.unsent, summary)
		}
	}

	recorder.minute = minute
	clear(recorder.people)
}
