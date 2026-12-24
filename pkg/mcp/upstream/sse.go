package upstream

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// The older transport, "HTTP with SSE" of revision 2024-11-05: the client
// opens one stream with GET, the server names an address on it, the client
// posts its messages there, and every answer comes back on the stream.
// https://modelcontextprotocol.io/specification/2024-11-05/basic/transports#http-with-sse
//
// The gateway keeps one such stream per person, or per session of an older
// client, on the replica that got the request. Another replica opens its
// own. A stream nobody used for a while is closed.

const (
	// streamIdle is how long a stream stays open without a call.
	streamIdle = 10 * time.Minute

	// watchEvery is how often a stream looks whether it is still used.
	watchEvery = time.Minute

	// maxEvent bounds one event of the stream.
	maxEvent = 16 << 20

	eventEndpoint = "endpoint"
	eventStream   = "text/event-stream"

	// chunk is what the reader of a stream starts with.
	chunk = 32 << 10

	// maxStreamsEach is how many streams one person has at a server on
	// one replica. Every session of an older client opens one.
	maxStreamsEach = 16

	// maxAnswering is how many requests of a server the gateway answers
	// at the same time on one stream. More are left without an answer.
	maxAnswering = 4
)

// stream is one open stream to a server of the older transport.
type stream struct {
	facts  Facts
	cancel context.CancelFunc

	// done closes when the stream has ended, for whatever reason.
	done chan struct{}

	// answering bounds the answers to the server's own requests.
	answering chan struct{}

	// owner and user say whose stream it is, once it is among the
	// client's streams.
	owner, user string

	mutex    sync.Mutex
	endpoint string
	waiting  map[string]chan rpc.Message
	next     uint64
	used     time.Time
}

// touch notes a call, and reports the time of the one before.
func (opened *stream) touch(now time.Time) {
	opened.mutex.Lock()
	opened.used = now
	opened.mutex.Unlock()
}

// lastUsed returns when the stream had its last call, and whose it is.
func (opened *stream) lastUsed() (time.Time, string) {
	opened.mutex.Lock()
	defer opened.mutex.Unlock()

	return opened.used, opened.user
}

func (opened *stream) idle(now time.Time) bool {
	opened.mutex.Lock()
	defer opened.mutex.Unlock()

	return len(opened.waiting) == 0 && now.Sub(opened.used) >= streamIdle
}

// expect makes room for the answer to a request and returns the ID the
// server gets. Two clients of one person may both count their requests
// from 1, so the gateway numbers them itself.
func (opened *stream) expect() (json.RawMessage, chan rpc.Message) {
	opened.mutex.Lock()
	defer opened.mutex.Unlock()

	opened.next++
	id := "aigw-" + strconv.FormatUint(opened.next, 10)
	answer := make(chan rpc.Message, 1)
	opened.waiting[id] = answer

	return quoted(id), answer
}

func (opened *stream) release(id json.RawMessage) {
	opened.mutex.Lock()
	delete(opened.waiting, rpc.Text(id))
	opened.mutex.Unlock()
}

// deliver hands an answer to whoever waits for it.
func (opened *stream) deliver(message rpc.Message) {
	opened.mutex.Lock()
	answer := opened.waiting[rpc.Text(message.ID)]
	delete(opened.waiting, rpc.Text(message.ID))
	opened.mutex.Unlock()

	if answer != nil {
		answer <- message
	}
}

func (opened *stream) ended() bool {
	select {
	case <-opened.done:
		return true
	default:
		return false
	}
}

// sendSSE passes a call on over the owner's stream and returns the answer
// as if the server had answered the request itself.
func (client *Client) sendSSE(ctx context.Context, call Call) (*http.Response, humane.Error) {
	opened, fresh, openErr := client.stream(ctx, call.Owner, call.User)
	if openErr != nil {
		return nil, openErr
	}

	answer, refused, sendErr := client.over(ctx, opened, call)
	if sendErr == nil || fresh || !refused || ctx.Err() != nil {
		return answer, sendErr
	}

	// The server closed or forgot a stream that was open before this
	// call, as a restart does, and didn't take the call. It gets a new
	// stream, once. A call the server took is never sent again: it may
	// have done what it does.
	// The old one goes at once: its reader may not have seen the end yet.
	opened.cancel()
	client.forgetStream(opened)

	if opened, _, openErr = client.stream(ctx, call.Owner, call.User); openErr != nil {
		return nil, openErr
	}

	answer, _, sendErr = client.over(ctx, opened, call)

	return answer, sendErr
}

// over sends one call over an open stream. With a failure it reports
// whether the server refused the message, which then never reached a
// tool.
func (client *Client) over(ctx context.Context, opened *stream, call Call) (*http.Response, bool, humane.Error) {
	// An answer of the client to a question of the server: the gateway
	// declared no capabilities, so the server had nothing to ask.
	if !call.Message.IsRequest() {
		if call.Message.IsNotification() {
			if refused, postErr := client.say(ctx, opened, call.Body, call.User, true); postErr != nil {
				return nil, refused, postErr
			}
		}

		return synthetic(http.StatusAccepted, nil), false, nil
	}

	answer, refused, askErr := client.ask(ctx, opened, call.Message, call.User)
	if askErr != nil {
		return nil, refused, askErr
	}

	answer.ID = call.Message.ID
	encoded, _ := json.Marshal(answer)

	return synthetic(http.StatusOK, encoded), false, nil
}

// synthetic is an answer in the shape of the newer transport.
func synthetic(status int, body []byte) *http.Response {
	header := http.Header{}
	if body != nil {
		header.Set("Content-Type", "application/json")
	}

	return &http.Response{StatusCode: status, Header: header, Body: io.NopCloser(bytes.NewReader(body))}
}

// ask posts a request and waits for its answer on the stream. With a
// failure it reports whether the server refused the request.
func (client *Client) ask(ctx context.Context, opened *stream, message rpc.Message, user string) (rpc.Message, bool, humane.Error) {
	if opened.ended() {
		return rpc.Message{}, true, humane.New("The MCP server "+client.name+" closed its stream.", "Try again.")
	}

	id, answer := opened.expect()
	message.ID, message.Version = id, "2.0"

	encoded, _ := json.Marshal(message)

	if refused, postErr := client.say(ctx, opened, encoded, user, true); postErr != nil {
		opened.release(id)

		return rpc.Message{}, refused, postErr
	}

	timeout := time.NewTimer(client.timeout) //nolint:golint-sl,nolintlint // The longest wait for one answer. Nothing else depends on when it ends.
	defer timeout.Stop()

	select {
	case got := <-answer:
		opened.touch(client.clock())

		return got, false, nil
	case <-opened.done:
		// The answer may have come right before the stream ended.
		select {
		case got := <-answer:
			return got, false, nil
		default:
		}

		return rpc.Message{}, false, humane.New("The MCP server "+client.name+" closed its stream before it answered.",
			"Look whether the tool did what you asked before you call it again.")
	case <-timeout.C:
		opened.release(id)
		client.giveUp(ctx, opened, id, user)

		return rpc.Message{}, false, humane.New("The MCP server "+client.name+" took longer than "+client.timeout.String()+" to answer.",
			"Try again.", "Ask an administrator to raise `mcp.servers."+client.name+".timeout` if the tool needs longer.")
	case <-ctx.Done():
		opened.release(id)
		client.giveUp(ctx, opened, id, user)

		return rpc.Message{}, false, humane.Wrap(ctx.Err(), "The call to the MCP server "+client.name+" was given up.", "Try again.")
	}
}

// giveUp tells the server that nobody waits for the answer any more.
func (client *Client) giveUp(ctx context.Context, opened *stream, id json.RawMessage, user string) {
	params, _ := json.Marshal(map[string]json.RawMessage{"requestId": id})
	encoded, _ := json.Marshal(rpc.Message{Version: "2.0", Method: rpc.MethodCancelled, Params: params})

	told, cancel := context.WithTimeout(context.WithoutCancel(ctx), setupTimeout)
	defer cancel()

	_, _ = client.say(told, opened, encoded, user, false)
}

// say posts one message to the address the server named. The server
// answers on the stream, so only the status of the POST counts. It
// reports whether the server refused the message with a status. A
// refused call means the server forgot the stream, which is closed then
// if closes says so: a refused cancellation or answer to the server's
// own request is no reason to end everybody else's calls.
func (client *Client) say(ctx context.Context, opened *stream, body []byte, user string, closes bool) (bool, humane.Error) {
	opened.mutex.Lock()
	endpoint := opened.endpoint
	opened.mutex.Unlock()

	header := http.Header{}
	header.Set("Content-Type", "application/json")

	answer, sendErr := client.doAt(ctx, setupTimeout, http.MethodPost, endpoint, body, header, user)
	if sendErr != nil {
		return false, sendErr
	}

	// The answer comes on the stream. What the server writes here is
	// not waited for: a server could keep it open for good.
	_ = answer.Body.Close()

	if answer.StatusCode >= http.StatusBadRequest {
		// A server that forgot the stream says so here.
		if closes {
			opened.cancel()
		}

		return true, client.unusable(answer.StatusCode)
	}

	return false, nil
}

// stream returns the owner's open stream, and opens one if there is none,
// which it reports.
func (client *Client) stream(ctx context.Context, owner, user string) (*stream, bool, humane.Error) {
	now := client.clock()

	client.mutex.Lock()
	opened := client.streams[owner]
	client.mutex.Unlock()

	if opened != nil && !opened.ended() {
		opened.touch(now)

		return opened, false, nil
	}

	opened, openErr := client.connect(ctx, user)
	if openErr != nil {
		return nil, false, openErr
	}

	client.mutex.Lock()

	// Another request of the same owner may have opened one meanwhile.
	// Two would both work, and the one nobody uses closes by itself.
	client.makeRoom(user)

	opened.mutex.Lock()
	opened.owner, opened.user = owner, user
	opened.mutex.Unlock()

	client.streams[owner] = opened
	client.mutex.Unlock()

	return opened, true, nil
}

// forgetStream takes a stream that ended out of the client's streams, unless
// the owner has a new one already.
func (client *Client) forgetStream(ended *stream) {
	ended.mutex.Lock()
	owner := ended.owner
	ended.mutex.Unlock()

	client.mutex.Lock()
	defer client.mutex.Unlock()

	if client.streams[owner] == ended {
		delete(client.streams, owner)
	}
}

// makeRoom keeps the streams below their limits, for all and for the
// person who opens one: the ones that ended go, and if that isn't enough,
// the one that was used longest ago, of that person first. A call under
// way on that one fails, and every other goes on. The caller holds the
// mutex.
func (client *Client) makeRoom(user string) {
	var (
		oldest, own string
		since, mine time.Time
		each        int
	)

	for owner, held := range client.streams {
		if held.ended() {
			delete(client.streams, owner)

			continue
		}

		used, whose := held.lastUsed()

		if oldest == "" || used.Before(since) {
			oldest, since = owner, used
		}

		if whose != user {
			continue
		}

		each++

		if own == "" || used.Before(mine) {
			own, mine = owner, used
		}
	}

	switch {
	case each >= maxStreamsEach:
		oldest = own
	case len(client.streams) < maxSessions:
		return
	}

	if held := client.streams[oldest]; held != nil {
		held.cancel()
		delete(client.streams, oldest)
	}
}

// connect opens a stream, learns where to post, and runs the handshake.
func (client *Client) connect(ctx context.Context, user string) (*stream, humane.Error) {
	// The stream outlives the request that opened it. Until the server
	// has named its address, the request and a timer still end it: a
	// server that takes the connection and says nothing would hold the
	// request for good otherwise.
	lasting, cancel := context.WithCancel(context.WithoutCancel(ctx))

	unhook := context.AfterFunc(ctx, cancel)
	defer unhook()

	guard := time.AfterFunc(setupTimeout, cancel) //nolint:golint-sl,nolintlint // The longest wait for the server's first event.
	defer guard.Stop()

	header := http.Header{}
	header.Set("Accept", eventStream)
	header.Set("Cache-Control", "no-store")

	answer, sendErr := client.do(lasting, 0, http.MethodGet, nil, header, user)
	if sendErr != nil {
		cancel()

		return nil, sendErr
	}

	if kind := answer.Header.Get("Content-Type"); answer.StatusCode != http.StatusOK || !strings.HasPrefix(kind, eventStream) {
		_ = answer.Body.Close()

		cancel()

		return nil, client.unusable(answer.StatusCode)
	}

	opened := &stream{cancel: cancel, done: make(chan struct{}), waiting: map[string]chan rpc.Message{}, used: client.clock(), answering: make(chan struct{}, maxAnswering)}
	named := make(chan string, 1)

	go client.listen(lasting, opened, answer.Body, named, user)
	go client.watch(lasting, opened)

	wait := time.NewTimer(setupTimeout) //nolint:golint-sl,nolintlint // The longest wait for the server's first event.
	defer wait.Stop()

	select {
	case endpoint := <-named:
		opened.mutex.Lock()
		opened.endpoint = endpoint
		opened.mutex.Unlock()
	case <-opened.done:
		return nil, client.unusable(http.StatusOK)
	case <-wait.C:
		cancel()

		return nil, client.unusable(http.StatusOK)
	case <-ctx.Done():
		cancel()

		return nil, humane.Wrap(ctx.Err(), "The call to the MCP server "+client.name+" was given up.", "Try again.")
	}

	if shakeErr := client.shake(ctx, opened, user); shakeErr != nil {
		cancel()

		return nil, shakeErr
	}

	return opened, nil
}

// shake runs the handshake on a new stream.
func (client *Client) shake(ctx context.Context, opened *stream, user string) humane.Error {
	asked, _ := rpc.Parse(initializeRequest(client.agent, 0))

	bounded, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()

	answer, _, askErr := client.ask(bounded, opened, asked, user)
	if askErr != nil {
		return askErr
	}

	var result struct {
		Version      string          `json:"protocolVersion"`
		Capabilities json.RawMessage `json:"capabilities"`
		ServerInfo   json.RawMessage `json:"serverInfo"`
		Instructions string          `json:"instructions"`
	}

	if decodeErr := json.Unmarshal(answer.Result, &result); decodeErr != nil || result.Version == "" {
		return client.unusable(http.StatusOK)
	}

	opened.facts = Facts{Version: result.Version, Capabilities: result.Capabilities, ServerInfo: result.ServerInfo, Instructions: result.Instructions}

	_, sayErr := client.say(bounded, opened, []byte(`{"jsonrpc":"2.0","method":"`+rpc.MethodInitialized+`"}`), user, true)

	return sayErr
}

// watch closes a stream nobody used for a while.
func (client *Client) watch(ctx context.Context, opened *stream) {
	ticker := time.NewTicker(watchEvery) //nolint:golint-sl,nolintlint // A look every minute. Nothing depends on when it ends.
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if opened.idle(client.clock()) {
				opened.cancel()

				return
			}
		}
	}
}

// listen reads the stream until it ends. The first event names the
// address to post to. After it every event is a message.
func (client *Client) listen(ctx context.Context, opened *stream, body io.ReadCloser, named chan<- string, user string) {
	defer client.forgetStream(opened)
	defer close(opened.done)
	defer opened.cancel()
	defer func() { _ = body.Close() }()

	lines := bufio.NewScanner(body)
	lines.Buffer(make([]byte, 0, chunk), maxEvent)

	var (
		kind string
		data []byte
	)

	for lines.Scan() {
		line := lines.Text()

		switch {
		case line == "":
			client.event(ctx, opened, kind, data, named, user)

			kind, data = "", nil
		case strings.HasPrefix(line, "event:"):
			kind = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			if len(data) > 0 {
				data = append(data, '\n')
			}

			data = append(data, strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " ")...)

			// An event is bounded, however many lines it has.
			if len(data) > maxEvent {
				return
			}
		}
	}
}

// event handles one event of the stream.
func (client *Client) event(ctx context.Context, opened *stream, kind string, data []byte, named chan<- string, user string) {
	if kind == eventEndpoint {
		endpoint, valid := client.endpointOf(string(data))
		if !valid {
			opened.cancel()

			return
		}

		select {
		case named <- endpoint:
		default:
		}

		return
	}

	message, isMessage := rpc.Parse(data)

	switch {
	case !isMessage:
	case message.IsResponse():
		opened.deliver(message)
	case message.IsRequest():
		// The server asks something. A ping gets its answer, and
		// everything else is told that the gateway can't do it.
		reply := rpc.Failure(message.ID, rpc.Error{Code: rpc.CodeNoMethod, Message: "The gateway doesn't answer requests of a server."})
		if message.Method == rpc.MethodPing {
			reply = rpc.Result(message.ID, json.RawMessage(`{}`))
		}

		// Not on this goroutine: it has to go on reading the stream. A
		// server that asks faster than it takes the answers gets none
		// for what is above the limit.
		select {
		case opened.answering <- struct{}{}:
			go client.answer(ctx, opened, reply, user)
		default:
		}
	}
}

// answer posts the gateway's answer to a request of the server. It ends
// with the stream, whose context it is given.
func (client *Client) answer(ctx context.Context, opened *stream, reply []byte, user string) {
	defer func() { <-opened.answering }()

	bounded, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()

	select {
	case <-bounded.Done():
	default:
		_, _ = client.say(bounded, opened, reply, user, false)
	}
}

// endpointOf resolves the address the server named against its own. The
// transport requires that it is at the same origin: a server must not
// send the gateway, and the person's token, somewhere else.
func (client *Client) endpointOf(named string) (string, bool) {
	own, ownErr := url.Parse(client.address)
	relative, parseErr := url.Parse(strings.TrimSpace(named))

	if ownErr != nil || parseErr != nil {
		return "", false
	}

	resolved := own.ResolveReference(relative)
	if resolved.Scheme != own.Scheme || resolved.Host != own.Host {
		return "", false
	}

	return resolved.String(), true
}

// closeStream ends the owner's stream, if there is one.
func (client *Client) closeStream(owner string) {
	client.mutex.Lock()
	opened := client.streams[owner]
	delete(client.streams, owner)
	client.mutex.Unlock()

	if opened != nil {
		opened.cancel()
	}
}
