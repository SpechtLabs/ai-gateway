package upstream_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
)

type secret string

func (value secret) Token(context.Context) (string, humane.Error) { return string(value), nil }

// older is a client for a fake server of the older transport.
func older(t *testing.T, options ...upstream.Option) (*upstream.Client, *mock.SSE) {
	t.Helper()

	fake := mock.NewSSE(mock.WithDelay(50 * time.Millisecond))
	server := httptest.NewServer(fake)

	t.Cleanup(func() {
		fake.Drop()
		server.Close()
	})

	return upstream.New("old", server.URL+"/sse", dial.NewClient(dial.WithPrivate(true)), append([]upstream.Option{upstream.WithSSE()}, options...)...), fake
}

func call(owner string, id int, tool, arguments string) upstream.Call {
	body := `{"jsonrpc":"2.0","id":` + string(rune('0'+id)) + `,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + arguments + `}}`
	message, _ := rpc.Parse([]byte(body))

	return upstream.Call{Owner: owner, User: "mock:eva", Message: message, Body: []byte(body)}
}

// answered sends a call and returns the message that came back.
func answered(t *testing.T, client *upstream.Client, sent upstream.Call) rpc.Message {
	t.Helper()

	answer, sendErr := client.Send(t.Context(), sent)
	if sendErr != nil {
		t.Fatalf("Send() = %s", sendErr.Display())
	}

	defer func() { _ = answer.Body.Close() }()

	content, _ := io.ReadAll(answer.Body)

	message, isMessage := rpc.Parse(content)
	if answer.StatusCode != http.StatusOK || !isMessage || answer.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %s, want one JSON message", answer.StatusCode, content)
	}

	return message
}

func TestAServerOfTheOlderTransport(t *testing.T) {
	t.Parallel()

	client, fake := older(t, upstream.WithCredential(secret("shared"), ""))

	facts, describeErr := client.Describe(t.Context(), "eva", "mock:eva", 0)
	if describeErr != nil || facts.Modern || facts.Version != "2024-11-05" || facts.Instructions == "" {
		t.Fatalf("Describe() = %+v, %v", facts, describeErr)
	}

	echoed := answered(t, client, call("eva", 7, "echo", `{"text":"hello"}`))
	if string(echoed.ID) != "7" || !strings.Contains(string(echoed.Result), "hello") {
		t.Errorf("got %s with the ID %s, want the client's own ID and the text", echoed.Result, echoed.ID)
	}

	// The stream and every post carry the credential.
	if who := answered(t, client, call("eva", 8, "whoami", `{}`)); !strings.Contains(string(who.Result), "Bearer shared") {
		t.Errorf("the server saw %s, want the gateway's credential", who.Result)
	}

	// A tool that reports progress first: the answer is the result.
	if slow := answered(t, client, call("eva", 9, "slow", `{}`)); !strings.Contains(string(slow.Result), "done") {
		t.Errorf("got %s, want the result after the progress", slow.Result)
	}

	if opened, _ := fake.Opened(); opened != 1 {
		t.Errorf("%d streams were opened, want one for all calls of the owner", opened)
	}

	methods := make([]string, 0, 5)
	for _, got := range fake.Received() {
		methods = append(methods, got.Method)
	}

	if strings.Join(methods, " ") != "initialize notifications/initialized tools/call tools/call tools/call" {
		t.Errorf("the server got %v, want the handshake once and then the calls", methods)
	}

	// A notification gets no answer, and 202 as the newer transport gives.
	notice, _ := rpc.Parse([]byte(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":3}}`))                                                                                                                                    //nolint:misspell // the protocol spells it this way
	if answer, sendErr := client.Send(t.Context(), upstream.Call{Owner: "eva", User: "mock:eva", Message: notice, Body: []byte(`{"jsonrpc":"2.0","method":"notifications/cancelled"}`)}); sendErr != nil || answer.StatusCode != http.StatusAccepted { //nolint:misspell // as above
		t.Errorf("a notification got %v, %v", answer, sendErr)
	}
}

func TestTwoClientsOfOnePersonCountAlike(t *testing.T) {
	t.Parallel()

	client, _ := older(t)

	// Both use the ID 1 at the same moment, on one stream.
	texts := []string{"first", "second", "third", "fourth"}
	got := make([]string, len(texts))

	var group sync.WaitGroup

	for index, text := range texts {
		group.Go(func() {
			got[index] = string(answered(t, client, call("eva", 1, "echo", `{"text":"`+text+`"}`)).Result)
		})
	}

	group.Wait()

	for index, text := range texts {
		if !strings.Contains(got[index], text) {
			t.Errorf("the call with %q got %s", text, got[index])
		}
	}
}

func TestAStreamTheServerDropped(t *testing.T) {
	t.Parallel()

	client, fake := older(t)

	answered(t, client, call("eva", 1, "echo", `{"text":"before"}`))
	answered(t, client, call("ben", 1, "echo", `{"text":"before"}`))

	fake.Drop()

	// The owner's next call opens a new stream and goes through.
	if after := answered(t, client, call("eva", 2, "echo", `{"text":"after"}`)); !strings.Contains(string(after.Result), "after") {
		t.Errorf("got %s", after.Result)
	}

	if opened, _ := fake.Opened(); opened != 3 {
		t.Errorf("%d streams were opened, want two and one more after the drop", opened)
	}

	client.Close(t.Context(), "eva", "mock:eva")

	deadline := time.Now().Add(5 * time.Second) //nolint:golint-sl,nolintlint // a test waits for a connection to close

	for {
		if _, open := fake.Opened(); open == 0 || time.Now().After(deadline) { //nolint:golint-sl,nolintlint // as above
			if open != 0 {
				t.Errorf("%d streams are open after closing, want none", open)
			}

			break
		}

		time.Sleep(10 * time.Millisecond)
	}
}

func TestAServerThatPointsElsewhere(t *testing.T) {
	t.Parallel()

	var posted int

	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { posted++ }))
	t.Cleanup(elsewhere.Close)

	cases := map[string]string{
		"another host":    elsewhere.URL + "/messages",
		"nothing at all":  "",
		"no stream":       "-",
		"an endless wait": "never",
	}

	for name, endpoint := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				if endpoint == "-" {
					_ = json.NewEncoder(writer).Encode(map[string]string{"hello": "world"})

					return
				}

				writer.Header().Set("Content-Type", "text/event-stream")
				writer.WriteHeader(http.StatusOK)
				_ = http.NewResponseController(writer).Flush()

				if endpoint != "never" {
					_, _ = writer.Write([]byte("event: endpoint\ndata: " + endpoint + "\n\n"))
					_ = http.NewResponseController(writer).Flush()
				}

				<-request.Context().Done()
			}))
			t.Cleanup(server.Close)

			client := upstream.New("old", server.URL, dial.NewClient(dial.WithPrivate(true)), upstream.WithSSE(), upstream.WithCredential(secret("shared"), ""))

			ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
			defer cancel()

			if _, sendErr := client.Send(ctx, call("eva", 1, "echo", `{}`)); sendErr == nil {
				t.Fatal("the call went through")
			}
		})
	}

	if posted != 0 {
		t.Errorf("the gateway posted %d times to a host the server named, with its credential", posted)
	}
}
