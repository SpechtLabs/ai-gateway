// Package journal keeps the record of every call of an MCP tool: who
// called what, and what the gateway decided. A replica has no database,
// so a record goes to Redis, where a worker takes it from.
package journal

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// handOver is how long handing a record to Redis may take.
	handOver = 2 * time.Second

	// atOnce is how many records may be on their way to Redis at the same
	// time. A record beyond that is dropped and counted: the call it is
	// about is long answered, and must not wait for its record.
	atOnce = 256

	// sayEvery is how often dropped records are named in the log.
	sayEvery = 100
)

// Recorder hands records to Redis without holding up a call. It is safe
// for concurrent use. A nil recorder keeps nothing.
type Recorder struct {
	calls   state.Calls
	logger  *otelzap.Logger
	dropped func(ctx context.Context)
	counted func(ctx context.Context, call state.ToolCall)

	busy chan struct{}
	lost atomic.Int64
}

var _ endpoint.Calls = (*Recorder)(nil)

// Option changes how a recorder is built.
type Option func(*Recorder)

// WithLogger sets where the recorder says that it lost records.
func WithLogger(logger *otelzap.Logger) Option {
	return func(recorder *Recorder) { recorder.logger = logger }
}

// WithDropped is called for every record that was lost.
func WithDropped(dropped func(ctx context.Context)) Option {
	return func(recorder *Recorder) { recorder.dropped = dropped }
}

// WithCounted is called for every call, whether its record arrives or not.
func WithCounted(counted func(ctx context.Context, call state.ToolCall)) Option {
	return func(recorder *Recorder) { recorder.counted = counted }
}

// New returns a recorder that hands records to calls.
func New(calls state.Calls, options ...Option) *Recorder {
	recorder := &Recorder{calls: calls, logger: otelzap.New(zap.NewNop()), dropped: func(context.Context) {}, counted: func(context.Context, state.ToolCall) {}, busy: make(chan struct{}, atOnce)}

	for _, option := range options {
		option(recorder)
	}

	return recorder
}

// Record implements endpoint.Calls. It returns at once.
func (recorder *Recorder) Record(ctx context.Context, call state.ToolCall) {
	if recorder == nil {
		return
	}

	recorder.counted(ctx, call)

	select {
	case recorder.busy <- struct{}{}:
	default:
		recorder.lose(ctx, "too many records are on their way to Redis")

		return
	}

	go func() { //nolint:golint-sl,nolintlint // It ends by itself after handOver at the latest, and Wait waits for it.
		defer func() { <-recorder.busy }()

		// The request ends before its record is handed over.
		handing, cancel := context.WithTimeout(context.WithoutCancel(ctx), handOver)
		defer cancel()

		if keepErr := recorder.calls.KeepCall(handing, call); keepErr != nil {
			recorder.lose(handing, keepErr.Error())
		}
	}()
}

// Lost returns how many records never reached Redis.
func (recorder *Recorder) Lost() int64 {
	return recorder.lost.Load()
}

// Wait blocks until every record that is on its way has arrived or failed,
// or until ctx ends. A replica that shuts down calls it.
func (recorder *Recorder) Wait(ctx context.Context) {
	if recorder == nil {
		return
	}

	for range atOnce {
		select {
		case recorder.busy <- struct{}{}:
		case <-ctx.Done():
			return
		}
	}

	for range atOnce {
		<-recorder.busy
	}
}

func (recorder *Recorder) lose(ctx context.Context, why string) {
	recorder.dropped(ctx)

	// The first one and then every hundredth: a Redis that is away loses
	// one for every call.
	if lost := recorder.lost.Add(1); lost%sayEvery == 1 {
		recorder.logger.Ctx(ctx).Error("the record of an MCP tool call is lost", zap.Int64("lost", lost), zap.String("why", why))
	}
}
