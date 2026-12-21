package mockprovider

import (
	"cmp"
	"crypto/rand"
	"io"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"

	"github.com/tidwall/gjson"
)

// provider is one fake provider.
type provider struct {
	name  string
	vault vault
	clock func() time.Time

	mutex     sync.Mutex
	behavior  Behavior
	retention string
	calls     log
	cache     cache
	quota     quota
}

func newProvider(name string, clock func() time.Time) *provider {
	created := &provider{name: name, vault: newVault(name), clock: clock}
	created.reset()

	return created
}

func (provider *provider) reset() {
	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	provider.behavior = defaultBehavior(provider.name)
	provider.retention = "none"
	provider.calls = log{}
	provider.cache = cache{}
	provider.quota = quota{}
}

// format is one of the APIs.
type format interface {
	// name appears in the list of calls.
	name() string

	// conversation finds the last prompt.
	conversation(body gjson.Result, vault vault) conversation

	// prompt returns everything that counts as input, in the order in which
	// a provider caches it, and what identifies the conversation.
	prompt(body gjson.Result) (text, opening string)

	// unreadable looks for encrypted content of somebody else.
	unreadable(body gjson.Result, vault vault, wording Wording) *problem

	// answer writes the answer, as a stream if the request asks for one.
	answer(exchange *exchange)

	// problem returns the body of an error.
	problem(refused problem) any
}

// exchange is one call on its way through the provider.
type exchange struct {
	provider *provider
	request  *http.Request
	writer   http.ResponseWriter
	body     gjson.Result
	behavior Behavior
	tokens   tokens
	reply    reply
	events   events
}

// generate handles the calls that run a model.
func generate(format format) func(*provider, http.ResponseWriter, *http.Request) {
	return func(provider *provider, plain http.ResponseWriter, request *http.Request) {
		body, writer, readable := provider.receive(plain, request, format.name())
		if !readable {
			writeJSON(writer, http.StatusBadRequest, format.problem(problem{status: http.StatusBadRequest, code: "invalid_json", message: "The body is not a JSON object."}))

			return
		}

		behavior := provider.nextBehavior()
		if behavior.Fault == FaultHang {
			<-request.Context().Done()

			return
		}

		if behavior.Status != 0 {
			if behavior.Status == http.StatusTooManyRequests && behavior.RetryAfterSeconds >= 0 {
				writer.Header().Set("Retry-After", strconv.Itoa(behavior.RetryAfterSeconds))
			}

			writeJSON(writer, behavior.Status, format.problem(forced(behavior.Status)))

			return
		}

		if refused := provider.refuses(format, body, behavior); refused != nil {
			writeJSON(writer, refused.status, format.problem(*refused))

			return
		}

		usage, reserved, admitted := provider.admit(format, body, behavior)
		if !admitted {
			writeJSON(writer, http.StatusTooManyRequests, format.problem(problem{
				status: http.StatusTooManyRequests, code: codeOf(http.StatusTooManyRequests),
				message: "Too many tokens, please wait before trying again.",
			}))

			return
		}

		exchange := &exchange{provider: provider, request: request, writer: writer, body: body, behavior: behavior, tokens: usage}
		exchange.events.exchange = exchange
		exchange.reply = exchange.plan(format.conversation(body, provider.vault))

		// Also when the stream breaks off.
		defer func() { provider.settle(reserved, usage, exchange.sentTokens()) }()

		format.answer(exchange)
	}
}

// refuses returns what is wrong with a request, or nil.
func (provider *provider) refuses(format format, body gjson.Result, behavior Behavior) *problem {
	if refused := format.unreadable(body, provider.vault, behavior.EncryptedError); refused != nil {
		return refused
	}

	return particular(provider.name, format.name(), body)
}

// receive reads and remembers a call.
func (provider *provider) receive(writer http.ResponseWriter, request *http.Request, format string) (gjson.Result, http.ResponseWriter, bool) {
	writer.Header().Set("Request-Id", "req_mock_"+rand.Text()[:8])

	raw, readErr := io.ReadAll(request.Body)
	body := gjson.ParseBytes(raw)
	readable := readErr == nil && scan.Valid(raw) && body.IsObject()

	received := newReceived(request, format, raw, provider.clock())
	if readable {
		received.describe(body)
	}

	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	provider.calls.add(received)

	return body, &recorder{ResponseWriter: writer, provider: provider, received: received}, readable
}

func (provider *provider) nextBehavior() Behavior {
	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	var now Behavior
	now, provider.behavior = provider.behavior.next()

	return now
}

// admit counts the input and reserves the quota. The input of a call that was
// refused is not cached.
func (provider *provider) admit(format format, body gjson.Result, behavior Behavior) (tokens, *reservation, bool) {
	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	usage, remember := provider.cache.measure(format, body, behavior.FixedUsage)

	reserved, admitted := provider.quota.reserve(provider.clock(), usage.fresh(), maxOutput(body))
	if admitted {
		remember()
	}

	return usage, reserved, admitted
}

func (provider *provider) settle(reserved *reservation, usage tokens, output int) {
	provider.mutex.Lock()
	defer provider.mutex.Unlock()

	provider.quota.settle(reserved, usage.fresh(), output)
}

// maxOutput reads the limit under the name any format gives it.
func maxOutput(body gjson.Result) int {
	return int(cmp.Or(body.Get("max_tokens").Int(), body.Get("max_output_tokens").Int(), body.Get("max_completion_tokens").Int()))
}

// streams reports whether the client asked for a stream.
func (exchange *exchange) streams() bool {
	return exchange.body.Get("stream").Bool()
}

// whole sends an answer that isn't streamed.
func (exchange *exchange) whole(format format, answer any) {
	switch exchange.behavior.Fault {
	case FaultError:
		writeJSON(exchange.writer, http.StatusInternalServerError, format.problem(forced(http.StatusInternalServerError)))
	case FaultBreak:
		exchange.writer.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(exchange.writer, `{"id":`)
		_ = http.NewResponseController(exchange.writer).Flush()

		panic(http.ErrAbortHandler) // This is how net/http closes a connection early.
	case FaultHang, "":
		exchange.events.finished = true
		writeJSON(exchange.writer, http.StatusOK, answer)
	}
}

// sentTokens is the output so far.
func (exchange *exchange) sentTokens() int {
	if exchange.events.finished {
		return exchange.reply.tokens()
	}

	return exchange.events.sent * TokensPerChunk
}

// id returns a new ID.
func id(prefix string) string {
	return prefix + "mock_" + rand.Text()[:16]
}
