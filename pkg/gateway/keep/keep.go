// Package keep copies what a request carries and hands it to the workers,
// which store it in Postgres. It exists for demonstrations and for finding
// out what a request did, and it is off unless `store.content` turns it on.
//
//	keep.go      the Keeper and the record of one request
//	assemble.go  puts a streamed answer together into its final message
//
// With `none` there is no Keeper, and nothing here is ever asked for a
// body. With `redacted` secrets and personal data are removed before the
// content leaves the replica. With `full` it is kept as it was. Either way
// the bodies are sealed before they leave, so Redis and Postgres hold
// nothing anybody could read without the gateway's sealing keys.
package keep

import (
	"bytes"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/locker"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
)

const (
	// maxAnswer bounds the copy of an answer before it is put together. A
	// longer one is kept as its start.
	maxAnswer = 8 << 20

	// around is what the fields around the texts of a body may take, on
	// top of twice the limit, before the body ends early.
	around = 1024

	// atOnce is how many requests' content may be on its way to Redis at
	// the same time. Each holds its bodies in memory until then. Beyond
	// it, content is dropped instead of piling up in a replica.
	atOnce = 64

	// handOver is how long handing the content to Redis may take. The
	// client has its answer by then.
	handOver = 2 * time.Second
)

// Keeper copies the content of requests. A nil one copies nothing.
type Keeper struct {
	contents state.Contents
	locker   *locker.Locker
	scanner  *secret.Scanner
	logger   *otelzap.Logger
	full     bool
	limit    int

	// busy has one entry for each request whose content is on its way.
	busy chan struct{}
}

// Option configures a Keeper.
type Option func(*Keeper)

// WithScanner sets the search for secrets. The mode `redacted` needs it.
func WithScanner(scanner *secret.Scanner) Option {
	return func(keeper *Keeper) { keeper.scanner = scanner }
}

// WithLogger injects the logger.
func WithLogger(logger *otelzap.Logger) Option {
	return func(keeper *Keeper) { keeper.logger = logger }
}

// New returns a keeper for config.ContentRedacted or config.ContentFull that
// keeps limit bytes of each body, sealed by the locker. For every other
// mode it returns nil, and also without a locker or for `redacted` without
// a scanner: when in doubt, nothing is kept.
func New(contents state.Contents, sealing *locker.Locker, mode string, limit int, options ...Option) *Keeper {
	keeper := &Keeper{contents: contents, locker: sealing, limit: limit, logger: otelzap.New(zap.NewNop()), busy: make(chan struct{}, atOnce)}

	for _, option := range options {
		option(keeper)
	}

	switch {
	case contents == nil || sealing == nil || limit <= 0:
		return nil
	case mode == config.ContentFull:
		keeper.full = true

		return keeper
	case mode == config.ContentRedacted && keeper.scanner != nil:
		return keeper
	default:
		return nil
	}
}

// Request is what the keeper has to know about a request.
type Request struct {
	// ID is the request ID.
	ID string

	// ReceivedAt is when the request arrived.
	ReceivedAt time.Time

	// User is the ID of the caller, and Names are what the mode `redacted`
	// removes as theirs.
	User  string
	Names []string

	// Format is the client's format.
	Format protocol.Format

	// Body is the request as the client sent it.
	Body []byte

	// Header holds the client's headers.
	Header http.Header
}

// Record is the content of one request while it runs. A nil one keeps
// nothing, so callers need no check.
type Record struct {
	keeper  *Keeper
	person  content.Person
	content state.Content
	format  protocol.Format

	sent      raw
	forwarded *raw
	answer    bytes.Buffer
	answered  int
}

// raw is a copy of a body, taken while the request runs. Whatever costs
// time, the search for secrets above all, waits until the client has its
// answer.
type raw struct {
	format protocol.Format
	data   []byte
	size   int
}

// take copies a body, all of it up to maxAnswer: the search for secrets
// needs the whole JSON, and so does cutting a long body inside its texts.
func (keeper *Keeper) take(format protocol.Format, body []byte) raw {
	return raw{format: format, data: bytes.Clone(body[:min(len(body), maxAnswer)]), size: len(body)}
}

// Begin copies the request. The copy is made now, because the body is given
// back before the answer ends.
func (keeper *Keeper) Begin(request Request) *Record {
	if keeper == nil {
		return nil
	}

	record := &Record{keeper: keeper, person: content.Person{Names: request.Names}, format: request.Format}
	record.content = state.Content{RequestID: request.ID, StartedAt: request.ReceivedAt, User: request.User}
	record.sent = keeper.take(request.Format, request.Body)
	record.content.Sent.Headers = headers(request.Header)

	return record
}

// Forwarded copies the request as a provider gets it. The last call counts.
// A body that is the client's own, byte for byte, is not kept twice.
func (record *Record) Forwarded(format protocol.Format, body, original []byte) {
	if record == nil {
		return
	}

	if format == record.format && bytes.Equal(body, original) {
		record.forwarded = nil

		return
	}

	forwarded := record.keeper.take(format, body)
	record.forwarded = &forwarded
}

// Writer returns the writer the answer has to go through.
func (record *Record) Writer(writer http.ResponseWriter) http.ResponseWriter {
	if record == nil {
		return writer
	}

	return &copying{ResponseWriter: writer, record: record}
}

// End hands the content to the workers, and returns before that is done:
// putting the answer together, the search for secrets, sealing and the
// call to Redis all happen after the handler has returned, so the client
// has its whole answer by then. A failure costs the content and nothing
// else: the request is over, and its answer was right. Keeper.Wait waits
// for what is still on its way.
func (record *Record) End(ctx context.Context) {
	if record == nil {
		return
	}

	keeper := record.keeper

	select {
	case keeper.busy <- struct{}{}:
	default:
		keeper.logger.Ctx(ctx).Warn("the content of a request was not kept, because too much content waits for Redis", zap.String("request_id", record.content.RequestID))

		return
	}

	go func() { //nolint:golint-sl,nolintlint // It ends by itself: every step is bounded, the call to Redis by handOver, and Wait waits for it.
		defer func() { <-keeper.busy }()

		record.handOver(context.WithoutCancel(ctx))
	}()
}

// Wait returns when all content that was ended before the call has been
// handed over, or when ctx ends. A replica calls it before it stops. A nil
// keeper has nothing to wait for.
func (keeper *Keeper) Wait(ctx context.Context) {
	if keeper == nil {
		return
	}

	held := 0
	defer func() {
		for range held {
			<-keeper.busy
		}
	}()

	// Whoever holds every place knows that nobody else is on the way.
	for held < cap(keeper.busy) {
		select {
		case keeper.busy <- struct{}{}:
			held++
		case <-ctx.Done():
			return
		}
	}
}

// handOver makes the content what is kept of it, seals it and gives it to
// Redis.
func (record *Record) handOver(ctx context.Context) {
	sentHeaders := record.content.Sent.Headers
	record.content.Sent = record.body(record.sent)
	record.content.Sent.Headers = sentHeaders

	if record.forwarded != nil {
		forwarded := record.body(*record.forwarded)
		record.content.Forwarded = &forwarded
	}

	if record.answered > 0 {
		whole := record.answer.Bytes()
		if record.answered <= maxAnswer {
			whole = final(record.format, whole)
		}

		answer := record.body(raw{format: record.format, data: whole, size: len(whole)})
		if record.answered > maxAnswer {
			answer.Truncated, answer.Bytes = true, record.answered
		}

		record.content.Answer = &answer
	}

	// Sealing is the last step before the content leaves the process. What
	// can't be sealed is not kept.
	sealed, sealErr := record.keeper.locker.Seal(record.content)
	if sealErr != nil {
		record.keeper.logger.Ctx(ctx).Warn("the content of a request was not kept", zap.String("request_id", record.content.RequestID), zap.Error(sealErr))

		return
	}

	handCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), handOver)
	defer cancel()

	if keepErr := record.keeper.contents.Keep(handCtx, sealed); keepErr != nil {
		record.keeper.logger.Ctx(ctx).Warn("the content of a request was not kept", zap.String("request_id", record.content.RequestID), zap.Error(keepErr))
	}
}

// body returns a body as it is kept: redacted unless everything is kept,
// and cut to the limit. A body that is cut is cut inside its texts, each
// marked where it ends, so that it can still be read as JSON.
func (record *Record) body(body raw) state.Body {
	keeper := record.keeper
	kept := state.Body{Format: string(body.format), Truncated: body.size > keeper.limit}

	text := string(body.data)

	switch {
	case !keeper.full:
		text = content.Redact(keeper.scanner, record.person, text, keeper.limit)
	case kept.Truncated:
		// A body that is no JSON, or that was too long to copy whole,
		// can only end early.
		shortened, isJSON := content.Shorten(text, keeper.limit)
		if !isJSON {
			shortened = cut(text, keeper.limit)
		}

		text = shortened
	}

	// The fields around the texts can still make a body much longer than
	// the limit, and then it ends early, and is JSON no more.
	if hard := 2*keeper.limit + around; len(text) > hard {
		text, kept.Truncated = cut(text, hard), true
	}

	if kept.Truncated {
		kept.Bytes = body.size
	}

	kept.Text = text

	return kept
}

// cut shortens a text without splitting a character.
func cut(text string, limit int) string {
	if len(text) <= limit {
		return text
	}

	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}

	return text[:limit]
}

// secretWords mark a header whose value is a credential or could be one.
// A header that is left out by mistake loses little; one that is kept by
// mistake is a key in a database.
var secretWords = []string{"auth", "cookie", "key", "token", "secret", "session", "signature", "password", "credential"}

// proxyWords mark a header that a proxy in front of the gateway adds: the
// address of the client, the name of a host, the way through the network.
// They say nothing about the request, and a reader of content has no use
// for where somebody sat.
var proxyWords = []string{"forwarded", "real-ip", "client-ip", "connecting-ip", "envoy", "x-amzn-"}

// headers returns the client's headers without credentials and without
// what a proxy added on the way.
func headers(all http.Header) map[string][]string {
	kept := make(map[string][]string, len(all))

	for name, values := range all {
		lower := strings.ToLower(name)
		if lower == "via" || strings.ContainsFunc(lower, func(char rune) bool { return char < ' ' }) {
			continue
		}

		if !slices.ContainsFunc(slices.Concat(secretWords, proxyWords), func(word string) bool { return strings.Contains(lower, word) }) {
			kept[name] = append([]string(nil), values...)
		}
	}

	return kept
}

// copying keeps a copy of the answer as the client gets it.
type copying struct {
	http.ResponseWriter

	record *Record
}

// Write implements http.ResponseWriter.
func (copying *copying) Write(part []byte) (int, error) {
	record := copying.record
	record.answered += len(part)

	if room := maxAnswer - record.answer.Len(); room > 0 {
		record.answer.Write(part[:min(room, len(part))])
	}

	return copying.ResponseWriter.Write(part) //nolint:wrapcheck // A decorator returns the error as it is.
}

// Unwrap lets http.ResponseController flush the stream.
func (copying *copying) Unwrap() http.ResponseWriter {
	return copying.ResponseWriter
}
