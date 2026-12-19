// Package agentcore searches with the web search tool of AWS Bedrock
// AgentCore.
//
//	agentcore.go  the Client
//	rpc.go        the Model Context Protocol, as far as it is needed
//
// The tool is a target of an AgentCore gateway, which is an MCP server.
// https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/gateway-target-connector-web-search-tool.html
//
// The documentation doesn't say what AWS keeps of a query, only that it
// doesn't leave AWS. Treat the retention as unknown.
package agentcore

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
)

const (
	// Service is the name requests are signed for. AWS gives it for other
	// MCP servers on AgentCore and as the prefix of the permission
	// `bedrock-agentcore:InvokeGateway`, but not in so many words for
	// calls to a gateway.
	Service = "bedrock-agentcore"

	// MaxQuery is the longest query in characters. The documentation
	// doesn't define a character; this package counts code points.
	MaxQuery = 200

	// maxResults is the largest number of results the tool accepts.
	maxResults = 25

	// toolName is the tool's own name. The gateway puts the name of the
	// target and toolSeparator in front of it.
	// https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/gateway-tool-naming.html
	toolName      = "WebSearch"
	toolSeparator = "___"

	// defaultTimeout bounds one call.
	defaultTimeout = 15 * time.Second
)

// Client calls one AgentCore gateway.
type Client struct {
	address string
	login   credential.Login
	client  *rest.Client

	lock sync.Mutex

	// tool is the full name of the tool, once it is known.
	tool string
}

var _ websearch.Searcher = (*Client)(nil)

// Option configures a Client.
type Option func(*Client)

// WithTool sets the full name of the tool, such as `search___WebSearch`.
// Without it, the client asks the gateway for its tools.
func WithTool(name string) Option {
	return func(client *Client) { client.tool = name }
}

// WithTimeout bounds one call.
func WithTimeout(timeout time.Duration) Option {
	return func(client *Client) { client.client = rest.New(rest.WithTimeout(timeout)) }
}

// New returns a client for the gateway at the address, which normally ends
// in `/mcp`. The login signs for Service in the gateway's region.
func New(gateway string, login credential.Login, options ...Option) *Client {
	client := &Client{address: gateway, login: login, client: rest.New(rest.WithTimeout(defaultTimeout))}
	for _, option := range options {
		option(client)
	}

	return client
}

// arguments are the tool's input.
type arguments struct {
	Query      string `json:"query"`
	MaxResults int    `json:"maxResults,omitempty"`
}

// toolResult is what an MCP tool returns.
type toolResult struct {
	IsError bool `json:"isError"`
	Content []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
}

// found is the JSON inside the text of a toolResult.
type found struct {
	Results []struct {
		Text          string `json:"text"`
		URL           string `json:"url"`
		Title         string `json:"title"`
		PublishedDate string `json:"publishedDate"`
	} `json:"results"`
}

// Search implements websearch.Searcher.
func (client *Client) Search(ctx context.Context, query websearch.Query) ([]websearch.Result, humane.Error) {
	if utf8.RuneCountInString(query.Text) > MaxQuery {
		return nil, humane.New("The query is longer than AgentCore accepts.", "Shorten it to 200 characters.")
	}

	tool, toolErr := client.discover(ctx)
	if toolErr != nil {
		return nil, toolErr
	}

	var result toolResult

	asked := callParams{Name: tool, Arguments: arguments{Query: query.Text, MaxResults: min(query.MaxResults, maxResults)}}
	if callErr := client.call(ctx, "tools/call", asked, &result); callErr != nil {
		// The target could have been renamed, so look again next time.
		client.forget(tool)

		return nil, callErr
	}

	if result.IsError {
		// The text next to it can repeat the query.
		return nil, humane.New("AgentCore's web search reported an error.", "Check the gateway's service role, and its logs in CloudWatch.")
	}

	return read(result)
}

// read takes the results out of the answer.
func read(result toolResult) ([]websearch.Result, humane.Error) {
	for _, part := range result.Content {
		if part.Type != "text" {
			continue
		}

		var pages found
		if decodeErr := json.Unmarshal([]byte(part.Text), &pages); decodeErr != nil {
			// The cause could quote a result.
			return nil, humane.New("The results of AgentCore's web search can't be read.", "Check that `webSearch.gateway` has the web search connector as a target.")
		}

		results := make([]websearch.Result, 0, len(pages.Results))
		for _, page := range pages.Results {
			results = append(results, websearch.Result{URL: page.URL, Title: page.Title, Text: page.Text, Published: page.PublishedDate})
		}

		return results, nil
	}

	return nil, humane.New("AgentCore's web search returned no text.", "Check that `webSearch.gateway` has the web search connector as a target.")
}

// discover returns the full name of the tool. Searches that start together
// may ask twice, which does no harm.
func (client *Client) discover(ctx context.Context) (string, humane.Error) {
	client.lock.Lock()
	known := client.tool
	client.lock.Unlock()

	if known != "" {
		return known, nil
	}

	cursor := ""

	for range maxPages {
		var page toolList
		if listErr := client.call(ctx, "tools/list", listParams{Cursor: cursor}, &page); listErr != nil {
			return "", listErr
		}

		for _, tool := range page.Tools {
			if tool.Name == toolName || strings.HasSuffix(tool.Name, toolSeparator+toolName) {
				client.lock.Lock()
				client.tool = tool.Name
				client.lock.Unlock()

				return tool.Name, nil
			}
		}

		if page.NextCursor == "" {
			break
		}

		cursor = page.NextCursor
	}

	return "", humane.New("The AgentCore gateway has no web search tool.", "Add a target with the connector `web-search` to it.")
}

func (client *Client) forget(tool string) {
	client.lock.Lock()
	defer client.lock.Unlock()

	if client.tool == tool {
		client.tool = ""
	}
}
