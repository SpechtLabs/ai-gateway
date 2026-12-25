package endpoint

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

// parked is a call to an older server that waits for a person's answer
// after the request it came in has ended.
type parked struct {
	src    *source
	server Server
	key    string
	call   upstream.Call
	user   string
	nonce  string

	// asked is the ID of the server's question, and calling the ID of
	// the call it belongs to.
	asked   json.RawMessage
	calling json.RawMessage
}

// step is what a parked call did after it got an answer, on its way to
// the replica the client waits at.
type step struct {
	// Kind is `final` with the server's answer, `asked` with its next
	// question, or `lost`.
	Kind    string      `json:"kind"`
	Message rpc.Message `json:"message"`
}

const (
	stepFinal = "final"
	stepAsked = "asked"
	stepLost  = "lost"
)

// parkedState returns what tells a parked call from all others, if the
// request continues one.
func parkedState(passing exchange) (string, bool) {
	if !passing.era.modern {
		return "", false
	}

	var params struct {
		State string `json:"requestState"`
	}

	_ = json.Unmarshal(passing.message.Params, &params)

	return strings.CutPrefix(params.State, parkPrefix)
}

// park ends the client's request with the server's question and keeps the
// call open for the answer. It reports false if the call can't be kept.
func (told *talk) park(src *source, asked rpc.Message) bool {
	handler, user := told.handler, told.passing.principal.ID

	if handler.parked.Add(1) > maxParked {
		handler.parked.Add(-1)

		return false
	}

	if _, keepErr := handler.kept.PutNew(told.request.Context(), parkedKey(user, told.nonce), []byte(told.passing.key), handler.lease); keepErr != nil {
		handler.parked.Add(-1)

		return false
	}

	held := parked{src: src, server: told.passing.server, key: told.passing.key, call: told.call, user: user, nonce: told.nonce, asked: asked.ID, calling: told.passing.message.ID}

	// It is among the requests under way before the client hears of it,
	// so that no stop of an administrator comes too early to end it.
	parent := context.WithoutCancel(told.request.Context())
	ctx, cancel := context.WithCancel(parent)
	leave := handler.enter(&opening{user: user, server: held.key, at: handler.clock(), cancel: cancel})

	// It ends when the answer has come and the server is done, or when
	// the person's time is over.
	go handler.hold(parent, ctx, leave, held)

	body := rpc.Result(told.passing.message.ID, asksFor(asked, told.nonce))
	if !told.streaming {
		write(told.writer, http.StatusOK, body)

		return true
	}

	told.send(body)

	return true
}

// hold waits for the answers to a parked call's questions and tells the
// replica the client waits at what the server did with each. An
// administrator's stop ends it like a request under way: that cancels
// ctx, and what has to be said after it is said with parent. leave takes
// the call from the requests under way.
func (handler *Handler) hold(parent, ctx context.Context, leave func(), held parked) {
	// The stream ends with the call, whoever ends it.
	context.AfterFunc(ctx, held.src.close)

	// It ends with ctx.
	go handler.alive(ctx, parkedKey(held.user, held.nonce))

	defer handler.parked.Add(-1)
	defer leave()

	for {
		given, came := handler.await(ctx, givenKey(held.user, held.nonce))
		if !came {
			// The call is forgotten before the server hears that it is
			// over, so that an answer that comes now is told so.
			_, _ = handler.kept.Take(parent, parkedKey(held.user, held.nonce), true)
			handler.tell(parent, held.server, held.call, giveUp(held.calling))

			return
		}

		answers := map[string]json.RawMessage{}
		_ = json.Unmarshal(given, &answers)

		answer := answers[parkedInput]
		if answer == nil {
			answer = json.RawMessage(canceled)
		}

		handler.tell(ctx, held.server, held.call, rpc.Result(held.asked, answer))

		next := handler.drain(ctx, held)

		if next.Kind != stepAsked {
			// The call is over before anybody hears how it ended, so
			// that nothing can be handed to it anymore.
			_, _ = handler.kept.Take(parent, parkedKey(held.user, held.nonce), true)
		}

		// A kind and a message always encode.
		encoded, _ := json.Marshal(next)
		_ = handler.mail.Post(ctx, nextKey(held.user, held.nonce), encoded, handler.patience)

		if next.Kind != stepAsked {
			return
		}

		held.asked = next.Message.ID
	}
}

// alive keeps the note that says a parked call is still held. It is kept
// for a short time only, so that a client doesn't wait for a call whose
// replica is gone.
func (handler *Handler) alive(ctx context.Context, key string) {
	ticker := time.NewTicker(handler.lease / 3) //nolint:golint-sl,nolintlint // a pause between two signs of life
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			_ = handler.kept.Extend(ctx, key, handler.lease)
		case <-ctx.Done():
			return
		}
	}
}

// drain reads on in a parked call's stream until the server answers or
// asks again. Nobody listens for what comes in between. The call's
// timeout ends the stream, and the wait with it.
func (handler *Handler) drain(ctx context.Context, held parked) step {
	for next := range held.src.events {
		got, decided := handler.sort(ctx, held.server, held.call, next)

		switch {
		case !decided:
		case got.kind == outcomeAsked:
			return step{Kind: stepAsked, Message: got.message}
		default:
			return step{Kind: stepFinal, Message: got.message}
		}
	}

	return step{Kind: stepLost}
}

// await waits for a message at the key for as long as a person has.
func (handler *Handler) await(ctx context.Context, key string) ([]byte, bool) {
	deadline := time.NewTimer(handler.patience) //nolint:golint-sl,nolintlint // how long a person has to answer, which the test sets
	defer deadline.Stop()

	poll := time.NewTicker(handler.poll) //nolint:golint-sl,nolintlint // a pause between two looks for the answer
	defer poll.Stop()

	for {
		select {
		case <-poll.C:
			if mail, pickErr := handler.mail.Pick(ctx, key); pickErr == nil && mail != nil {
				return mail, true
			}
		case <-deadline.C:
			return nil, false
		case <-ctx.Done():
			return nil, false
		}
	}
}

// resume continues a parked call with the person's answer: it hands the
// answer to the replica that keeps the call, and waits for what the
// server does with it.
func (handler *Handler) resume(writer http.ResponseWriter, request *http.Request, passing exchange, nonce string) int {
	ctx, user := request.Context(), passing.principal.ID

	// The call was parked for this person at this server, or not at all.
	if kept, takeErr := handler.kept.Take(ctx, parkedKey(user, nonce), false); takeErr != nil || string(kept) != passing.key {
		return unavailable(writer, passing.message.ID, humane.New("The MCP server "+passing.key+" no longer waits for this answer.",
			"Call the tool again, and answer its question within "+minutes(handler.patience)+"."))
	}

	var params struct {
		Responses json.RawMessage `json:"inputResponses"`
	}

	_ = json.Unmarshal(passing.message.Params, &params)

	if params.Responses == nil {
		params.Responses = json.RawMessage(`{}`)
	}

	if len(params.Responses) > maxGiven {
		return unavailable(writer, passing.message.ID, humane.New("The answer is larger than the gateway passes on.", "Answer with less."))
	}

	if postErr := handler.mail.Post(ctx, givenKey(user, nonce), params.Responses, handler.patience); postErr != nil {
		return unavailable(writer, passing.message.ID, humane.New("The gateway could not pass your answer on.", "Try again in a moment."))
	}

	told := handler.talk(writer, request, passing, upstream.Call{})
	told.nonce = nonce
	told.stream()

	next, came := told.next(nonce)

	switch {
	case ctx.Err() != nil:
	case !came:
		told.fail(humane.New("The MCP server "+passing.key+" didn't go on after your answer.", "Call the tool again."))
	case next.Kind == stepAsked:
		told.send(rpc.Result(passing.message.ID, asksFor(next.Message, nonce)))
	case next.Kind == stepFinal:
		// The ID is this request's, not the one the call came with.
		told.rounds++
		told.finish(outcome{kind: outcomeFinal, message: next.Message})
	default:
		told.fail(humane.New("The MCP server "+passing.key+" ended the call without an answer.", "Call the tool again."))
	}

	return http.StatusOK
}

// minutes says how long a person has.
func minutes(wait time.Duration) string {
	if wait < 2*time.Minute {
		return wait.String()
	}

	return strconv.Itoa(int(wait.Minutes())) + " minutes"
}

// next waits for what a parked call does with an answer. A call whose
// replica is gone is lost, and the client hears that at once.
func (told *talk) next(nonce string) (step, bool) {
	watched := &watch{told: told, nonce: nonce}
	came := told.wait(watched.look)

	return watched.next, came
}

// watch looks for the next step of a parked call.
type watch struct {
	told  *talk
	nonce string
	looks int
	next  step

	// gone counts the looks since the call was found to be held nowhere.
	gone int
}

// look reports whether the next step has come, or never will.
func (watched *watch) look() bool {
	handler, ctx, user := watched.told.handler, watched.told.request.Context(), watched.told.passing.principal.ID

	mail, _ := handler.mail.Pick(ctx, nextKey(user, watched.nonce))
	if mail != nil {
		return json.Unmarshal(mail, &watched.next) == nil
	}

	// A call that is held nowhere says how it ended right after it stops
	// being held. If that doesn't come, its replica is gone.
	if watched.gone > 0 {
		watched.gone++
		watched.next = step{Kind: stepLost}

		return watched.gone > aliveEvery
	}

	// Every so often: is the call still held somewhere?
	if watched.looks++; watched.looks%aliveEvery != 0 {
		return false
	}

	if held, takeErr := handler.kept.Take(ctx, parkedKey(user, watched.nonce), false); takeErr == nil && held == nil {
		watched.gone = 1
	}

	return false
}
