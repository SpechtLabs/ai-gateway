package endpoint

import (
	"bytes"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/grant"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

const (
	// maxAnswer bounds an answer that is not a stream. It is the size
	// Claude Code accepts for one.
	maxAnswer = 16 << 20

	eventStream = "text/event-stream"

	chunkSize = 32 << 10
)

// beat is the comment line that keeps an idle stream open. Clients ignore
// lines that start with a colon.
var beat = []byte(": keepalive\n\n")

func (handler *Handler) call(passing exchange, request *http.Request) upstream.Call {
	params := http.Header{}

	for name, values := range request.Header {
		if strings.HasPrefix(name, rpc.HeaderParam) {
			params[name] = values
		}
	}

	return upstream.Call{
		Owner: owner(passing.caller, passing.era), User: passing.principal.ID, Message: passing.message, Body: passing.body,
		Modern: passing.era.modern, Params: params, Input: passing.era.input,
	}
}

// notify passes on a message that gets no answer.
func (handler *Handler) notify(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	answer, sendErr := passing.server.Client.Send(request.Context(), handler.call(passing, request))

	if _, needed := errors.AsType[*grant.NeededError](sendErr); needed {
		// There is nobody to tell: a notification gets no answer.
		writer.WriteHeader(http.StatusAccepted)

		return http.StatusAccepted
	}

	if sendErr != nil {
		return unavailable(writer, nil, sendErr)
	}

	_ = answer.Body.Close()

	writer.WriteHeader(http.StatusAccepted)

	return http.StatusAccepted
}

// forward passes a request on and the answer back.
func (handler *Handler) forward(writer http.ResponseWriter, request *http.Request, passing exchange) int {
	asks := converses(passing)
	if nonce, parked := parkedState(passing); asks && parked {
		return handler.resume(writer, request, passing, nonce)
	}

	call := handler.call(passing, request)

	// A modern client's call to an older server may have to outlive the
	// request, if the server asks something.
	call.Detached = asks && passing.era.modern

	answer, sendErr := passing.server.Client.Send(request.Context(), call)
	if sendErr != nil {
		return handler.failed(writer, passing, sendErr)
	}

	if asks {
		return handler.converse(writer, request, passing, call, answer)
	}

	// Closing the body ends the call at the server, which is how the
	// modern revision cancels.
	defer func() { _ = answer.Body.Close() }()

	kind, _, _ := mime.ParseMediaType(answer.Header.Get("Content-Type"))
	if answer.StatusCode == http.StatusOK && kind == eventStream {
		handler.stream(writer, request, answer.Body, passing)

		return http.StatusOK
	}

	return handler.whole(writer, passing, answer)
}

// whole passes on an answer that is one message. The status of the server
// only reaches the client along with a message of the protocol: a bare 401
// or 404 would tell the client something about its sign-in or its session
// with the gateway, and both are fine.
func (handler *Handler) whole(writer http.ResponseWriter, passing exchange, answer *http.Response) int {
	content, problem := oneMessage(passing, answer)
	if problem != nil {
		return unavailable(writer, passing.message.ID, problem)
	}

	write(writer, answer.StatusCode, content)

	return answer.StatusCode
}

// oneMessage reads an answer that is one message, and says what is wrong
// with one that can't be passed on.
func oneMessage(passing exchange, answer *http.Response) ([]byte, humane.Error) {
	content, readErr := io.ReadAll(io.LimitReader(answer.Body, maxAnswer+1))

	_, isMessage := rpc.Parse(bytes.TrimSpace(content))
	refused := answer.StatusCode == http.StatusUnauthorized || answer.StatusCode == http.StatusForbidden

	switch {
	case readErr != nil:
		return nil, humane.New("The MCP server "+passing.key+" stopped in the middle of its answer.", "Try again.")
	case len(content) > maxAnswer:
		return nil, humane.New("The answer of the MCP server "+passing.key+" is larger than 16 MiB.", "Ask for less at once.")
	case refused && passing.server.Personal && answer.StatusCode == http.StatusForbidden:
		return nil, humane.New("The MCP server "+passing.key+" says your account there may not do this.",
			"Ask the owner of the data for access. If you connected with the wrong account, disconnect under Connections and connect again.")
	case refused:
		return nil, humane.New("The MCP server "+passing.key+" refused the gateway's sign-in.",
			"Ask an administrator to check `mcp.servers."+passing.key+".auth` and its credential.")
	case !isMessage:
		return nil, humane.New("The MCP server "+passing.key+" didn't answer as an MCP server does.",
			"Try again.", "Ask an administrator to check `mcp.servers."+passing.key+".url` if it keeps happening.")
	}

	return content, nil
}

// stream passes on a stream of events as it arrives. While the server is
// silent it sends comment lines, so that nothing between the client and the
// gateway takes the silence for a dead connection.
func (handler *Handler) stream(writer http.ResponseWriter, request *http.Request, body io.Reader, passing exchange) {
	writer.Header().Set("Content-Type", eventStream)
	writer.Header().Set("Cache-Control", "no-cache")
	writer.Header().Set("X-Accel-Buffering", "no")
	writer.WriteHeader(http.StatusOK)

	out := http.NewResponseController(writer)
	_ = out.Flush()

	chunks := make(chan []byte)
	done := request.Context().Done()

	// It ends with the server's stream, which the caller closes.
	go pump(body, chunks, done)

	ticker := time.NewTicker(handler.beat) //nolint:golint-sl,nolintlint // a pause between two comment lines. Nothing depends on when it ends.
	defer ticker.Stop()

	// tail is the end of what was written. A comment may only go between
	// two events.
	tail := []byte("\n\n")

	for {
		next := beat

		select {
		case chunk, open := <-chunks:
			if !open {
				return
			}

			next, tail = chunk, lastBytes(append(tail, chunk...))

			ticker.Reset(handler.beat)
		case <-ticker.C:
			if !betweenEvents(tail) {
				continue
			}
		case <-done:
			// A client that only sees its stream close can't tell an
			// administrator from a broken network. The answer to its
			// request says which it was, where an event can still start.
			if passing.opening.ended() && betweenEvents(tail) && len(passing.message.ID) > 0 {
				_, _ = writer.Write(append(append([]byte("event: message\ndata: "), rpc.Failure(passing.message.ID, rpc.Error{Code: rpc.CodeInvalidRequest, Message: endedText})...), "\n\n"...))
				_ = out.Flush()
			}

			return
		}

		if _, writeErr := writer.Write(next); writeErr != nil {
			return
		}

		_ = out.Flush()
	}
}

// betweenEvents reports whether what was written ends with an empty line.
func betweenEvents(tail []byte) bool {
	return bytes.HasSuffix(tail, []byte("\n\n")) || bytes.HasSuffix(tail, []byte("\r\n\r\n"))
}

// pump reads the stream into the channel until it ends or nobody listens.
func pump(body io.Reader, chunks chan<- []byte, done <-chan struct{}) {
	defer close(chunks)

	buffer := make([]byte, chunkSize)

	for {
		read, readErr := body.Read(buffer)
		if read > 0 {
			select {
			case chunks <- bytes.Clone(buffer[:read]):
			case <-done:
				return
			}
		}

		if readErr != nil {
			return
		}
	}
}

// lastBytes keeps enough of the end to see an empty line.
func lastBytes(written []byte) []byte {
	const keep = 4

	if len(written) > keep {
		return bytes.Clone(written[len(written)-keep:])
	}

	return written
}
