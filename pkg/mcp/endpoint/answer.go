package endpoint

import (
	"encoding/json"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/session"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

const (
	// maxInstructions is where Claude Code cuts a server's instructions.
	// Cutting them here gives every client the same text.
	maxInstructions = 4096

	// discoveryLifetime is how long a client may reuse what the gateway
	// says about a server, in milliseconds.
	discoveryLifetime = 5 * 60 * 1000
)

// dispatch answers a message itself or passes it on. It returns the status
// it answered with.
func (handler *Handler) dispatch(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	message := passing.message

	if message.Method == rpc.MethodToolsCall && message.IsRequest() && handler.limited(writer, request, passing) {
		return http.StatusOK
	}

	switch {
	case handler.answered(request, passing):
		writer.WriteHeader(http.StatusAccepted)

		return http.StatusAccepted
	case message.IsResponse():
		return handler.notify(writer, request, passing)
	case message.IsNotification():
		// The gateway ran the handshake with the server itself.
		if message.Method == rpc.MethodInitialized {
			writer.WriteHeader(http.StatusAccepted)

			return http.StatusAccepted
		}

		return handler.notify(writer, request, passing)
	case message.Method == rpc.MethodPing:
		write(writer, http.StatusOK, rpc.Result(message.ID, json.RawMessage(`{}`)))

		return http.StatusOK
	case message.Method == rpc.MethodInitialize:
		return handler.initialize(writer, request, passing)
	case message.Method == rpc.MethodDiscover:
		return handler.discover(writer, request, passing)
	case message.Method == rpc.MethodListen && passing.era.modern:
		return handler.subscribe(writer, request, passing)
	case message.Method == rpc.MethodToolsList && passing.server.Pinned && handler.tools != nil:
		return handler.listTools(writer, request, passing)
	case message.Method == rpc.MethodToolsCall && handler.tools != nil:
		return handler.callTool(writer, request, passing)
	default:
		return handler.forward(writer, request, passing)
	}
}

// initialize answers the handshake of the older revisions with what the
// server offers, and gives the client its session.
func (handler *Handler) initialize(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	opened := session.New(passing.principal.ID, passing.key, session.Session{Version: passing.era.version, Input: passing.era.input}, handler.clock())
	passing.era.session = opened.ID

	facts, _, factsErr := handler.describe(request, passing)
	if factsErr != nil {
		return unavailable(writer, passing.message.ID, factsErr)
	}

	result := map[string]any{
		"protocolVersion": opened.Version,
		fieldCapabilities: offered(facts.Capabilities),
		"serverInfo":      handler.serverInfo(passing, facts),
	}

	if text := instructions(facts); text != "" {
		result["instructions"] = text
	}

	// Strings and raw JSON always encode.
	encoded, _ := json.Marshal(result)

	writer.Header().Set(rpc.HeaderSession, opened.ID)
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

// discover answers what a client of the modern revision asks first. A
// client of an older revision that asks it gets "no such method", which
// makes it fall back to its handshake.
func (handler *Handler) discover(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	if !passing.era.modern {
		refuse(writer, http.StatusNotFound, passing.message.ID, rpc.CodeNoMethod, humane.New("Revision "+passing.era.version+" has no `server/discover`.",
			"Send `initialize`, or speak revision "+rpc.Stateless+"."))

		return http.StatusNotFound
	}

	facts, lifetime, factsErr := handler.describe(request, passing)
	if factsErr != nil {
		return unavailable(writer, passing.message.ID, factsErr)
	}

	result := map[string]any{
		fieldResultType:     resultComplete,
		"supportedVersions": []string{rpc.Stateless},
		fieldCapabilities:   offered(facts.Capabilities),
		"_meta":             map[string]any{rpc.MetaServerInfo: handler.serverInfo(passing, facts)},
		"ttlMs":             lifetime,
		// What a person may use depends on who they are.
		"cacheScope": scopePrivate,
	}

	if text := instructions(facts); text != "" {
		result["instructions"] = text
	}

	encoded, _ := json.Marshal(result)

	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

// offered returns the capabilities the gateway passes on. The gateway
// says itself when the tools a person gets have changed. What a server
// says about its other lists is not passed on, so those flags are left
// out.
func offered(capabilities json.RawMessage) map[string]any {
	var declared map[string]json.RawMessage

	_ = json.Unmarshal(capabilities, &declared)

	passed := map[string]any{}

	for _, name := range []string{fieldTools, "resources", "prompts", "completions"} {
		if _, has := declared[name]; has {
			passed[name] = map[string]any{}
		}
	}

	if _, has := passed[fieldTools]; has {
		passed[fieldTools] = map[string]any{fieldListChanged: true}
	}

	return passed
}

// serverInfo is the server's own name and version. A server that gives
// none appears under its key.
func (handler *Handler) serverInfo(passing exchange, facts upstream.Facts) map[string]any {
	var info map[string]any

	if decodeErr := json.Unmarshal(facts.ServerInfo, &info); decodeErr != nil || info["name"] == nil {
		info = map[string]any{"name": passing.key, "version": handler.version}
	}

	if passing.server.Title != "" {
		info["title"] = passing.server.Title
	}

	return info
}

// instructions cuts the server's instructions on a character boundary.
func instructions(facts upstream.Facts) string {
	text := []rune(facts.Instructions)
	if len(text) > maxInstructions {
		text = text[:maxInstructions]
	}

	return string(text)
}

// unavailable answers for a server that can't be used right now.
func unavailable(writer http.ResponseWriter, id json.RawMessage, problem humane.Error) int {
	refuse(writer, http.StatusBadGateway, id, rpc.CodeInternal, problem)

	return http.StatusBadGateway
}
