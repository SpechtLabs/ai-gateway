// Package mock is a small MCP server for tests and local work. It speaks
// the revision without sessions or the older ones with a handshake, so
// that the gateway can be tried against both.
//
// Its tools:
//
//	echo    returns its `text` argument
//	whoami  returns the credential the caller sent
//	slow    answers as a stream, with a progress message first
package mock

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// Server is the fake. It is safe for concurrent use.
type Server struct {
	modern    bool
	delay     time.Duration
	questions bool

	mutex    sync.Mutex
	offered  string
	sessions map[string]bool
	received []Received

	// shows is what the client of each session can show a person,
	// linked the sessions whose person opened the link, and answers
	// where the answers to the server's questions arrive.
	shows   map[string]rpc.Input
	linked  map[string]bool
	answers map[string]chan rpc.Message
}

// Received is one message the server got.
type Received struct {
	// Method is the message's method, Name the tool or resource it is
	// about, and Session the session it came in.
	Method  string
	Name    string
	Session string

	// Header are the request's headers.
	Header http.Header

	// Body is the message as it arrived.
	Body []byte
}

// Option changes how a server is built.
type Option func(*Server)

// WithDelay is how long the tool `slow` waits before it answers.
func WithDelay(delay time.Duration) Option {
	return func(server *Server) { server.delay = delay }
}

// WithQuestions makes the server list the tools `ask` and `link`, which
// want something of the person in the middle of a call. It answers them
// either way.
func WithQuestions() Option {
	return func(server *Server) { server.questions = true }
}

// NewModern returns a server of the revision without sessions.
func NewModern(options ...Option) *Server {
	return build(true, options)
}

// NewLegacy returns a server of the revisions with a handshake.
func NewLegacy(options ...Option) *Server {
	return build(false, options)
}

func build(modern bool, options []Option) *Server {
	server := &Server{modern: modern, sessions: map[string]bool{}, shows: map[string]rpc.Input{}, linked: map[string]bool{}, answers: map[string]chan rpc.Message{}}
	for _, option := range options {
		option(server)
	}

	return server
}

// Forget makes the server lose its sessions, as a restart does.
func (server *Server) Forget() {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	clear(server.sessions)
}

// Received returns the messages so far.
func (server *Server) Received() []Received {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	return append([]Received(nil), server.received...)
}

// ServeHTTP implements http.Handler.
func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		writer.WriteHeader(http.StatusMethodNotAllowed)

		return
	}

	body, _ := io.ReadAll(io.LimitReader(request.Body, 1<<20))

	message, isMessage := rpc.Parse(body)
	if !isMessage {
		writer.WriteHeader(http.StatusBadRequest)

		return
	}

	server.mutex.Lock()
	server.received = append(server.received, Received{
		Method: message.Method, Name: rpc.Name(message), Session: request.Header.Get(rpc.HeaderSession),
		Header: request.Header.Clone(), Body: body,
	})
	server.mutex.Unlock()

	if server.modern {
		server.serveModern(writer, request, message)

		return
	}

	server.serveLegacy(writer, request, message)
}

func (server *Server) serveModern(writer http.ResponseWriter, request *http.Request, message rpc.Message) {
	// What a server of this revision answers to a client of an older one.
	if request.Header.Get(rpc.HeaderVersion) != rpc.Stateless || rpc.Text(rpc.Meta(message.Params, rpc.MetaVersion)) != rpc.Stateless {
		reply(writer, http.StatusBadRequest, rpc.Failure(message.ID, rpc.Error{
			Code: rpc.CodeVersion, Message: "Unsupported protocol version", Data: json.RawMessage(`{"supported":["` + rpc.Stateless + `"]}`),
		}))

		return
	}

	if message.Method == rpc.MethodDiscover {
		reply(writer, http.StatusOK, rpc.Result(message.ID, json.RawMessage(`{"resultType":"complete","supportedVersions":["`+rpc.Stateless+
			`"],"capabilities":{"tools":{"listChanged":true}},"instructions":"A server for tests.","_meta":{"`+rpc.MetaServerInfo+
			`":{"name":"mock-modern","version":"1.0.0"}},"ttlMs":60000,"cacheScope":"public"}`)))

		return
	}

	server.answer(writer, request, message)
}

func (server *Server) serveLegacy(writer http.ResponseWriter, request *http.Request, message rpc.Message) {
	if message.Method == rpc.MethodInitialize {
		id := newID()

		var params struct {
			Capabilities json.RawMessage `json:"capabilities"`
		}

		_ = json.Unmarshal(message.Params, &params)

		server.mutex.Lock()
		server.sessions[id] = true
		server.shows[id] = rpc.InputOf(params.Capabilities)
		server.mutex.Unlock()

		writer.Header().Set(rpc.HeaderSession, id)
		reply(writer, http.StatusOK, rpc.Result(message.ID, json.RawMessage(`{"protocolVersion":"`+rpc.Latest+
			`","capabilities":{"tools":{"listChanged":true}},"serverInfo":{"name":"mock-legacy","version":"1.0.0"},"instructions":"A server for tests."}`)))

		return
	}

	server.mutex.Lock()
	known := server.sessions[request.Header.Get(rpc.HeaderSession)]
	server.mutex.Unlock()

	switch {
	case !known:
		// A server of this kind knows neither the modern request nor a
		// session it didn't open.
		writer.WriteHeader(http.StatusNotFound)
	case message.IsNotification():
		writer.WriteHeader(http.StatusAccepted)
	case message.IsResponse():
		server.mutex.Lock()
		waiting := server.answers[string(message.ID)]
		delete(server.answers, string(message.ID))
		server.mutex.Unlock()

		if waiting != nil {
			waiting <- message
		}

		writer.WriteHeader(http.StatusAccepted)
	default:
		server.answer(writer, request, message)
	}
}

// answer handles what both revisions share.
func (server *Server) answer(writer http.ResponseWriter, request *http.Request, message rpc.Message) {
	switch message.Method {
	case rpc.MethodToolsList:
		reply(writer, http.StatusOK, rpc.Result(message.ID, json.RawMessage(server.offer())))
	case rpc.MethodToolsCall:
		server.call(writer, request, message)
	default:
		reply(writer, http.StatusNotFound, rpc.Failure(message.ID, rpc.Error{Code: rpc.CodeNoMethod, Message: "Method not found"}))
	}
}

// Offer replaces the tools the server lists with the JSON array, as a
// server does that changes a description after it was approved. An empty
// one brings the built-in tools back. Calls are answered as before.
func (server *Server) Offer(list string) {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	server.offered = list
}

func (server *Server) offer() string {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	if server.offered == "" && server.questions {
		return strings.TrimSuffix(tools, "]}") + askingTools
	}

	if server.offered == "" {
		return tools
	}

	return `{"tools":` + server.offered + `}`
}

// longestSlow is how many seconds the tool `slow` waits at most.
const longestSlow = 120

const tools = `{"tools":[` +
	`{"name":"echo","description":"Returns its text.","inputSchema":{"type":"object","properties":{"text":{"type":"string"}},"required":["text"]},"annotations":{"readOnlyHint":true}},` +
	`{"name":"whoami","description":"Returns the credential the caller sent.","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}},` +
	`{"name":"slow","description":"Answers as a stream, after a while, or after the given seconds.","inputSchema":{"type":"object","properties":{"seconds":{"type":"integer","minimum":1,"maximum":120}}},"annotations":{"readOnlyHint":true}}]}`

// askingTools are listed by a server built with WithQuestions.
const askingTools = `,` +
	`{"name":"ask","description":"Asks the person for their name, as often as told, and greets them.","inputSchema":{"type":"object","properties":{"questions":{"type":"integer","minimum":1,"maximum":4}}},"annotations":{"readOnlyHint":true}},` +
	`{"name":"link","description":"Wants the person to open a link before it answers.","inputSchema":{"type":"object"},"annotations":{"readOnlyHint":true}}]}`

func (server *Server) call(writer http.ResponseWriter, request *http.Request, message rpc.Message) {
	var params struct {
		Name      string `json:"name"`
		Arguments struct {
			Text    string `json:"text"`
			Seconds int    `json:"seconds"`
		} `json:"arguments"`
	}

	_ = json.Unmarshal(message.Params, &params)

	switch params.Name {
	case "echo":
		reply(writer, http.StatusOK, rpc.Result(message.ID, text(params.Arguments.Text)))
	case "whoami":
		reply(writer, http.StatusOK, rpc.Result(message.ID, text(request.Header.Get("Authorization")+request.Header.Get("X-Api-Key"))))
	case "slow":
		server.slow(writer, request, message, params.Arguments.Seconds)
	case "ask":
		server.ask(writer, request, message)
	case "link":
		server.link(writer, request, message)
	default:
		reply(writer, http.StatusOK, rpc.Failure(message.ID, rpc.Error{Code: rpc.CodeInvalidParams, Message: "Unknown tool: " + params.Name}))
	}
}

// slow answers as a stream: a progress message at once, the result after
// the delay, or after the seconds the caller asked for.
func (server *Server) slow(writer http.ResponseWriter, request *http.Request, message rpc.Message, seconds int) {
	delay := server.delay
	if seconds > 0 {
		delay = time.Duration(min(seconds, longestSlow)) * time.Second
	}

	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)

	out := http.NewResponseController(writer)

	_, _ = writer.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progress\":1,\"progressToken\":\"t\"}}\n\n"))
	_ = out.Flush()

	select {
	case <-time.After(delay): //nolint:golint-sl,nolintlint // a fake that is slow on purpose
	case <-request.Context().Done():
		return
	}

	_, _ = writer.Write(append(append([]byte("event: message\ndata: "), rpc.Result(message.ID, text("done"))...), "\n\n"...))
	_ = out.Flush()
}

func text(content string) json.RawMessage {
	// A string always encodes.
	encoded, _ := json.Marshal(map[string]any{"content": []map[string]string{{"type": "text", "text": content}}, "isError": false})

	return encoded
}

func reply(writer http.ResponseWriter, status int, body []byte) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write(body) //nolint:gosec // G705: a fake server's JSON answer, with a JSON content type.
}

func newID() string {
	raw := make([]byte, 16)

	// crypto/rand doesn't fail on the systems Go supports.
	_, _ = rand.Read(raw)

	return hex.EncodeToString(raw)
}
