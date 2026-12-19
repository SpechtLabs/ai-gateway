package agentcore

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/rest"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/sse"
)

const (
	// protocolVersion is the version AWS uses in its examples. Calls of
	// this version work there without the `initialize` handshake. A gateway
	// can be configured not to accept it.
	// https://docs.aws.amazon.com/bedrock-agentcore/latest/devguide/gateway-using-mcp-call.html
	protocolVersion = "2025-11-25"

	// maxPages bounds how many pages of tools are read.
	maxPages = 20
)

type rpcRequest struct {
	Version string `json:"jsonrpc"`
	ID      int    `json:"id"`
	Method  string `json:"method"`
	Params  any    `json:"params"`
}

type rpcResponse struct {
	Result json.RawMessage `json:"result"`
	Error  *struct {
		Code int `json:"code"`
	} `json:"error"`
}

type callParams struct {
	Name      string    `json:"name"`
	Arguments arguments `json:"arguments"`
}

type listParams struct {
	Cursor string `json:"cursor,omitempty"`
}

type toolList struct {
	Tools []struct {
		Name string `json:"name"`
	} `json:"tools"`
	NextCursor string `json:"nextCursor"`
}

// call sends one request of the protocol and decodes its result.
func (client *Client) call(ctx context.Context, method string, params, result any) humane.Error {
	body, encodeErr := json.Marshal(rpcRequest{Version: "2.0", ID: 1, Method: method, Params: params})
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The search can't be written as JSON.", "Report this as a bug.")
	}

	content, sendErr := client.client.Bytes(ctx, rest.Request{
		Method: http.MethodPost, URL: client.address, Body: body, Login: client.login,
		Header: http.Header{
			"Content-Type": {"application/json"}, "Accept": {"application/json, text/event-stream"}, "Mcp-Protocol-Version": {protocolVersion},
		},
	})
	if sendErr != nil {
		return humane.Wrap(sendErr, "The AgentCore gateway failed.",
			"Check `webSearch.gateway`, and that `webSearch.role` may use `bedrock-agentcore:InvokeGateway` on it.")
	}

	var answer rpcResponse
	if decodeErr := json.Unmarshal(message(content), &answer); decodeErr != nil || (answer.Error == nil && len(answer.Result) == 0) {
		return humane.New("The answer of the AgentCore gateway can't be read.", "Check that `webSearch.gateway` is the gateway's MCP address. It ends in `/mcp`.")
	}

	if answer.Error != nil {
		// Its message can repeat the query.
		return humane.New(fmt.Sprintf("The AgentCore gateway refused %q with the code %d.", method, answer.Error.Code),
			"Check that the gateway supports the MCP version "+protocolVersion+" and has the web search connector as a target.")
	}

	if decodeErr := json.Unmarshal(answer.Result, result); decodeErr != nil {
		return humane.New("The result of the AgentCore gateway can't be read.", "Check that `webSearch.gateway` has the web search connector as a target.")
	}

	return nil
}

// message returns the response out of the answer, which the protocol allows
// to be a stream. Notifications can come before the response.
func message(content []byte) []byte {
	if bytes.HasPrefix(bytes.TrimSpace(content), []byte("{")) {
		return content
	}

	var last []byte

	tap := sse.NewTap(func(data []byte) { last = bytes.Clone(data) })
	tap.Feed(content)
	tap.Feed([]byte("\n"))

	return last
}
