// Package intercept serves Anthropic's web search tool for models whose
// provider doesn't have it.
//
//	intercept.go  the Interceptor, a Turn and its Answer
//	request.go    replaces the tool and reads its settings
//	history.go    turns earlier searches back into what the model saw
//	blocks.go     the blocks of both sides
//	domains.go    the client's lists of domains
//	loop.go       searches, limits and the calls that go on
//	stream.go     answers as server-sent events
//	whole.go      answers in one piece
//	usage.go      adds up the tokens of several calls
//
// The model gets an ordinary tool of the same name. When it uses it, the
// gateway searches and calls the model again with the results. The client
// sees one message with the blocks Anthropic's own search has.
//
// Claude refuses its own earlier reasoning if anything before it has
// changed. So the text the model got for a result travels to the client and
// back in the field `encrypted_content`, and the same code (split) writes
// the conversation for the next call and for the next turn. The caller seals
// the field before the client gets it and opens it before Request.
//
// The model writes no citations, because only Anthropic's search has them.
package intercept

import (
	"context"
	"io"
	"sync"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

// defaultMaxResults is how many pages the model gets for one search.
const defaultMaxResults = 10

// Interceptor serves searches. It is safe for concurrent use.
type Interceptor struct {
	searcher   websearch.Searcher
	maxResults int
}

// Option configures an Interceptor.
type Option func(*Interceptor)

// WithMaxResults sets how many pages the model gets for one search.
func WithMaxResults(count int) Option {
	return func(interceptor *Interceptor) { interceptor.maxResults = count }
}

// New returns an interceptor that searches with the searcher.
func New(searcher websearch.Searcher, options ...Option) *Interceptor {
	interceptor := &Interceptor{searcher: searcher, maxResults: defaultMaxResults}
	for _, option := range options {
		option(interceptor)
	}

	return interceptor
}

// Turn is one request of a client.
type Turn struct {
	// Body is the request as Request returned it.
	Body []byte

	// First is the upstream's successful answer to Body. The Answer closes
	// it.
	First io.ReadCloser

	// Stream is set when the answers are server-sent events.
	Stream bool

	// Settings are the ones Request returned.
	Settings Settings

	// MaxUses is the gateway's own limit of searches for one request. The
	// lower limit wins. Zero or less means that there is none, and then only
	// the client's limit and a fixed one of 20 count.
	MaxUses int

	// Call sends the conversation with the results to the same upstream and
	// model, and returns its answer in the same form as First. The body
	// differs from Turn.Body in `messages` and sometimes in `tool_choice`.
	Call func(ctx context.Context, body []byte) (io.ReadCloser, humane.Error)
}

// Answer is the answer in the client's format. Read it to the end or close
// it.
//
// A stream that broke off ends without `message_stop`. Read returns the
// reason, if there is one beyond the end of the upstream's stream, and an
// error of Turn.Call with its cause.
type Answer struct {
	reader   *io.PipeReader
	cancel   context.CancelFunc
	working  sync.WaitGroup
	searches atomic.Int64
	failures []humane.Error
}

var _ io.ReadCloser = (*Answer)(nil)

// Run returns the answer to the turn. It works in the background until the
// answer is read, closed, or the context ends.
func (interceptor *Interceptor) Run(ctx context.Context, turn Turn) *Answer {
	working, cancel := context.WithCancel(ctx)
	reader, writer := io.Pipe()
	answer := &Answer{reader: reader, cancel: cancel}

	run := &loop{
		turn: turn, body: turn.Body, limit: limitOf(turn), output: writer, answer: answer,
		searcher: interceptor.searcher, maxResults: interceptor.maxResults, total: counts{},
	}

	answer.working.Go(func() {
		defer cancel()

		// Nobody may be reading when the context ends.
		stop := context.AfterFunc(working, func() { _ = writer.CloseWithError(context.Cause(working)) })
		defer stop()

		// A nil error ends the answer normally.
		_ = writer.CloseWithError(run.run(working))
	})

	return answer
}

// Read implements io.Reader.
func (answer *Answer) Read(buffer []byte) (int, error) {
	return answer.reader.Read(buffer)
}

// Close stops the work, and waits for its end.
func (answer *Answer) Close() error {
	answer.cancel()

	// This never fails.
	_ = answer.reader.Close()

	answer.working.Wait()

	return nil
}

// Searches returns how many searches worked, which is how many Anthropic
// would charge for. The number is final once Read returned an error or
// io.EOF, or after Close.
func (answer *Answer) Searches() int {
	return int(answer.searches.Load())
}

// Failures returns why searches failed, for the log. The model and the
// client only learn that they did. Call it after the end or after Close.
func (answer *Answer) Failures() []humane.Error {
	answer.working.Wait()

	return answer.failures
}
