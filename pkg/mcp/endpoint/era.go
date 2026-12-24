package endpoint

import (
	"encoding/json"
	"net/http"
	"strconv"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/session"
)

// era is how a client speaks.
type era struct {
	// modern is true for the revision without sessions.
	modern bool

	// version is the revision of this request.
	version string

	// session is the client's session ID, for the older revisions. It is
	// empty during `initialize`.
	session string

	// input is which requests for input the client can show a person. A
	// gateway that can't carry the answers says none.
	input rpc.Input
}

// exchange is one message on its way.
type exchange struct {
	caller
	era     era
	message rpc.Message
	body    []byte

	// trail collects what the record of a tool call says.
	trail *trail

	// opening is the request among the open ones.
	opening *opening
}

// eraOf finds out which revision the request is in and checks what that
// revision requires. It has answered already when it reports false.
func (handler *Handler) eraOf(writer http.ResponseWriter, request *http.Request, from caller, message rpc.Message) (era, bool) {
	header := request.Header.Get(rpc.HeaderVersion)
	inBody := rpc.Text(rpc.Meta(message.Params, rpc.MetaVersion))

	switch {
	case message.Method == rpc.MethodInitialize:
		return era{version: legacyVersion(message), input: handler.inputOf(declared(message))}, true
	case header == rpc.Stateless || inBody == rpc.Stateless:
		return handler.modernEra(writer, request, message, header, inBody)
	case header == "" || rpc.IsLegacy(header):
		return handler.legacyEra(writer, request, from, message)
	default:
		refuseVersion(writer, message.ID, header)

		return era{}, false
	}
}

// modernEra checks that the headers say what the body says. A proxy in
// front may route by the headers, so the two must not differ.
func (handler *Handler) modernEra(writer http.ResponseWriter, request *http.Request, message rpc.Message, header, inBody string) (era, bool) {
	method := request.Header.Get(rpc.HeaderMethod)

	if header != inBody || (method != "" && method != message.Method) {
		refuse(writer, http.StatusBadRequest, message.ID, rpc.CodeHeaderMismatch, humane.New("The headers and the body of the request disagree.",
			"Send the revision in `MCP-Protocol-Version` and in `_meta`, and the method in `Mcp-Method`, with the same values as in the body."))

		return era{}, false
	}

	if message.IsResponse() {
		refuse(writer, http.StatusBadRequest, message.ID, rpc.CodeInvalidRequest, humane.New("Revision "+rpc.Stateless+" has no responses from clients.",
			"Answer a request for input by sending the original request again with `inputResponses`."))

		return era{}, false
	}

	return era{modern: true, version: rpc.Stateless, input: handler.inputOf(rpc.Meta(message.Params, rpc.MetaCapabilities))}, true
}

// legacyEra checks the session of a client of the older revisions.
func (handler *Handler) legacyEra(writer http.ResponseWriter, request *http.Request, from caller, message rpc.Message) (era, bool) {
	if request.Header.Get(rpc.HeaderSession) == "" {
		refuse(writer, http.StatusBadRequest, message.ID, rpc.CodeInvalidRequest, humane.New("The request names no session.",
			"Send `initialize` first, and the `Mcp-Session-Id` of its answer with every request after it."))

		return era{}, false
	}

	held, valid := handler.sessionOf(request, from)
	if !valid || handler.stops.Ended(held.ID) {
		// 404 is how the protocol says: start a new session.
		refuse(writer, http.StatusNotFound, message.ID, rpc.CodeInvalidRequest, humane.New("The session has ended.", "Send `initialize` again."))

		return era{}, false
	}

	return era{version: held.Version, session: held.ID, input: handler.input(held.Input)}, true
}

func (handler *Handler) sessionOf(request *http.Request, from caller) (session.Session, bool) {
	return session.Check(request.Header.Get(rpc.HeaderSession), from.principal.ID, from.key, handler.clock())
}

// legacyVersion picks the revision for a client that sends `initialize`:
// its own if the gateway speaks it, otherwise the newest one with a
// handshake. The client decides whether it can live with that.
func legacyVersion(message rpc.Message) string {
	var params struct {
		Version string `json:"protocolVersion"`
	}

	_ = json.Unmarshal(message.Params, &params)

	if rpc.IsLegacy(params.Version) {
		return params.Version
	}

	return rpc.Latest
}

// declared returns the capabilities in an `initialize`.
func declared(message rpc.Message) json.RawMessage {
	var params struct {
		Capabilities json.RawMessage `json:"capabilities"`
	}

	_ = json.Unmarshal(message.Params, &params)

	return params.Capabilities
}

// owner keys what the gateway keeps with an older server for this client:
// the session of a client that has one, and otherwise the person. A
// server learns at the start of a session what the client can show, so
// a person's clients without sessions share one per kind.
func owner(from caller, speaking era) string {
	if speaking.modern && speaking.input != 0 {
		return from.principal.ID + "\x00+" + strconv.Itoa(int(speaking.input))
	}

	return from.principal.ID + "\x00" + speaking.session
}
