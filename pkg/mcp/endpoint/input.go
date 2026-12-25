package endpoint

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// A server may ask a person something in the middle of a call. The
// revision without sessions does that in the answer: the client gets a
// result that says what is needed, and sends the call again with it. The
// older revisions do it with a request of the server on the call's stream,
// which the client answers in a request of its own. That one may reach
// another replica.
//
// The gateway converts between the two, in whichever pairing a client and
// a server come:
//
//   - An older client and a modern server: the gateway puts the questions
//     on the client's stream, waits for the answers and sends the call
//     again itself.
//   - An older client and an older server: the question goes on with an ID
//     of the gateway's, so that the answer finds the call from any replica
//     and any address.
//   - A modern client and an older server: the call is parked. The client
//     gets the question as a result, and the replica that got the call
//     keeps it open. The client's next request, on any replica, hands the
//     answer over and waits for what the call does next.
//   - A modern client and a modern server need nothing.

const (
	// askPrefix starts the IDs of the questions the gateway puts to a
	// client of an older revision.
	askPrefix = "aigw-in."

	// parkPrefix starts the state a client of the modern revision sends
	// back to continue a parked call.
	parkPrefix = "aigw-park."

	// inputWait is how long a person has to answer.
	inputWait = 5 * time.Minute

	// inputPoll is how often a waiting call looks for the answer.
	inputPoll = 150 * time.Millisecond

	// maxRounds is how often a modern server may ask within one call of
	// an older client.
	maxRounds = 8

	// parkLease is how long the note that a parked call is held stays
	// without a sign of life from the replica that holds it.
	parkLease = 30 * time.Second

	// aliveEvery is how many looks for a parked call's next step pass
	// between two looks for the call itself.
	aliveEvery = 8

	// maxParked is how many calls one replica holds for an answer. Each
	// keeps a connection to its server open.
	maxParked = 1024

	// maxGiven bounds what a person's answers may weigh on their way
	// through Redis. A form has a few fields.
	maxGiven = 256 << 10

	// parkedInput is the key of the one question of a parked call.
	parkedInput = "input"

	resultInput = "input_required"

	fieldResultType = "resultType"
	fieldResponses  = "inputResponses"
	fieldState      = "requestState"

	// canceled is the answer for a question nobody could be asked.
	canceled = `{"action":"cancel"}`
)

// WithInput lets servers ask a person in the middle of a call. The
// mailbox carries the answers between replicas, and kept says which calls
// still wait for one. Without it the gateway tells every server that the
// client can't be asked.
func WithInput(mail state.Mailbox, kept state.Shared) Option {
	return func(handler *Handler) { handler.mail, handler.kept = mail, kept }
}

// WithInputWait sets how long a person has to answer, and how often a
// waiting call looks for the answer.
func WithInputWait(wait, poll time.Duration) Option {
	return func(handler *Handler) {
		handler.patience, handler.poll, handler.lease = wait, poll, max(wait/2, 20*poll)
	}
}

// input returns what the gateway passes on of what a client can show.
func (handler *Handler) input(shown rpc.Input) rpc.Input {
	if handler.mail == nil || handler.kept == nil {
		return 0
	}

	return shown
}

func (handler *Handler) inputOf(capabilities json.RawMessage) rpc.Input {
	return handler.input(rpc.InputOf(capabilities))
}

// converses reports whether the server may ask something in the middle of
// this request.
func converses(passing exchange) bool {
	if passing.era.input == 0 || !passing.message.IsRequest() {
		return false
	}

	switch passing.message.Method {
	case rpc.MethodToolsCall, rpc.MethodPromptsGet, rpc.MethodResourcesRead:
		return true
	default:
		return false
	}
}

// mailKey is where the answers for one call are left. It names no person,
// and only the person the call belongs to arrives at it.
func mailKey(user, nonce string) string {
	digest := sha256.Sum256([]byte(user + "\x00" + nonce))

	return hex.EncodeToString(digest[:16])
}

func askKey(user, nonce string) string    { return "mcp:ask:" + mailKey(user, nonce) }
func askingKey(user, nonce string) string { return "mcp:asking:" + mailKey(user, nonce) }
func parkedKey(user, nonce string) string { return "mcp:parked:" + mailKey(user, nonce) }
func givenKey(user, nonce string) string  { return "mcp:given:" + mailKey(user, nonce) }
func nextKey(user, nonce string) string   { return "mcp:next:" + mailKey(user, nonce) }

// reply is a client's answer to one question, on its way to the replica
// that asked.
type reply struct {
	Number int             `json:"n"`
	Result json.RawMessage `json:"result,omitempty"`
	Failed bool            `json:"failed,omitempty"`
}

// answered takes a client's answer to a question of the gateway and
// leaves it for the replica that asked. It reports false for any other
// message.
func (handler *Handler) answered(request *http.Request, passing exchange) bool {
	rest, ours := strings.CutPrefix(rpc.Text(passing.message.ID), askPrefix)
	if !ours || !passing.message.IsResponse() || handler.mail == nil {
		return false
	}

	nonce, number, _ := strings.Cut(rest, ".")
	count, _ := strconv.Atoi(number)
	ctx, user := request.Context(), passing.principal.ID

	// Only what a call waits for is kept, and only as much as a form
	// holds: anything else would be a way to fill Redis.
	if waits, takeErr := handler.kept.Take(ctx, askingKey(user, nonce), false); takeErr != nil || waits == nil {
		return true
	}

	if len(passing.message.Result) > maxGiven {
		passing.message.Result, passing.message.Error = nil, &rpc.Error{}
	}

	// A number and raw JSON always encode.
	encoded, _ := json.Marshal(reply{Number: count, Result: passing.message.Result, Failed: passing.message.Error != nil})

	// An answer that can't be left is one that never came: the call
	// that waits for it says so when its time is over.
	_ = handler.mail.Post(ctx, askKey(user, nonce), encoded, handler.patience)

	return true
}

// outcome is where reading a server's answer stopped.
type outcome struct {
	kind outcomeKind

	// message is the server's answer, or its question.
	message rpc.Message

	// raw is the answer as it came, status its HTTP status, and event
	// is true if it came as an event of a stream.
	raw    []byte
	status int
	event  bool

	// problem says why an answer can't be used.
	problem humane.Error
}

type outcomeKind int

const (
	// outcomeLost is a stream that ended without an answer.
	outcomeLost outcomeKind = iota

	// outcomeFinal is the answer to the call.
	outcomeFinal

	// outcomeAsked is a question of an older server.
	outcomeAsked

	// outcomeGone is a client that left.
	outcomeGone
)

// talk is one call whose server may ask something.
type talk struct {
	handler *Handler
	writer  http.ResponseWriter
	out     *http.ResponseController
	request *http.Request
	passing exchange
	call    upstream.Call

	// nonce tells this call's questions from all others.
	nonce string

	// streaming is true once the answer to the client is a stream.
	streaming bool

	// sent counts the questions put to the client, and rounds how often
	// the call went to the server again.
	sent, rounds int
}

func (handler *Handler) talk(writer http.ResponseWriter, request *http.Request, passing exchange, call upstream.Call) *talk {
	raw := make([]byte, 16)

	// crypto/rand doesn't fail on the systems Go supports.
	_, _ = rand.Read(raw)

	return &talk{
		handler: handler, writer: writer, out: http.NewResponseController(writer), request: request, passing: passing, call: call,
		nonce: hex.EncodeToString(raw),
	}
}

// open turns a server's answer into something to read message by message.
func (told *talk) open(answer *http.Response) *source {
	kind, _, _ := mime.ParseMediaType(answer.Header.Get("Content-Type"))
	if answer.StatusCode == http.StatusOK && kind == eventStream {
		return follow(answer.Body)
	}

	defer func() { _ = answer.Body.Close() }()

	content, problem := oneMessage(told.passing, answer)
	message, _ := rpc.Parse(bytes.TrimSpace(content))

	return &source{body: answer.Body, stop: make(chan struct{}), single: &outcome{
		kind: outcomeFinal, message: message, raw: content, status: answer.StatusCode, problem: problem,
	}}
}

// converse passes a call on whose server may ask something, and the
// questions and answers with it.
func (handler *Handler) converse(writer http.ResponseWriter, request *http.Request, passing exchange, call upstream.Call, answer *http.Response) int {
	told := handler.talk(writer, request, passing, call)
	src := told.open(answer)

	for {
		got := told.read(src)

		switch {
		case got.kind == outcomeAsked && passing.era.modern:
			if told.park(src, got.message) {
				return http.StatusOK
			}

			// Nothing to park it with: the server hears that nobody
			// can be asked, and the call goes on.
			handler.tell(request.Context(), passing.server, call, rpc.Result(got.message.ID, json.RawMessage(canceled)))

			continue
		case got.kind == outcomeAsked:
			if !told.relay(got.message) {
				src.close()

				return http.StatusOK
			}

			continue
		case got.kind != outcomeFinal:
			src.close()

			return http.StatusOK
		}

		src.close()

		again, status := told.settle(got)
		if again == nil {
			return status
		}

		src = again
	}
}

// read follows the server's answer until something has to be decided.
// What needs no decision goes to the client as it comes.
func (told *talk) read(src *source) outcome {
	if src.single != nil {
		got := *src.single
		src.single = nil

		return got
	}

	told.stream()

	ticker := time.NewTicker(told.handler.beat) //nolint:golint-sl,nolintlint // a pause between two comment lines. Nothing depends on when it ends.
	defer ticker.Stop()

	for {
		select {
		case next, open := <-src.events:
			if !open {
				return outcome{kind: outcomeLost}
			}

			ticker.Reset(told.handler.beat)

			if got, decided := told.sort(next); decided {
				return got
			}
		case <-ticker.C:
			told.write(beat)
		case <-told.request.Context().Done():
			if told.passing.opening.ended() {
				told.send(rpc.Failure(told.passing.message.ID, rpc.Error{Code: rpc.CodeInvalidRequest, Message: endedText}))
			}

			return outcome{kind: outcomeGone}
		}
	}
}

// sort decides about one event of the server's stream.
func (told *talk) sort(next event) (outcome, bool) {
	got, decided := told.handler.sort(told.request.Context(), told.passing.server, told.call, next)
	if !decided && (!next.isMessage || next.message.IsNotification()) {
		told.write(next.raw)
	}

	return got, decided
}

// sort is what a call does with an event whether or not a client still
// listens: an answer and a question are for the caller to decide about,
// and anything else a server asks is answered here.
func (handler *Handler) sort(ctx context.Context, server Server, call upstream.Call, next event) (outcome, bool) {
	message := next.message

	switch {
	case !next.isMessage, message.IsNotification():
		return outcome{}, false
	case message.IsResponse():
		return outcome{kind: outcomeFinal, message: message, raw: next.raw, status: http.StatusOK, event: true}, true
	case message.Method == rpc.MethodElicit:
		return outcome{kind: outcomeAsked, message: message}, true
	case message.Method == rpc.MethodPing:
		handler.tell(ctx, server, call, rpc.Result(message.ID, json.RawMessage(`{}`)))
	default:
		// Sampling and roots, which the gateway offers to no server.
		handler.tell(ctx, server, call, rpc.Failure(message.ID, rpc.Error{Code: rpc.CodeNoMethod, Message: "This client doesn't offer " + message.Method + "."}))
	}

	return outcome{}, false
}

// tell sends the server a message that belongs to a call under way.
func (handler *Handler) tell(ctx context.Context, server Server, call upstream.Call, body []byte) {
	call.Message, _ = rpc.Parse(body)
	call.Body, call.Detached = body, false

	// A server that doesn't get it finds out when the call ends.
	if answer, sendErr := server.Client.Send(ctx, call); sendErr == nil {
		_ = answer.Body.Close()
	}
}

// relay puts a question of an older server to an older client and gives
// the server the answer. It reports false if there is none.
func (told *talk) relay(asked rpc.Message) bool {
	// Raw JSON always encodes.
	one, _ := json.Marshal(map[string]any{"method": asked.Method, "params": asked.Params})

	answers, got := told.ask(map[string]json.RawMessage{parkedInput: one})
	if !got {
		told.handler.tell(context.WithoutCancel(told.request.Context()), told.passing.server, told.call, giveUp(told.passing.message.ID))

		return false
	}

	told.handler.tell(told.request.Context(), told.passing.server, told.call, rpc.Result(asked.ID, answers[parkedInput]))

	return true
}

// giveUp tells an older server that nobody waits for a call anymore.
func giveUp(id json.RawMessage) []byte {
	// Raw JSON and a string always encode.
	params, _ := json.Marshal(map[string]any{"requestId": id, "reason": "Nobody answered the question."})
	encoded, _ := json.Marshal(rpc.Message{Version: rpc.Version, Method: rpc.MethodCancelled, Params: params})

	return encoded
}

// needed reads what a result asks for, if it asks for something.
func needed(message rpc.Message) (map[string]json.RawMessage, json.RawMessage, bool) {
	if message.Error != nil || !bytes.Contains(message.Result, []byte(resultInput)) {
		return nil, nil, false
	}

	var result struct {
		Type     string                     `json:"resultType"`
		Requests map[string]json.RawMessage `json:"inputRequests"`
		State    json.RawMessage            `json:"requestState"`
	}

	if decodeErr := json.Unmarshal(message.Result, &result); decodeErr != nil || result.Type != resultInput {
		return nil, nil, false
	}

	return result.Requests, result.State, true
}

// settle ends the call with the server's answer, unless the answer is a
// modern server's question for an older client. Then it returns the
// server's next answer.
func (told *talk) settle(got outcome) (*source, int) {
	if got.problem != nil {
		return nil, told.fail(got.problem)
	}

	requests, kept, asks := needed(got.message)
	if !asks || told.passing.era.modern {
		return nil, told.finish(got)
	}

	if told.rounds >= maxRounds {
		return nil, told.fail(humane.New("The MCP server "+told.passing.key+" keeps asking instead of answering.", "Call the tool again."))
	}

	answers, given := told.ask(requests)
	if !given {
		return nil, http.StatusOK
	}

	again, sendErr := told.again(answers, kept)
	if sendErr != nil {
		return nil, told.fail(sendErr)
	}

	return again, http.StatusOK
}

// again sends the call once more, with what the person answered.
func (told *talk) again(answers map[string]json.RawMessage, kept json.RawMessage) (*source, humane.Error) {
	fields := map[string]json.RawMessage{}
	_ = json.Unmarshal(told.passing.message.Params, &fields)

	// Raw JSON always encodes.
	fields[fieldResponses], _ = json.Marshal(answers)

	delete(fields, fieldState)

	if kept != nil {
		fields[fieldState] = kept
	}

	told.rounds++

	message := told.passing.message
	message.Params, _ = json.Marshal(fields)
	message.ID = json.RawMessage(`"aigw-again-` + strconv.Itoa(told.rounds) + `"`)

	call := told.call
	call.Message = message
	call.Body, _ = json.Marshal(message)

	answer, sendErr := told.passing.server.Client.Send(told.request.Context(), call)
	if sendErr != nil {
		return nil, sendErr
	}

	return told.open(answer), nil
}

// ask puts the questions on the client's stream and waits for the
// answers. It reports false if the client left, or if nobody answered in
// time, which it has told the client then.
func (told *talk) ask(requests map[string]json.RawMessage) (map[string]json.RawMessage, bool) {
	told.stream()

	user := told.passing.principal.ID
	key := askKey(user, told.nonce)

	// Without the note that this call waits, no answer is kept.
	if _, noteErr := told.handler.kept.PutNew(told.request.Context(), askingKey(user, told.nonce), []byte("1"), told.handler.patience); noteErr != nil {
		told.fail(humane.New("The gateway can't pass on what the MCP server "+told.passing.key+" asks right now.", "Try again in a moment."))

		return nil, false
	}

	defer func() {
		_, _ = told.handler.kept.Take(context.WithoutCancel(told.request.Context()), askingKey(user, told.nonce), true)
	}()

	waiting, answers := map[int]string{}, map[string]json.RawMessage{}

	for _, name := range slices.Sorted(maps.Keys(requests)) {
		var asked struct {
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}

		_ = json.Unmarshal(requests[name], &asked)

		told.sent++
		waiting[told.sent] = name

		// Strings and raw JSON always encode.
		id, _ := json.Marshal(askPrefix + told.nonce + "." + strconv.Itoa(told.sent))
		encoded, _ := json.Marshal(rpc.Message{Version: rpc.Version, ID: id, Method: asked.Method, Params: asked.Params})

		told.send(encoded)
	}

	if !told.wait(func() bool { return told.collect(key, waiting, answers) }) {
		if told.request.Context().Err() == nil {
			told.fail(humane.New("Nobody answered what the MCP server "+told.passing.key+" asked.",
				"Call the tool again, and answer the question your client shows within "+minutes(told.handler.patience)+"."))
		}

		return nil, false
	}

	return answers, true
}

// collect takes the answers that have come and reports whether none is
// missing.
func (told *talk) collect(key string, waiting map[int]string, answers map[string]json.RawMessage) bool {
	for len(waiting) > 0 {
		mail, pickErr := told.handler.mail.Pick(told.request.Context(), key)
		if pickErr != nil || mail == nil {
			return false
		}

		var given reply

		_ = json.Unmarshal(mail, &given)

		name, asked := waiting[given.Number]
		if !asked {
			continue
		}

		delete(waiting, given.Number)

		answers[name] = given.Result
		if given.Failed || given.Result == nil {
			answers[name] = json.RawMessage(canceled)
		}
	}

	return true
}

// wait keeps the client's stream alive until done reports true. It
// reports false if the client left, or if the time a person has is over.
func (told *talk) wait(done func() bool) bool {
	handler := told.handler

	deadline := time.NewTimer(handler.patience) //nolint:golint-sl,nolintlint // how long a person has to answer, which the test sets
	defer deadline.Stop()

	poll := time.NewTicker(handler.poll) //nolint:golint-sl,nolintlint // a pause between two looks for the answer
	defer poll.Stop()

	alive := time.NewTicker(handler.beat) //nolint:golint-sl,nolintlint // a pause between two comment lines
	defer alive.Stop()

	for {
		select {
		case <-poll.C:
			if done() {
				return true
			}
		case <-alive.C:
			told.write(beat)
		case <-deadline.C:
			return false
		case <-told.request.Context().Done():
			return false
		}
	}
}

// stream starts the answer to the client as a stream.
func (told *talk) stream() {
	if told.streaming {
		return
	}

	told.streaming = true

	told.writer.Header().Set("Content-Type", eventStream)
	told.writer.Header().Set("Cache-Control", "no-cache")
	told.writer.Header().Set("X-Accel-Buffering", "no")
	told.writer.WriteHeader(http.StatusOK)

	_ = told.out.Flush()
}

// write puts bytes on the client's stream.
func (told *talk) write(raw []byte) {
	_, _ = told.writer.Write(raw) //nolint:gosec // G705: an event stream of JSON messages for an MCP client, which no browser renders
	_ = told.out.Flush()
}

// send puts a message on the client's stream.
func (told *talk) send(message []byte) {
	told.write(append(append([]byte("event: message\ndata: "), message...), "\n\n"...))
}

// fail ends the call with a problem.
func (told *talk) fail(problem humane.Error) int {
	if !told.streaming {
		return told.handler.failed(told.writer, told.passing, problem)
	}

	text := strings.Join(append([]string{problem.Error()}, problem.Advice()...), " ")
	told.send(rpc.Failure(told.passing.message.ID, rpc.Error{Code: rpc.CodeInternal, Message: text}))

	return http.StatusOK
}

// finish ends the call with the server's answer.
func (told *talk) finish(got outcome) int {
	body, changed := told.shape(got.message)

	switch {
	case !told.streaming && changed:
		write(told.writer, http.StatusOK, body)

		return http.StatusOK
	case !told.streaming:
		write(told.writer, got.status, got.raw)

		return got.status
	case changed || !got.event:
		told.send(body)
	default:
		told.write(got.raw)
	}

	return http.StatusOK
}

// shape returns the answer as the client has to get it, and whether that
// differs from what the server sent: the ID is the client's again after
// the gateway sent the call once more, and a modern client gets a link to
// open as a result that asks for input.
func (told *talk) shape(message rpc.Message) ([]byte, bool) {
	id := told.passing.message.ID

	if told.passing.era.modern && message.Error != nil && message.Error.Code == rpc.CodeURLRequired {
		if result, converted := linkRequired(message.Error.Data); converted {
			return rpc.Result(id, result), true
		}
	}

	if message.Error != nil {
		return rpc.Failure(id, *message.Error), told.rounds > 0
	}

	return rpc.Result(id, message.Result), told.rounds > 0
}

// linkRequired turns the error of revision 2025-11-25 that names links a
// person has to open into the result the modern revision has for it.
func linkRequired(data json.RawMessage) (json.RawMessage, bool) {
	var named struct {
		Elicitations []json.RawMessage `json:"elicitations"`
	}

	if decodeErr := json.Unmarshal(data, &named); decodeErr != nil || len(named.Elicitations) == 0 {
		return nil, false
	}

	requests := map[string]any{}
	for number, params := range named.Elicitations {
		requests["link-"+strconv.Itoa(number+1)] = map[string]any{"method": rpc.MethodElicit, "params": params}
	}

	// Raw JSON always encodes.
	encoded, _ := json.Marshal(map[string]any{fieldResultType: resultInput, "inputRequests": requests})

	return encoded, true
}

// asksFor is the result that tells a modern client what a parked call
// needs.
func asksFor(asked rpc.Message, nonce string) json.RawMessage {
	// Raw JSON and strings always encode.
	encoded, _ := json.Marshal(map[string]any{
		fieldResultType: resultInput,
		"inputRequests": map[string]any{parkedInput: map[string]any{"method": asked.Method, "params": asked.Params}},
		fieldState:      parkPrefix + nonce,
	})

	return encoded
}
