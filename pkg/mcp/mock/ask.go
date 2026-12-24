package mock

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
)

// question is what the tool `ask` wants to know.
const question = `{"mode":"form","message":"What is your name?","requestedSchema":{"type":"object","properties":{"name":{"type":"string"}},"required":["name"]}}`

// LinkURL is the link the tool `link` wants a person to open.
const LinkURL = "https://example.com/connect"

// nobody is what a tool answers whose client can't show what it needs.
const nobody = "nobody to ask"

// asking is what a call of `ask` or `link` carries.
type asking struct {
	Arguments struct {
		Questions int `json:"questions"`
	} `json:"arguments"`
	Responses map[string]elicited `json:"inputResponses"`
	State     string              `json:"requestState"`
}

// elicited is a person's answer.
type elicited struct {
	Action  string `json:"action"`
	Content struct {
		Name string `json:"name"`
	} `json:"content"`
}

func (given elicited) name() string {
	if given.Action != "accept" {
		return "(" + given.Action + ")"
	}

	return given.Content.Name
}

// ask greets the person by the name it asks them for. A server of the
// modern revision asks in its answer and reads the answer in the next
// call. One of the older revisions asks on the call's stream and waits.
func (server *Server) ask(writer http.ResponseWriter, request *http.Request, message rpc.Message) {
	var params asking

	_ = json.Unmarshal(message.Params, &params)

	questions := max(1, params.Arguments.Questions)

	if !server.modern {
		server.askOnStream(writer, request, message, questions)

		return
	}

	// The state says how many answers came before this one.
	names := []string{}
	if before := strings.TrimPrefix(params.State, "names:"); before != "" {
		names = strings.Split(before, ",")
	}

	if given, answered := params.Responses["name"]; answered {
		names = append(names, given.name())
	}

	switch {
	case rpc.InputOf(rpc.Meta(message.Params, rpc.MetaCapabilities))&rpc.InputForm == 0:
		reply(writer, http.StatusOK, rpc.Result(message.ID, text(nobody)))
	case len(names) < questions:
		state, _ := json.Marshal("names:" + strings.Join(names, ","))
		reply(writer, http.StatusOK, rpc.Result(message.ID, json.RawMessage(
			`{"resultType":"input_required","inputRequests":{"name":{"method":"`+rpc.MethodElicit+`","params":`+question+`}},"requestState":`+string(state)+`}`)))
	default:
		reply(writer, http.StatusOK, rpc.Result(message.ID, text("hello "+strings.Join(names, " and "))))
	}
}

// askOnStream is `ask` for the older revisions.
func (server *Server) askOnStream(writer http.ResponseWriter, request *http.Request, message rpc.Message, questions int) {
	server.mutex.Lock()
	shows := server.shows[request.Header.Get(rpc.HeaderSession)]
	server.mutex.Unlock()

	if shows&rpc.InputForm == 0 {
		reply(writer, http.StatusOK, rpc.Result(message.ID, text(nobody)))

		return
	}

	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)

	out := http.NewResponseController(writer)
	names := []string{}

	for number := range questions {
		id := `"ask-` + newID() + "-" + strconv.Itoa(number) + `"`
		waiting := make(chan rpc.Message, 1)

		server.mutex.Lock()
		server.answers[id] = waiting
		server.mutex.Unlock()

		_, _ = writer.Write([]byte("event: message\ndata: {\"jsonrpc\":\"2.0\",\"id\":" + id + ",\"method\":\"" + rpc.MethodElicit + "\",\"params\":" + question + "}\n\n"))
		_ = out.Flush()

		select {
		case answer := <-waiting:
			var given elicited

			_ = json.Unmarshal(answer.Result, &given)

			names = append(names, given.name())
		case <-request.Context().Done():
			return
		}
	}

	_, _ = writer.Write(append(append([]byte("event: message\ndata: "), rpc.Result(message.ID, text("hello "+strings.Join(names, " and ")))...), "\n\n"...))
	_ = out.Flush()
}

// link answers once the person has opened a link, which the fake takes
// as done when the call comes again. A server of the older revisions
// says so with an error, a modern one with a result that asks for input.
func (server *Server) link(writer http.ResponseWriter, request *http.Request, message rpc.Message) {
	elicitation := `{"mode":"url","elicitationId":"link-1","url":"` + LinkURL + `","message":"Connect your account."}`

	if server.modern {
		var params asking

		_ = json.Unmarshal(message.Params, &params)

		switch {
		case rpc.InputOf(rpc.Meta(message.Params, rpc.MetaCapabilities))&rpc.InputURL == 0:
			reply(writer, http.StatusOK, rpc.Result(message.ID, text(nobody)))
		case params.State == "":
			reply(writer, http.StatusOK, rpc.Result(message.ID, json.RawMessage(
				`{"resultType":"input_required","inputRequests":{"connect":{"method":"`+rpc.MethodElicit+`","params":`+elicitation+`}},"requestState":"opened"}`)))
		default:
			reply(writer, http.StatusOK, rpc.Result(message.ID, text("linked: "+params.Responses["connect"].Action)))
		}

		return
	}

	session := request.Header.Get(rpc.HeaderSession)

	server.mutex.Lock()
	shows, linked := server.shows[session], server.linked[session]
	server.linked[session] = true
	server.mutex.Unlock()

	switch {
	case shows&rpc.InputURL == 0:
		reply(writer, http.StatusOK, rpc.Result(message.ID, text(nobody)))
	case !linked:
		reply(writer, http.StatusOK, rpc.Failure(message.ID, rpc.Error{
			Code: rpc.CodeURLRequired, Message: "This request requires more information.", Data: json.RawMessage(`{"elicitations":[` + elicitation + `]}`),
		}))
	default:
		reply(writer, http.StatusOK, rpc.Result(message.ID, text("linked")))
	}
}
