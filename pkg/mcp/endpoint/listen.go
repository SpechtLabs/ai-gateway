package endpoint

import (
	"encoding/json"
	"net/http"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/change"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// A client hears that its tools changed on a stream it opens: with GET in
// the older revisions, with `subscriptions/listen` in the modern one. The
// gateway says so when it knows: a person signed in at a server or lost
// the sign-in, an administrator approved tools or took them back, a
// server was switched off or on. What a server says about its own list is
// not passed on.
//
// The news is a hint. A stream that misses it loses nothing: the client
// asks again when the lifetime of its list ends.

const (
	// maxListening is how many streams one person may hold open on a
	// replica. A client needs one per address.
	maxListening = 16

	// listenLifetime is how long a stream stays open. The client opens
	// the next one, and with it shows that its token still counts.
	listenLifetime = 15 * time.Minute

	// settle is how long the gateway waits after a change before it says
	// so. Changes come in bursts, such as when an administrator approves
	// the tools of several servers, and a client that asks at once would
	// ask again for each.
	settle = 200 * time.Millisecond

	notifyToolsChanged = "notifications/tools/list_changed"
	notifyAcknowledged = "notifications/subscriptions/acknowledged"

	// metaSubscription names the stream a notification belongs to.
	metaSubscription = "io.modelcontextprotocol/subscriptionId"

	fieldListChanged      = "listChanged"
	fieldToolsListChanged = "toolsListChanged"
)

// listener is one open stream.
type listener struct {
	user, server string

	// wake holds at most one piece of news: several changes in a row
	// are one reason to ask again.
	wake chan struct{}
}

// listeners are the streams open on this replica.
type listeners struct {
	mutex sync.Mutex
	next  uint64
	open  map[uint64]*listener

	// closing is closed when the replica drains.
	closing chan struct{}
	closed  sync.Once
}

// Changed tells the clients that listen on this replica that tools
// changed: those of one person or of everybody, at one server or at all
// of them, as far as the change says. It never blocks.
func (handler *Handler) Changed(changed change.Change) {
	table := &handler.hearing

	table.mutex.Lock()
	defer table.mutex.Unlock()

	for _, entry := range table.open {
		if changed.User != "" && changed.User != entry.user {
			continue
		}

		// The combined address has the tools of every server.
		if changed.Server != "" && entry.server != combinedKey && entry.server != changed.Server {
			continue
		}

		select {
		case entry.wake <- struct{}{}:
		default:
		}
	}
}

// Drain ends the streams of clients that listen, each with a word that
// it ended on purpose, so that a replica that shuts down doesn't wait for
// them. Call it when the replica stops taking requests.
func (handler *Handler) Drain() {
	handler.hearing.closed.Do(func() { close(handler.hearing.closing) })
}

// Listening returns how many clients listen on this replica.
func (handler *Handler) Listening() int {
	handler.hearing.mutex.Lock()
	defer handler.hearing.mutex.Unlock()

	return len(handler.hearing.open)
}

// hear adds a stream of the person. It reports false if they have as
// many as they may. Call the function it returns when the stream ends.
func (handler *Handler) hear(user, server string) (*listener, func(), bool) {
	table := &handler.hearing

	table.mutex.Lock()
	defer table.mutex.Unlock()

	held := 0

	for _, entry := range table.open {
		if entry.user == user {
			held++
		}
	}

	if held >= maxListening {
		return nil, nil, false
	}

	if table.open == nil {
		table.open = map[uint64]*listener{}
	}

	table.next++
	number := table.next
	entry := &listener{user: user, server: server, wake: make(chan struct{}, 1)}
	table.open[number] = entry

	return entry, func() {
		table.mutex.Lock()
		delete(table.open, number)
		table.mutex.Unlock()
	}, true
}

// attend answers the GET of the older revisions with a stream that says
// when the tools of the session's server changed.
func (handler *Handler) attend(writer http.ResponseWriter, request *http.Request, from caller) {
	held, valid := handler.sessionOf(request, from)
	if !valid || handler.stops.Ended(held.ID) {
		refuse(writer, http.StatusNotFound, nil, rpc.CodeInvalidRequest, humane.New("The stream names no session this gateway knows.",
			"Send `initialize` first, and its `Mcp-Session-Id` with the GET."))

		return
	}

	request, entry, done := handler.track(request, from, era{version: held.Version, session: held.ID})
	defer done()

	handler.listen(writer, request, exchange{caller: from, opening: entry}, nil)
}

// subscribe answers `subscriptions/listen` of the modern revision.
func (handler *Handler) subscribe(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	if !passing.message.IsRequest() {
		refuse(writer, http.StatusBadRequest, nil, rpc.CodeInvalidRequest, humane.New("`subscriptions/listen` came without an ID.",
			"Send it as a request: its ID names the stream."))

		return http.StatusBadRequest
	}

	var params struct {
		Notifications map[string]json.RawMessage `json:"notifications"`
	}

	// Params of another shape ask for nothing.
	_ = json.Unmarshal(passing.message.Params, &params)

	// The gateway has news of tools and of nothing else, and says so.
	return handler.listen(writer, request, passing, &granted{Tools: string(params.Notifications[fieldToolsListChanged]) == "true"})
}

// listen holds a stream open until the client leaves, an administrator
// ends it, the replica drains or its time is over. granted is what a
// client of the modern revision gets, and nil for an older one.
func (handler *Handler) listen(writer http.ResponseWriter, request *http.Request, passing exchange, agreed *granted) int {
	entry, leave, room := handler.hear(passing.principal.ID, passing.key)
	if !room {
		writer.Header().Set("Retry-After", "30")
		refuse(writer, http.StatusTooManyRequests, passing.message.ID, rpc.CodeInvalidRequest, humane.New("You have too many streams open that wait for news of tools.",
			"Close the ones you don't use. A client needs one for each address."))

		return http.StatusTooManyRequests
	}

	defer leave()

	header := writer.Header()
	header.Set("Content-Type", eventStream)
	header.Set("Cache-Control", "no-store")
	// A proxy that collects the answer would deliver the news when the
	// stream ends.
	header.Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)

	told := &news{writer: writer, out: http.NewResponseController(writer), subscription: passing.message.ID, modern: agreed != nil}

	if told.modern {
		told.notify(notifyAcknowledged, agreed)
	} else {
		told.write(beat)
	}

	wake := entry.wake
	if told.modern && !agreed.Tools {
		// It asked for nothing the gateway has, so it hears nothing.
		wake = nil
	}

	alive := time.NewTicker(handler.beat) //nolint:golint-sl,nolintlint // a pause between two comment lines. Nothing depends on when it ends.
	defer alive.Stop()

	over := time.NewTimer(handler.listening) //nolint:golint-sl,nolintlint // how long a stream stays open, which the test sets
	defer over.Stop()

	for {
		select {
		case <-request.Context().Done():
			if passing.opening.ended() {
				told.fail(endedText)
			}

			return http.StatusOK
		case <-handler.hearing.closing:
			told.end()

			return http.StatusOK
		case <-over.C:
			told.end()

			return http.StatusOK
		case <-wake:
			if !handler.settled(request, entry) {
				continue
			}

			told.notify(notifyToolsChanged, nil)
			alive.Reset(handler.beat)
		case <-alive.C:
			told.write(beat)
		}
	}
}

// settled waits until a burst of changes is over and takes what came of
// it meanwhile. It reports false if the client left or the replica
// drains, which the caller finds out by itself.
func (handler *Handler) settled(request *http.Request, entry *listener) bool {
	pause := time.NewTimer(settle) //nolint:golint-sl,nolintlint // a pause that collects a burst of changes. Nothing depends on when it ends.
	defer pause.Stop()

	select {
	case <-request.Context().Done():
		return false
	case <-handler.hearing.closing:
		return false
	case <-pause.C:
	}

	select {
	case <-entry.wake:
	default:
	}

	return true
}

// news writes what a stream says.
type news struct {
	writer http.ResponseWriter
	out    *http.ResponseController

	// subscription is the ID of the request that opened a stream of the
	// modern revision. Every message on the stream carries it.
	subscription json.RawMessage
	modern       bool
}

// write sends bytes now. A client that left is found out by its context.
func (told *news) write(payload []byte) {
	_, _ = told.writer.Write(payload)
	_ = told.out.Flush()
}

func (told *news) event(message []byte) {
	told.write(append(append([]byte("event: message\ndata: "), message...), "\n\n"...))
}

// granted is what the gateway agreed to say on a stream of the modern
// revision.
type granted struct {
	Tools bool `json:"toolsListChanged,omitempty"`
}

// notice is a notification on a stream.
type notice struct {
	Version string        `json:"jsonrpc"`
	Method  string        `json:"method"`
	Params  *noticeParams `json:"params,omitempty"`
}

type noticeParams struct {
	Meta          map[string]json.RawMessage `json:"_meta"`
	Notifications *granted                   `json:"notifications,omitempty"`
}

// notify sends a notification. In the modern revision it carries the
// stream's ID, and the first one what the gateway agreed to.
func (told *news) notify(method string, agreed *granted) {
	message := notice{Version: rpc.Version, Method: method}

	if told.modern {
		message.Params = &noticeParams{Meta: map[string]json.RawMessage{metaSubscription: told.subscription}, Notifications: agreed}
	}

	// Strings and an ID that was decoded always encode.
	encoded, _ := json.Marshal(message)
	told.event(encoded)
}

// end says that the stream ends on purpose. The modern revision has a
// word for it, which tells the client to open the next one. An older
// client sees the stream close and opens the next one by itself.
func (told *news) end() {
	if !told.modern {
		return
	}

	encoded, _ := json.Marshal(map[string]any{fieldResultType: resultComplete, "_meta": map[string]any{metaSubscription: told.subscription}})
	told.event(rpc.Result(told.subscription, encoded))
}

// fail says why an administrator ended the stream, where the revision
// has a place for it.
func (told *news) fail(text string) {
	if told.modern {
		told.event(rpc.Failure(told.subscription, rpc.Error{Code: rpc.CodeInvalidRequest, Message: text}))
	}
}
