package refused

import (
	"context"
	"sync"
	"time"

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
// answer. A nil recorder keeps nothing.
type Recorder struct {
	denials state.Denials
	most    int
	clock   func() time.Time
	logger  *otelzap.Logger

	mutex  sync.Mutex
	minute int64
	people map[string]int

	// busy has one entry for each record that is on its way.
	busy chan struct{}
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

// NewRecorder returns a recorder that hands its records to the workers.
func NewRecorder(denials state.Denials, options ...RecorderOption) *Recorder {
	recorder := &Recorder{denials: denials, most: DefaultPerMinute, clock: time.Now, logger: otelzap.New(zap.NewNop()), people: map[string]int{}, busy: make(chan struct{}, atOnce)}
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
	if recorder == nil || recorder.denials == nil || denial.User == "" || !recorder.admit(denial.User) {
		return false
	}

	select {
	case recorder.busy <- struct{}{}:
	default:
		return false
	}

	go func() { //nolint:golint-sl,nolintlint // It ends by itself after handOver at the latest, and Wait waits for it.
		defer func() { <-recorder.busy }()

		handCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), handOver)
		defer cancel()

		if keepErr := recorder.denials.KeepDenial(handCtx, denial); keepErr != nil {
			recorder.logger.Ctx(handCtx).Warn("a refusal was not recorded", zap.String("request_id", denial.RequestID), zap.Error(keepErr))
		}
	}()

	return true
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

// admit counts a person's refusal in this minute.
func (recorder *Recorder) admit(user string) bool {
	minute := recorder.clock().Unix() / 60 //nolint:mnd // Seconds in a minute.

	recorder.mutex.Lock()
	defer recorder.mutex.Unlock()

	if minute != recorder.minute {
		recorder.minute = minute
		clear(recorder.people)
	}

	count, known := recorder.people[user]
	if count >= recorder.most || (!known && len(recorder.people) >= maxPeople) {
		return false
	}

	recorder.people[user] = count + 1

	return true
}
