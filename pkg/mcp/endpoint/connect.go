package endpoint

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

// connectTool is the one tool of a server a person hasn't connected yet.
// Clients show a server without tools as broken, and a model that sees
// this one can tell the person what to do.
const connectTool = "connect"

// unconnectedLifetime is how long a client may keep what it was told about
// a server the person hasn't connected, in milliseconds. It is short, so
// that the real tools appear soon after they have.
const unconnectedLifetime = 5_000

// connectLink is where the person connects the server: the gateway's own
// page, never the server's.
func (handler *Handler) connectLink(key string) string {
	return handler.dashboard + "/ui/tools/connect?" + url.Values{"server": {key}}.Encode()
}

// invitation is what the person is told.
func (handler *Handler) invitation(passing exchange, needed *grant.NeededError) string {
	name := passing.server.Title
	if name == "" {
		name = passing.key
	}

	opening := "You haven't connected " + name + " yet."
	if needed.Lost {
		opening = "Your sign-in at " + name + " has ended."
	}

	return opening + " Open this link to connect your account, then try again:\n" + handler.connectLink(passing.key) +
		"\n\nYou can also run `aigw mcp connect " + passing.key + "` in a terminal."
}

// unconnectedFacts is what the gateway says about a server before the
// person has connected it. The server itself can't be asked without their
// token.
func (handler *Handler) unconnectedFacts(passing exchange, needed *grant.NeededError) upstream.Facts {
	return upstream.Facts{Capabilities: []byte(`{"tools":{}}`), Instructions: handler.invitation(passing, needed)}
}

// describe returns what the server says about itself, or what the gateway
// says in its place while the person isn't connected. The lifetime is how
// long a client may keep it, in milliseconds.
func (handler *Handler) describe(request *http.Request, passing exchange) (upstream.Facts, int, humane.Error) {
	facts, factsErr := passing.server.Client.Describe(request.Context(), owner(passing.caller, passing.era), passing.principal.ID, passing.era.input)

	if needed, isNeeded := errors.AsType[*grant.NeededError](factsErr); isNeeded {
		return handler.unconnectedFacts(passing, needed), unconnectedLifetime, nil
	}

	return facts, discoveryLifetime, factsErr
}

// connectDefinition is the one tool of a server the person hasn't
// connected: its description says how to, and so does calling it.
func connectDefinition(text string) map[string]any {
	return map[string]any{
		"name": connectTool, "title": "Connect your account", "description": text,
		"inputSchema": map[string]any{"type": "object", "properties": map[string]any{}},
		"annotations": map[string]any{"readOnlyHint": true, "openWorldHint": false},
	}
}

// unconnected answers a request for a server the person hasn't connected.
// Every answer is one a client takes for a working server, with HTTP 200:
// an error status would make it give up on the server, and the person
// would never see the link.
func (handler *Handler) unconnected(writer http.ResponseWriter, passing exchange, needed *grant.NeededError) int {
	text := handler.invitation(passing, needed)

	var result map[string]any

	switch passing.message.Method {
	case rpc.MethodToolsList:
		result = map[string]any{fieldTools: []any{connectDefinition(text)}}
	case rpc.MethodToolsCall:
		// Asking how to connect is no failure. Calling anything else is.
		result = toolResult(passing, text, rpc.Name(passing.message) != connectTool)
	case rpc.MethodResourcesList:
		result = map[string]any{"resources": []any{}}
	case rpc.MethodTemplatesList:
		result = map[string]any{"resourceTemplates": []any{}}
	case rpc.MethodPromptsList:
		result = map[string]any{"prompts": []any{}}
	default:
		write(writer, http.StatusOK, rpc.Failure(passing.message.ID, rpc.Error{Code: rpc.CodeInvalidRequest, Message: text}))

		return http.StatusOK
	}

	if passing.era.modern {
		result["resultType"] = resultComplete

		if passing.message.Method != rpc.MethodToolsCall {
			result["ttlMs"], result["cacheScope"] = unconnectedLifetime, scopePrivate
		}
	}

	// Strings and maps of them always encode.
	encoded, _ := json.Marshal(result)
	write(writer, http.StatusOK, rpc.Result(passing.message.ID, encoded))

	return http.StatusOK
}

// failed answers for a call that didn't reach the server.
func (handler *Handler) failed(writer http.ResponseWriter, passing exchange, problem humane.Error) int {
	if needed, isNeeded := errors.AsType[*grant.NeededError](problem); isNeeded {
		return handler.unconnected(writer, passing, needed)
	}

	if passing.opening.ended() {
		write(writer, http.StatusServiceUnavailable, rpc.Failure(passing.message.ID, rpc.Error{Code: rpc.CodeInvalidRequest, Message: endedText}))

		return http.StatusServiceUnavailable
	}

	return unavailable(writer, passing.message.ID, problem)
}
