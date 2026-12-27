package endpoint_test

import (
	"bufio"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy/policytest"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	identitymocks "github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/access"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// replicas are gateways that share what Redis holds, in front of one
// server of each revision.
type replicas struct {
	gateways []*httptest.Server
	handlers []*endpoint.Handler
	modern   *mock.Server
	legacy   *mock.Server
	mail     *statemocks.Mailbox
	blocked  map[string]string
}

const (
	forms = `{"elicitation":{}}`
	links = `{"elicitation":{"form":{},"url":{}}}`
)

// newReplicas builds the gateways. A person has the given time to answer.
func newReplicas(t *testing.T, count int, wait time.Duration) *replicas {
	t.Helper()

	built := &replicas{modern: mock.NewModern(mock.WithDelay(60 * time.Millisecond)), legacy: mock.NewLegacy(mock.WithDelay(60 * time.Millisecond)), mail: &statemocks.Mailbox{}, blocked: map[string]string{}}

	modern, legacy := httptest.NewServer(built.modern), httptest.NewServer(built.legacy)
	t.Cleanup(modern.Close)
	t.Cleanup(legacy.Close)

	shared, mail := &statemocks.Shared{}, built.mail
	policy := access.New(config.MCP{Groups: map[string][]string{"open": {"modern", "legacy"}}}, policytest.Engine(t, "policy test.access: GatewayAccess@1\n\nwhen true {\n  servers(reason: everyone, groups: [\"open\"])\n}\n"))
	verifier := &identitymocks.Verifier{Principals: map[string]identity.Principal{evaToken: {ID: "mock:eva"}, benToken: {ID: "mock:ben"}}}

	for range count {
		// Every replica has its own connections and its own memory.
		doer := dial.NewClient(dial.WithPrivate(true))
		servers := map[string]endpoint.Server{
			"modern": {Client: upstream.New("modern", modern.URL, doer, upstream.WithSharedSessions(shared)), Title: "Modern"},
			"legacy": {Client: upstream.New("legacy", legacy.URL, doer, upstream.WithSharedSessions(shared), upstream.WithTimeout(20*time.Second)), Title: "Legacy"},
		}

		mux := http.NewServeMux()
		handler := endpoint.New(verifier, servers, policy, otelzap.New(zap.NewNop()), endpoint.WithBlocked(func() map[string]string { return built.blocked }),
			endpoint.WithInput(mail, shared), endpoint.WithInputWait(wait, 5*time.Millisecond), endpoint.WithKeepAlive(40*time.Millisecond))
		handler.Register(mux)

		built.handlers = append(built.handlers, handler)

		gateway := httptest.NewServer(mux)
		t.Cleanup(gateway.Close)

		built.gateways = append(built.gateways, gateway)
	}

	return built
}

// seen is what a client saw of one request: the server's questions,
// in order, and the answer.
type seen struct {
	status int
	asked  []rpc.Message
	final  rpc.Message
	raw    string
}

// post sends one message to a replica and reads the answer as it comes.
// Each question of the server goes to answer while the request is open.
func (built *replicas) post(t *testing.T, at int, path, token string, header map[string]string, body string, answer func(rpc.Message)) seen {
	t.Helper()

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, strings.TrimSuffix(built.gateways[at].URL+"/mcp/"+path, "/"), strings.NewReader(body))
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Accept", "application/json, text/event-stream")

	for name, value := range header {
		request.Header.Set(name, value)
	}

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatalf("sending: %v", sendErr)
	}

	defer func() { _ = response.Body.Close() }()

	got := seen{status: response.StatusCode}

	if !strings.HasPrefix(response.Header.Get("Content-Type"), "text/event-stream") {
		content, _ := io.ReadAll(response.Body)
		got.raw = string(content)
		got.final, _ = rpc.Parse(content)

		return got
	}

	lines := bufio.NewScanner(response.Body)
	lines.Buffer(make([]byte, 1<<20), 1<<20)

	for lines.Scan() {
		got.raw += lines.Text() + "\n"

		data, isData := strings.CutPrefix(lines.Text(), "data: ")
		message, isMessage := rpc.Parse([]byte(data))

		switch {
		case !isData || !isMessage:
		case message.IsRequest():
			got.asked = append(got.asked, message)

			if answer != nil {
				answer(message)
			}
		case message.IsResponse():
			got.final = message

			return got
		}
	}

	return got
}

// older is a client of a revision with sessions.
type older struct {
	built   *replicas
	path    string
	token   string
	session map[string]string
}

// connect runs the handshake of a client that says what it can show.
func (built *replicas) connect(t *testing.T, path, token, version, capabilities string) *older {
	t.Helper()

	request, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, strings.TrimSuffix(built.gateways[0].URL+"/mcp/"+path, "/"), strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"`+version+`","capabilities":`+capabilities+`,"clientInfo":{"name":"test","version":"1"}}}`))
	request.Header.Set("Authorization", "Bearer "+token)

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Fatalf("initialize: %v", sendErr)
	}

	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK || response.Header.Get(rpc.HeaderSession) == "" {
		t.Fatalf("initialize: status %d", response.StatusCode)
	}

	return &older{built: built, path: path, token: token, session: map[string]string{rpc.HeaderSession: response.Header.Get(rpc.HeaderSession), rpc.HeaderVersion: version}}
}

// call calls a tool at one replica and answers the server's questions at
// another, with the names in order.
func (client *older) call(t *testing.T, at, answerAt int, tool, arguments string, answers ...string) seen {
	t.Helper()

	return client.built.post(t, at, client.path, client.token, client.session,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"`+tool+`","arguments":`+arguments+`}}`, func(asked rpc.Message) {
			if len(answers) == 0 {
				return
			}

			result := answers[0]
			answers = answers[1:]

			sent := client.built.post(t, answerAt, client.path, client.token, client.session, `{"jsonrpc":"2.0","id":`+string(asked.ID)+`,"result":`+result+`}`, nil)
			if sent.status != http.StatusAccepted {
				t.Errorf("the answer to a question: status %d, body %s", sent.status, sent.raw)
			}
		})
}

func named(name string) string {
	return `{"action":"accept","content":{"name":"` + name + `"}}`
}

// modernCall calls a tool as a client without sessions.
func (built *replicas) modernCall(t *testing.T, at int, path, token, capabilities, params string) seen {
	t.Helper()

	meta := `"_meta":{"` + rpc.MetaVersion + `":"` + rpc.Stateless + `","` + rpc.MetaCapabilities + `":` + capabilities + `}`

	return built.post(t, at, path, token, modernHeader(rpc.MethodToolsCall), `{"jsonrpc":"2.0","id":`+params[:1]+`,"method":"tools/call","params":{`+params[2:]+`,`+meta+`}}`, nil)
}

// needs reads a result that asks for input.
func needs(t *testing.T, got seen) (map[string]rpc.Message, string) {
	t.Helper()

	var result struct {
		Type     string                 `json:"resultType"`
		Requests map[string]rpc.Message `json:"inputRequests"`
		State    string                 `json:"requestState"`
	}

	if decodeErr := json.Unmarshal(got.final.Result, &result); decodeErr != nil || result.Type != "input_required" {
		t.Fatalf("the answer asks for nothing: status %d, %s", got.status, got.raw)
	}

	return result.Requests, result.State
}

func said(got seen) string {
	var result struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}

	_ = json.Unmarshal(got.final.Result, &result)

	if len(result.Content) == 0 {
		return ""
	}

	return result.Content[0].Text
}

// An older client gets the questions of either kind of server as requests
// on its stream, with IDs of the gateway, and its answers find the call
// from another replica, at the server's address and at the combined one.
func TestAnOlderClientIsAsked(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		path   string
		tool   string
		server string
	}{
		{name: "by a modern server", path: "modern", tool: "ask", server: "modern"},
		{name: "by an older server", path: "legacy", tool: "ask", server: "legacy"},
		{name: "by a modern server at the combined address", path: all, tool: "modern_ask", server: "modern"},
		{name: "by an older server at the combined address", path: all, tool: "legacy_ask", server: "legacy"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			built := newReplicas(t, 2, 10*time.Second)
			client := built.connect(t, tc.path, evaToken, "2025-06-18", forms)

			got := client.call(t, 0, 1, tc.tool, `{"questions":2}`, named("eva"), named("ben"))

			if got.status != http.StatusOK || said(got) != "hello eva and ben" || string(got.final.ID) != "5" {
				t.Fatalf("status %d, said %q, ID %s, stream:\n%s", got.status, said(got), got.final.ID, got.raw)
			}

			if len(got.asked) != 2 {
				t.Fatalf("the client was asked %d times, want 2:\n%s", len(got.asked), got.raw)
			}

			for _, asked := range got.asked {
				if asked.Method != rpc.MethodElicit || !strings.HasPrefix(rpc.Text(asked.ID), "aigw-in.") || !strings.Contains(string(asked.Params), "What is your name?") {
					t.Errorf("a question: %s %s %s", asked.ID, asked.Method, asked.Params)
				}
			}

			if got.asked[0].ID == nil || string(got.asked[0].ID) == string(got.asked[1].ID) {
				t.Errorf("two questions have the ID %s", got.asked[0].ID)
			}
		})
	}
}

// What the servers got: a modern one the call again with the answers and
// its own state, and the client's capabilities with every call. An older
// one the capabilities at the handshake and the answer under its own ID.
func TestWhatAServerGetsOfAnAnswer(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, 2, 10*time.Second)

	built.connect(t, "modern", evaToken, "2025-06-18", forms).call(t, 0, 1, "ask", `{}`, named("eva"))

	var calls []mock.Received

	for _, received := range built.modern.Received() {
		if received.Method == rpc.MethodToolsCall {
			calls = append(calls, received)
		}
	}

	if len(calls) != 2 {
		t.Fatalf("the modern server got %d calls, want the call and the call with the answer", len(calls))
	}

	first, _ := rpc.Parse(calls[0].Body)
	second, _ := rpc.Parse(calls[1].Body)

	if rpc.InputOf(rpc.Meta(first.Params, rpc.MetaCapabilities)) != rpc.InputForm || strings.Contains(string(first.Params), "inputResponses") {
		t.Errorf("the first call: %s", first.Params)
	}

	if !strings.Contains(string(second.Params), `"inputResponses":{"name":{"action":"accept","content":{"name":"eva"}}}`) ||
		!strings.Contains(string(second.Params), `"requestState":"names:"`) || string(second.ID) == string(first.ID) {
		t.Errorf("the second call: %s %s", second.ID, second.Params)
	}

	built.connect(t, "legacy", evaToken, "2025-11-25", links).call(t, 1, 0, "ask", `{}`, named("eva"))

	var handshake, answer string

	for _, received := range built.legacy.Received() {
		message, _ := rpc.Parse(received.Body)

		switch {
		case received.Method == rpc.MethodInitialize:
			handshake = string(message.Params)
		case message.IsResponse():
			answer = string(received.Body)
		}
	}

	if !strings.Contains(handshake, `"capabilities":{"elicitation":{"form":{},"url":{}}}`) {
		t.Errorf("the handshake with the older server: %s", handshake)
	}

	if !strings.Contains(answer, `"id":"ask-`) || !strings.Contains(answer, `"name":"eva"`) {
		t.Errorf("the answer the older server got: %s", answer)
	}
}

// A client without sessions gets an older server's question as a result,
// and continues the call with its next request, on any replica. The call
// stays open at the replica that got it.
func TestAModernClientIsAskedByAnOlderServer(t *testing.T) {
	t.Parallel()

	for _, path := range []string{"legacy", all} {
		t.Run("at /mcp/"+path, func(t *testing.T) {
			t.Parallel()

			built := newReplicas(t, 2, 10*time.Second)

			tool := "ask"
			if path == all {
				tool = "legacy_ask"
			}

			first := built.modernCall(t, 0, path, evaToken, forms, `7,"name":"`+tool+`","arguments":{"questions":2}`)

			requests, state := needs(t, first)
			if requests["input"].Method != rpc.MethodElicit || !strings.Contains(string(requests["input"].Params), "What is your name?") || !strings.HasPrefix(state, "aigw-park.") || string(first.final.ID) != "7" {
				t.Fatalf("the first answer: %s", first.raw)
			}

			// Somebody else, and the same person at another server, don't get
			// at the call.
			if other := built.modernCall(t, 1, path, benToken, forms, `8,"name":"`+tool+`","arguments":{},"inputResponses":{"input":`+named("mallory")+`},"requestState":"`+state+`"`); other.final.Error == nil ||
				!strings.Contains(other.final.Error.Message, "no longer waits") {
				t.Errorf("another person continued the call: %s", other.raw)
			}

			second := built.modernCall(t, 1, path, evaToken, forms, `8,"name":"`+tool+`","arguments":{"questions":2},"inputResponses":{"input":`+named("eva")+`},"requestState":"`+state+`"`)

			again, sameState := needs(t, second)
			if again["input"].Method != rpc.MethodElicit || sameState != state || string(second.final.ID) != "8" {
				t.Fatalf("the second answer: %s", second.raw)
			}

			third := built.modernCall(t, 0, path, evaToken, forms, `9,"name":"`+tool+`","arguments":{"questions":2},"inputResponses":{"input":`+named("ben")+`},"requestState":"`+state+`"`)
			if said(third) != "hello eva and ben" || string(third.final.ID) != "9" {
				t.Fatalf("the last answer: %s", third.raw)
			}

			// The call is over, and its state opens nothing anymore.
			late := built.modernCall(t, 0, path, evaToken, forms, `3,"name":"`+tool+`","arguments":{},"inputResponses":{"input":`+named("eva")+`},"requestState":"`+state+`"`)
			if late.final.Error == nil || !strings.Contains(late.final.Error.Message, "no longer waits") {
				t.Errorf("a finished call was continued: %s", late.raw)
			}

			calls := 0

			for _, received := range built.legacy.Received() {
				if received.Method == rpc.MethodToolsCall {
					calls++
				}
			}

			if calls != 1 {
				t.Errorf("the older server got %d calls, want the one that stayed open", calls)
			}
		})
	}
}

// Between a client and a server of the modern revision nothing is
// converted: the server's state is the client's to send back.
func TestAModernServerAsksAModernClientItself(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, 2, 10*time.Second)

	first := built.modernCall(t, 0, "modern", evaToken, forms, `7,"name":"ask","arguments":{}`)

	requests, state := needs(t, first)
	if requests["name"].Method != rpc.MethodElicit || state != "names:" {
		t.Fatalf("the first answer: %s", first.raw)
	}

	second := built.modernCall(t, 1, "modern", evaToken, forms, `8,"name":"ask","arguments":{},"inputResponses":{"name":`+named("eva")+`},"requestState":"names:"`)
	if said(second) != "hello eva" {
		t.Errorf("the second answer: %s", second.raw)
	}
}

// A server only asks what the client can show. The gateway passes that on
// as the client said it, and says nothing if it can't carry the answers.
func TestAClientThatCannotBeAsked(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, 1, 10*time.Second)

	for _, server := range []string{"modern", "legacy"} {
		if got := built.connect(t, server, evaToken, "2025-06-18", `{}`).call(t, 0, 0, "ask", `{}`); said(got) != "nobody to ask" || len(got.asked) != 0 {
			t.Errorf("an older client at %s: %s", server, got.raw)
		}

		if got := built.modernCall(t, 0, server, evaToken, `{}`, `7,"name":"ask","arguments":{}`); said(got) != "nobody to ask" {
			t.Errorf("a modern client at %s: %s", server, got.raw)
		}

		// Forms, but no links.
		if got := built.connect(t, server, evaToken, "2025-06-18", forms).call(t, 0, 0, "link", `{}`); said(got) != "nobody to ask" {
			t.Errorf("an older client without links at %s: %s", server, got.raw)
		}
	}

	// A gateway without Redis for the answers.
	plain := newStack(t)

	_, header, _ := plain.send(t, "modern", evaToken, nil,
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":`+forms+`,"clientInfo":{"name":"test","version":"1"}}}`)

	status, _, body := plain.send(t, "modern", evaToken, map[string]string{rpc.HeaderSession: header.Get(rpc.HeaderSession)},
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"ask","arguments":{}}}`)
	if status != http.StatusOK || textOf(t, body) != "nobody to ask" {
		t.Errorf("a gateway that can't carry answers: status %d, body %s", status, body)
	}
}

// A link to open is an error in revision 2025-11-25 and a result that
// asks for input in the modern one.
func TestALinkToOpen(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, 2, 10*time.Second)

	// A modern client and an older server.
	first := built.modernCall(t, 0, "legacy", evaToken, links, `7,"name":"link","arguments":{}`)

	requests, state := needs(t, first)
	if requests["link-1"].Method != rpc.MethodElicit || !strings.Contains(string(requests["link-1"].Params), mock.LinkURL) || state != "" {
		t.Fatalf("a modern client at an older server: %s", first.raw)
	}

	if second := built.modernCall(t, 1, "legacy", evaToken, links, `8,"name":"link","arguments":{},"inputResponses":{"link-1":{"action":"accept"}}`); said(second) != "linked" {
		t.Errorf("the call after the link: %s", second.raw)
	}

	// An older client and a modern server.
	client := built.connect(t, "modern", evaToken, "2025-11-25", links)

	got := client.call(t, 0, 1, "link", `{}`, `{"action":"accept"}`)
	if said(got) != "linked: accept" || len(got.asked) != 1 || !strings.Contains(string(got.asked[0].Params), `"mode":"url"`) || !strings.Contains(string(got.asked[0].Params), mock.LinkURL) {
		t.Errorf("an older client at a modern server: %s", got.raw)
	}

	// An older client and an older server speak the same.
	same := built.connect(t, "legacy", benToken, "2025-11-25", links).call(t, 0, 1, "link", `{}`)
	if same.final.Error == nil || same.final.Error.Code != rpc.CodeURLRequired || !strings.Contains(string(same.final.Error.Data), mock.LinkURL) {
		t.Errorf("an older client at an older server: %s", same.raw)
	}
}

// A question nobody answers ends the call with words for the person, and
// the server hears that nobody waits anymore.
func TestAQuestionNobodyAnswers(t *testing.T) {
	t.Parallel()

	// The server hears it after the client does.
	canceled := func(built *replicas) bool {
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			for _, received := range built.legacy.Received() {
				if received.Method == rpc.MethodCancelled {
					return true
				}
			}
		}

		return false
	}

	t.Run("an older client", func(t *testing.T) {
		t.Parallel()

		built := newReplicas(t, 1, 150*time.Millisecond)

		for _, server := range []string{"modern", "legacy"} {
			got := built.connect(t, server, evaToken, "2025-06-18", forms).call(t, 0, 0, "ask", `{}`)
			if got.final.Error == nil || !strings.Contains(got.final.Error.Message, "Nobody answered what the MCP server "+server+" asked.") || string(got.final.ID) != "5" {
				t.Errorf("at %s: %s", server, got.raw)
			}
		}

		if !canceled(built) {
			t.Error("the older server was not told that the call is over")
		}
	})

	t.Run("a modern client", func(t *testing.T) {
		t.Parallel()

		built := newReplicas(t, 2, 150*time.Millisecond)

		_, state := needs(t, built.modernCall(t, 0, "legacy", evaToken, forms, `7,"name":"ask","arguments":{}`))

		if !canceled(built) {
			t.Fatal("the older server was not told that the call is over")
		}

		late := built.modernCall(t, 1, "legacy", evaToken, forms, `8,"name":"ask","arguments":{},"inputResponses":{"input":`+named("eva")+`},"requestState":"`+state+`"`)
		if late.final.Error == nil || !strings.Contains(late.final.Error.Message, "no longer waits for this answer") {
			t.Errorf("an answer that came too late: %s", late.raw)
		}
	})
}

// A client that can be asked gets everything else as a client that can't:
// answers in one piece, streams with their progress, and errors.
func TestACallWithoutAQuestionIsTheSameEitherWay(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, 1, 10*time.Second)

	for _, server := range []string{"modern", "legacy"} {
		for _, params := range []string{`7,"name":"echo","arguments":{"text":"hello"}`, `7,"name":"slow","arguments":{}`, `7,"name":"nothing","arguments":{}`} {
			plain := built.modernCall(t, 0, server, evaToken, `{}`, params)
			asked := built.modernCall(t, 0, server, evaToken, forms, params)

			if plain.status != asked.status || plain.raw != asked.raw || plain.raw == "" {
				t.Errorf("%s at %s:\nwithout: %d %s\nwith:    %d %s", params, server, plain.status, plain.raw, asked.status, asked.raw)
			}
		}

		client, same := built.connect(t, server, evaToken, "2025-06-18", `{}`), built.connect(t, server, evaToken, "2025-06-18", forms)

		for _, tool := range []string{"echo", "slow", "nothing"} {
			plain, asked := client.call(t, 0, 0, tool, `{"text":"hello"}`), same.call(t, 0, 0, tool, `{"text":"hello"}`)

			if plain.status != asked.status || plain.raw != asked.raw || plain.raw == "" {
				t.Errorf("%s at %s for an older client:\nwithout: %d %s\nwith:    %d %s", tool, server, plain.status, plain.raw, asked.status, asked.raw)
			}
		}
	}
}

// An answer no call waits for is taken and dropped. Otherwise anybody
// with a token could fill Redis.
func TestAnAnswerNobodyWaitsFor(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, 1, 10*time.Second)
	client := built.connect(t, "modern", evaToken, "2025-06-18", forms)

	sent := built.post(t, 0, "modern", evaToken, client.session, `{"jsonrpc":"2.0","id":"aigw-in.0123456789abcdef0123456789abcdef.1","result":`+named("eva")+`}`, nil)
	if sent.status != http.StatusAccepted {
		t.Errorf("status %d, body %s", sent.status, sent.raw)
	}

	if keys := built.mail.Keys(); len(keys) != 0 {
		t.Errorf("the answer was kept at %v", keys)
	}

	for _, received := range built.modern.Received() {
		if message, _ := rpc.Parse(received.Body); message.IsResponse() {
			t.Errorf("the server got the answer: %s", received.Body)
		}
	}
}

// What an administrator stops ends a call that waits for an answer, as
// it ends a request under way.
func TestAnAdministratorEndsAParkedCall(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, 2, 10*time.Second)

	_, state := needs(t, built.modernCall(t, 0, "legacy", evaToken, forms, `7,"name":"ask","arguments":{}`))

	// The request that brought the call is over a moment after its
	// answer, and the parked call was under way before it.
	for deadline := time.Now().Add(5 * time.Second); built.handlers[0].Open() != 1 && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}

	if open := built.handlers[0].Open(); open != 1 {
		t.Fatalf("%d calls are under way at the replica that holds one", open)
	}

	built.blocked["mock:ben"] = "somebody else"

	if ended := built.handlers[0].Sweep(t.Context()); ended != 0 {
		t.Fatalf("a sweep for somebody else ended %d calls", ended)
	}

	built.blocked = map[string]string{"mock:eva": "left"}

	if ended := built.handlers[0].Sweep(t.Context()); ended != 1 {
		t.Fatalf("the sweep ended %d calls, want the parked one", ended)
	}

	told := false

	// The call leaves the ones under way a moment after the server heard.
	for deadline := time.Now().Add(5 * time.Second); (!told || built.handlers[0].Open() != 0) && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		for _, received := range built.legacy.Received() {
			told = told || received.Method == rpc.MethodCancelled
		}
	}

	if !told || built.handlers[0].Open() != 0 {
		t.Errorf("the server was told: %v, calls under way: %d", told, built.handlers[0].Open())
	}

	built.blocked = map[string]string{}

	late := built.modernCall(t, 1, "legacy", evaToken, forms, `8,"name":"ask","arguments":{},"inputResponses":{"input":`+named("eva")+`},"requestState":"`+state+`"`)
	if late.final.Error == nil || !strings.Contains(late.final.Error.Message, "no longer waits") {
		t.Errorf("an ended call was continued: %s", late.raw)
	}
}
