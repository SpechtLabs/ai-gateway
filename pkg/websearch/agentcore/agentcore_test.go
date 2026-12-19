package agentcore_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"

	sdk "github.com/aws/aws-sdk-go-v2/aws"

	"github.com/spechtlabs/ai-gateway/pkg/credential/aws"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/agentcore"
)

// secret is a query that must not show up in an error.
const secret = "marker-query"

type keys struct{}

func (keys) Retrieve(context.Context) (sdk.Credentials, error) {
	return sdk.Credentials{AccessKeyID: "ASIAEXAMPLE", SecretAccessKey: "secret", SessionToken: "session"}, nil
}

// gateway is a fake AgentCore gateway.
type gateway struct {
	lock   sync.Mutex
	calls  []string
	answer func(method string, params map[string]any) (int, string)
}

func (gateway *gateway) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	body, _ := io.ReadAll(request.Body)

	var call struct {
		JSONRPC string         `json:"jsonrpc"`
		ID      int            `json:"id"`
		Method  string         `json:"method"`
		Params  map[string]any `json:"params"`
	}

	signed := strings.Contains(request.Header.Get("Authorization"), "/eu-central-1/bedrock-agentcore/aws4_request") && request.Header.Get("X-Amz-Security-Token") == "session"
	if !signed || json.Unmarshal(body, &call) != nil || call.JSONRPC != "2.0" || request.URL.Path != "/mcp" ||
		request.Header.Get("Accept") != "application/json, text/event-stream" || request.Header.Get("MCP-Protocol-Version") != "2025-11-25" {
		writer.WriteHeader(http.StatusForbidden)

		return
	}

	gateway.lock.Lock()
	gateway.calls = append(gateway.calls, call.Method)
	gateway.lock.Unlock()

	status, answer := gateway.answer(call.Method, call.Params)
	writer.WriteHeader(status)
	_, _ = io.WriteString(writer, answer)
}

const (
	toolsOne = `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"other___tool"}],"nextCursor":"more"}}`
	toolsTwo = `{"jsonrpc":"2.0","id":1,"result":{"tools":[{"name":"amazon-web-search___WebSearch"}]}}`
)

// pages is the example of the documentation.
func pages() string {
	inner := `{"id":"824f89d0","results":[{"text":"Python 3.13 was released","publishedDate":"2024-10-07","url":"https://example.com/python","title":"Highlights"},{"text":"Only a text"}]}`
	text, _ := json.Marshal(inner)

	return fmt.Sprintf(`{"jsonrpc":"2.0","id":1,"result":{"isError":false,"content":[{"type":"text","text":%s}]}}`, text)
}

func tools(params map[string]any) (int, string) {
	if params["cursor"] == "more" {
		return http.StatusOK, toolsTwo
	}

	return http.StatusOK, toolsOne
}

func TestSearch(t *testing.T) {
	t.Parallel()

	want := []websearch.Result{{URL: "https://example.com/python", Title: "Highlights", Text: "Python 3.13 was released", Published: "2024-10-07"}, {Text: "Only a text"}}

	cases := []struct {
		name, answer string
		status       int
		problem      string
	}{
		{name: "json", answer: pages()},
		{name: "event stream", answer: "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\"}\n\nevent: message\ndata: " + pages() + "\n\n"},
		{name: "tool error", answer: `{"result":{"isError":true,"content":[{"type":"text","text":"` + secret + `"}]}}`, problem: "reported an error"},
		{name: "protocol error", answer: `{"error":{"code":-32602,"message":"` + secret + `"}}`, problem: "-32602"},
		{name: "status", status: http.StatusTooManyRequests, answer: `{"message":"` + secret + `"}`, problem: "gateway failed"},
		{name: "not the protocol", answer: `<html>` + secret, problem: "can't be read"},
		{name: "other text", answer: `{"result":{"content":[{"type":"text","text":"` + secret + `"}]}}`, problem: "can't be read"},
		{name: "no text", answer: `{"result":{"content":[]}}`, problem: "no text"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fake := &gateway{answer: func(method string, params map[string]any) (int, string) {
				if method == "tools/list" {
					return tools(params)
				}

				if got := fmt.Sprint(params); got != "map[arguments:map[maxResults:25 query:"+secret+"] name:amazon-web-search___WebSearch]" {
					return http.StatusBadRequest, ""
				}

				return max(tc.status, http.StatusOK), tc.answer
			}}
			server := httptest.NewServer(fake)
			t.Cleanup(server.Close)

			login := aws.NewLocal("eu-central-1", "", aws.WithProvider(keys{})).Login(agentcore.Service, "eu-central-1")
			client := agentcore.New(server.URL+"/mcp", login)

			for range 2 {
				got, problem := client.Search(t.Context(), websearch.Query{Text: secret, MaxResults: 99})

				if tc.problem != "" {
					if problem == nil || !strings.Contains(problem.Error(), tc.problem) || strings.Contains(problem.Display(), secret) {
						t.Fatalf("problem = %v, want one about %q without the query", problem, tc.problem)
					}

					continue
				}

				if problem != nil {
					t.Fatal(problem.Display())
				}

				if !reflect.DeepEqual(got, want) {
					t.Errorf("results = %+v", got)
				}
			}

			if calls := strings.Join(fake.calls, " "); tc.problem == "" && calls != "tools/list tools/list tools/call tools/call" {
				t.Errorf("calls = %s", calls)
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	t.Parallel()

	fake := &gateway{answer: func(string, map[string]any) (int, string) {
		return http.StatusOK, `{"result":{"tools":[{"name":"MyWebSearch"}]}}`
	}}
	server := httptest.NewServer(fake)
	t.Cleanup(server.Close)

	login := aws.NewLocal("eu-central-1", "", aws.WithProvider(keys{})).Login(agentcore.Service, "eu-central-1")
	client := agentcore.New(server.URL+"/mcp", login)

	if _, problem := client.Search(t.Context(), websearch.Query{Text: "go"}); problem == nil || !strings.Contains(problem.Error(), "no web search tool") {
		t.Errorf("problem = %v", problem)
	}

	if _, problem := client.Search(t.Context(), websearch.Query{Text: strings.Repeat("ä", 201)}); problem == nil || !strings.Contains(problem.Error(), "longer") {
		t.Errorf("problem = %v", problem)
	}

	if len(fake.calls) != 1 {
		t.Errorf("calls = %v, want one look at the tools", fake.calls)
	}
}
