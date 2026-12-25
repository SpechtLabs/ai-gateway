package endpoint

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/identity/client"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/session"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// The combined address, `/mcp`, is every server a person may use as one:
// the tools of all of them in one list, each under `<key>_<tool>`. A key
// has no underscore, so the first one in a name ends it.
//
// It has tools and nothing else. Resources and prompts stay at the
// address of their server, where their names and addresses need no
// rewriting.

const (
	// combinedKey stands for all servers where one key is expected: in
	// a session and among the open requests. No server has it.
	combinedKey = ""

	// combinedName is what the combined address calls itself.
	combinedName = "aigw"

	// nameSeparator is between a server's key and a tool's name.
	nameSeparator = "_"

	// listTimeout is how long the combined list waits for one server.
	// One that takes longer is left out of this list.
	listTimeout = 10 * time.Second

	// maxPages is how many pages of one server's tools are read.
	maxPages = 20

	combinedInstructions = "The tools of every MCP server you can use through this gateway. A tool's name starts with the name of its server and an underscore."
)

// postAll handles one message at the combined address.
func (handler *Handler) postAll(writer http.ResponseWriter, request *http.Request) {
	started := handler.clock()

	from, admitted := handler.admitAll(writer, request)
	if !admitted {
		return
	}

	finding, valid := modeOf(writer, request)
	if !valid {
		return
	}

	message, body, isMessage := readMessage(writer, request)
	if !isMessage {
		return
	}

	speaking, known := handler.eraOf(writer, request, from, message)
	if !known {
		return
	}

	// In the search mode a call of `call_tool` goes on as the call it
	// stands for, and `search_tools` is the gateway's own.
	own := false
	if finding {
		message, body, own = unwrap(message, body)
	}

	target, forServer := from, false
	if message.Method == rpc.MethodToolsCall && !own {
		target, message, body, forServer = handler.route(from, message, body)
	}

	request, span := handler.begin(request, started)
	defer span.End()

	request, entry, done := handler.track(request, target, speaking)
	defer done()

	passing := exchange{caller: target, era: speaking, message: message, body: body, trail: nameOf(message), opening: entry}

	var status int

	switch {
	case own:
		// A search calls no tool of a server, so it leaves no record.
		handler.searchTools(writer, request, passing)

		status = http.StatusOK
	case forServer:
		status = handler.dispatch(writer, request, passing)
	case message.Method == rpc.MethodToolsCall:
		status = handler.noSuchTool(writer, passing, finding)
	case finding && message.Method == rpc.MethodToolsList && message.IsRequest():
		status = handler.listSearch(writer, passing)
	default:
		status = handler.answerAll(writer, request, passing)
	}

	if !own {
		handler.record(request, passing, status, started)
	}

	annotate(span, passing, from.principal.ID, true, status)

	handler.logger.Ctx(request.Context()).Info("mcp", zap.String("user", from.principal.ID), zap.String("server", target.key), zap.Bool("combined", true),
		zap.String("method", message.Method), zap.String("name", rpc.Name(message)), zap.String("revision", speaking.version),
		zap.Int("status", status), zap.Duration("duration", handler.clock().Sub(started)))
}

// admitAll checks the token and the account. It has answered already
// when it reports false.
func (handler *Handler) admitAll(writer http.ResponseWriter, request *http.Request) (caller, bool) {
	principal, status, problem := handler.authenticate(request)
	if problem != nil {
		if status == http.StatusUnauthorized {
			// No address to sign in at: a token a program got by
			// itself is for one server, and this is all of them.
			writer.Header().Set("WWW-Authenticate", "Bearer")
		}

		refuse(writer, status, nil, rpc.CodeInvalidRequest, problem)

		return caller{}, false
	}

	if handler.stopped(writer, combinedKey) {
		return caller{}, false
	}

	return caller{principal: principal, key: combinedKey}, true
}

// readMessage reads the one message of a POST. It has answered already
// when it reports false.
func readMessage(writer http.ResponseWriter, request *http.Request) (rpc.Message, []byte, bool) {
	body, readErr := io.ReadAll(http.MaxBytesReader(writer, request.Body, maxBody))
	if readErr != nil {
		refuse(writer, http.StatusRequestEntityTooLarge, nil, rpc.CodeInvalidRequest, humane.New("The message is larger than 4 MiB.",
			"Send large content as a resource instead of as an argument."))

		return rpc.Message{}, nil, false
	}

	message, isMessage := rpc.Parse(body)
	if !isMessage {
		refuse(writer, http.StatusBadRequest, nil, rpc.CodeParse, humane.New("The body is not one JSON-RPC 2.0 message.",
			"Send one request, notification or response per POST. The protocol has no batches."))

		return rpc.Message{}, nil, false
	}

	return message, body, true
}

// available reports whether the person may use the server now, and why
// not if an administrator switched it off.
func (handler *Handler) available(from caller, key string) (Server, string, bool) {
	server, exists := handler.servers[key]
	if !exists || !handler.access.Allows(from.principal, key) {
		return Server{}, "", false
	}

	if disabled, isDisabled := handler.stops.Disabled(key); isDisabled {
		return Server{}, "An administrator switched the MCP server " + key + " off." + because(disabled) + " Nothing is wrong with your sign-in or your client.", false
	}

	return server, "", true
}

// route turns a call at the combined address into one for the server the
// tool belongs to, with the name that server knows. It reports false for
// a tool of no server the person has, and leaves the message as it was.
func (handler *Handler) route(from caller, message rpc.Message, body []byte) (caller, rpc.Message, []byte, bool) {
	var params map[string]json.RawMessage

	// Params that are no object name no tool.
	_ = json.Unmarshal(message.Params, &params)

	key, tool, named := strings.Cut(rpc.Text(params["name"]), nameSeparator)
	if !named {
		return from, message, body, false
	}

	server, _, usable := handler.available(from, key)
	if !usable {
		return from, message, body, false
	}

	// Strings always encode, and so does what was just decoded.
	params["name"], _ = json.Marshal(tool)
	message.Params, _ = json.Marshal(params)
	body, _ = json.Marshal(message)

	return caller{principal: from.principal, key: key, server: server}, message, body, true
}

// The reasons of a call at the combined address that reached no server.
const (
	// ReasonNoSuchTool is the reason of a call of a tool that no server
	// of the person has.
	ReasonNoSuchTool = "no_such_tool"

	// ReasonServerOff is the reason of a call of a tool whose server an
	// administrator switched off.
	ReasonServerOff = "server_off"
)

// noSuchTool answers a call the combined address can't route, as a tool
// result with an error: the model reads why, and the client keeps the
// connection.
func (handler *Handler) noSuchTool(writer http.ResponseWriter, passing exchange, finding bool) int {
	key, _, _ := strings.Cut(passing.trail.tool, nameSeparator)

	text, reason := "There is no tool of that name. The tools of this gateway are named `<server>_<tool>`, and the list of tools has every one you can use.", ReasonNoSuchTool
	if finding {
		// In the search mode the list has two tools and names no other.
		text = "There is no tool of that name. " + searchHint
	}

	if _, why, _ := handler.available(passing.caller, key); why != "" {
		text, reason = why, ReasonServerOff
	}

	// The record says that the call went nowhere.
	passing.trail.verdict = Verdict{Refused: true, Refusal: text, Decision: state.CallDenied, Reason: reason}

	encoded, _ := json.Marshal(toolResult(passing, text, true))
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

// answerAll answers everything at the combined address that is no call
// of a tool.
func (handler *Handler) answerAll(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	message := passing.message

	switch {
	case handler.answered(request, passing), message.IsResponse(), message.IsNotification():
		// Nothing says which server a notification is for. An answer to
		// a question of the gateway's finds its call by its ID.
		writer.WriteHeader(http.StatusAccepted)

		return http.StatusAccepted
	case message.Method == rpc.MethodPing:
		write(writer, http.StatusOK, rpc.Result(message.ID, json.RawMessage(`{}`)))
	case message.Method == rpc.MethodInitialize:
		opened := session.New(passing.principal.ID, combinedKey, session.Session{Version: passing.era.version, Input: passing.era.input}, handler.clock())
		encoded, _ := json.Marshal(map[string]any{
			"protocolVersion": opened.Version, fieldCapabilities: combinedCapabilities(), "serverInfo": handler.combinedInfo(), "instructions": instructionsOf(request),
		})

		writer.Header().Set(rpc.HeaderSession, opened.ID)
		write(writer, http.StatusOK, rpc.Result(message.ID, encoded))
	case message.Method == rpc.MethodDiscover && passing.era.modern:
		encoded, _ := json.Marshal(map[string]any{
			fieldResultType: resultComplete, "supportedVersions": []string{rpc.Stateless}, fieldCapabilities: combinedCapabilities(),
			"_meta": map[string]any{rpc.MetaServerInfo: handler.combinedInfo()}, "instructions": instructionsOf(request),
			"ttlMs": discoveryLifetime, "cacheScope": scopePrivate,
		})

		write(writer, http.StatusOK, rpc.Result(message.ID, encoded))
	case message.Method == rpc.MethodToolsList:
		return handler.listAll(writer, request, passing)
	case message.Method == rpc.MethodListen && passing.era.modern:
		return handler.subscribe(writer, request, passing)
	default:
		refuse(writer, http.StatusNotFound, message.ID, rpc.CodeNoMethod, humane.New("The combined address has tools and nothing else.",
			"Connect to `/mcp/<server>` for a server's resources and prompts."))

		return http.StatusNotFound
	}

	return http.StatusOK
}

func combinedCapabilities() map[string]any {
	return map[string]any{fieldTools: map[string]any{fieldListChanged: true}}
}

func (handler *Handler) combinedInfo() map[string]any {
	return map[string]any{"name": combinedName, "title": "AI gateway", "version": handler.version}
}

// listAll answers `tools/list` with the tools of every server the person
// may use, in the order of the servers' keys. Servers with approved tools
// are not asked. The others are asked at the same time, and one that
// doesn't answer, or that the person hasn't connected to, is left out.
func (handler *Handler) listAll(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	keys, lists, waiting := handler.gather(request, passing)
	definitions := []json.RawMessage{}

	for index, key := range keys {
		for _, definition := range lists[index] {
			if renamed := prefixed(key, definition); renamed != nil {
				definitions = append(definitions, renamed)
			}
		}
	}

	result := map[string]any{fieldTools: definitions}
	if passing.era.modern {
		result["resultType"], result["ttlMs"], result["cacheScope"] = resultComplete, toolsLifetime, scopePrivate

		// The real tools should appear soon after the person connected.
		if waiting {
			result["ttlMs"] = unconnectedLifetime
		}
	}

	encoded, _ := json.Marshal(result)
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

// gather returns the keys of the servers the person may use now, in
// their order, and the tools of each as the person gets them at the
// server's own address. It reports true if a server waits for the person
// to connect.
func (handler *Handler) gather(request *http.Request, passing exchange) ([]string, [][]json.RawMessage, bool) {
	keys := make([]string, 0, len(handler.servers))

	for key := range handler.servers {
		if _, _, usable := handler.available(passing.caller, key); usable {
			keys = append(keys, key)
		}
	}

	slices.Sort(keys)

	lists := make([][]json.RawMessage, len(keys))
	asking := &lister{handler: handler, request: request, passing: passing}

	var group sync.WaitGroup

	for index, key := range keys {
		group.Go(func() { lists[index] = asking.toolsOf(key) })
	}

	group.Wait()

	return keys, lists, asking.waiting.Load()
}

// lister asks the servers for one combined list.
type lister struct {
	handler *Handler
	request *http.Request
	passing exchange

	// waiting is set when a server waits for the person to connect.
	waiting atomic.Bool
}

// toolsOf returns the tools of one server as the person gets them at the
// server's own address.
func (asking *lister) toolsOf(key string) []json.RawMessage {
	handler, request, passing := asking.handler, asking.request, asking.passing
	server := handler.servers[key]

	if server.Pinned && handler.tools != nil {
		return handler.tools.List(request.Context(), Asking{Principal: passing.principal, Client: client.Detect(request.Header), Server: key})
	}

	ctx, cancel := context.WithTimeout(request.Context(), listTimeout)
	defer cancel()

	var (
		definitions []json.RawMessage
		cursor      string
	)

	for range maxPages {
		page, next, pageErr := handler.page(ctx, passing, server, cursor)

		if needed, isNeeded := errors.AsType[*grant.NeededError](pageErr); isNeeded {
			// The one tool that says how to connect, as at the
			// server's own address.
			asking.waiting.Store(true)

			passing.key, passing.server = key, server
			invitation, _ := json.Marshal(connectDefinition(handler.invitation(passing, needed)))

			return []json.RawMessage{invitation}
		}

		if pageErr != nil {
			// Half a list would hide tools without saying so.
			return nil
		}

		definitions = append(definitions, page...)

		if next == "" {
			return definitions
		}

		cursor = next
	}

	return definitions
}

// page asks a server for one page of its tools.
func (handler *Handler) page(ctx context.Context, passing exchange, server Server, cursor string) ([]json.RawMessage, string, humane.Error) {
	params := map[string]string{}
	if cursor != "" {
		params["cursor"] = cursor
	}

	// The gateway's own request, in the form of the older revisions. The
	// client to the server puts it into the server's.
	encoded, _ := json.Marshal(params)
	asked := rpc.Message{Version: rpc.Version, ID: json.RawMessage(`"aigw-list"`), Method: rpc.MethodToolsList, Params: encoded}
	body, _ := json.Marshal(asked)

	answer, sendErr := server.Client.Send(ctx, upstream.Call{Owner: owner(passing.caller, passing.era), User: passing.principal.ID, Message: asked, Body: body, Input: passing.era.input})
	if sendErr != nil {
		return nil, "", sendErr
	}

	defer func() { _ = answer.Body.Close() }()

	unreadable := humane.New("The MCP server didn't list its tools.", "Try again.")

	content, readErr := io.ReadAll(io.LimitReader(answer.Body, maxAnswer))
	if readErr != nil || answer.StatusCode != http.StatusOK {
		return nil, "", unreadable
	}

	var result struct {
		Tools []json.RawMessage `json:"tools"`
		Next  string            `json:"nextCursor"`
	}

	if decodeErr := json.Unmarshal(rpc.Last(content).Result, &result); decodeErr != nil {
		return nil, "", unreadable
	}

	return result.Tools, result.Next, nil
}

// prefixed returns the definition of a tool under its name at the
// combined address, or nil for one that has no name.
func prefixed(key string, definition json.RawMessage) json.RawMessage {
	var fields map[string]json.RawMessage

	if decodeErr := json.Unmarshal(definition, &fields); decodeErr != nil {
		return nil
	}

	name := rpc.Text(fields["name"])
	if name == "" {
		return nil
	}

	fields["name"], _ = json.Marshal(key + nameSeparator + name)

	// Go writes the keys of a map in sorted order, so the same tool is
	// the same bytes on every turn.
	renamed, _ := json.Marshal(fields)

	return renamed
}
