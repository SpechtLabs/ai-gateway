package endpoint

import (
	"encoding/json"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// refuse answers with a JSON-RPC error. Its message is the problem and
// what to do about it, because that is all most clients show.
func refuse(writer http.ResponseWriter, status int, id json.RawMessage, code int, problem humane.Error) {
	text := strings.Join(append([]string{problem.Error()}, problem.Advice()...), " ")

	write(writer, status, rpc.Failure(id, rpc.Error{Code: code, Message: text}))
}

// refuseVersion answers a revision the gateway doesn't speak, with the
// ones it does, so that the client can try again.
func refuseVersion(writer http.ResponseWriter, id json.RawMessage, requested string) {
	// Strings always encode.
	data, _ := json.Marshal(map[string]any{"supported": supported(), "requested": requested})

	write(writer, http.StatusBadRequest, rpc.Failure(id, rpc.Error{
		Code: rpc.CodeVersion, Message: "This server doesn't speak revision " + requested + " of the protocol.", Data: data,
	}))
}

// supported lists the revisions, newest first.
func supported() []string {
	return append([]string{rpc.Stateless}, rpc.Legacy()...)
}

func write(writer http.ResponseWriter, status int, body []byte) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_, _ = writer.Write(body) //nolint:gosec // G705: JSON with its content type for an MCP client, which no browser renders
}
