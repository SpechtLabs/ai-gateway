// Package bedrock calls Amazon Bedrock.
//
//	bedrock.go      the Client and its addresses
//	eventstream.go  turns AWS's binary stream into server-sent events
//	prover.go       asks what an account keeps
//
// Bedrock has two endpoints. `runtime` is the one AWS recommends, and the
// only one with cross-region profiles. `mantle` is older and the only one
// that counts tokens. Both accept the vendors' own formats, so bodies pass
// through unchanged.
// https://docs.aws.amazon.com/bedrock/latest/userguide/endpoints.html
package bedrock

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/provider/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/provider/transport"
)

const (
	// ServiceRuntime is the signing name of the runtime endpoint and of the
	// control plane.
	// https://docs.aws.amazon.com/bedrock/latest/userguide/inference-chat-completions.html
	ServiceRuntime = "bedrock"

	// ServiceMantle is the signing name of the mantle endpoint.
	// https://docs.aws.amazon.com/bedrock/latest/userguide/count-tokens.html#count-tokens-mantle
	ServiceMantle = "bedrock-mantle"

	// anthropicPrefix is in front of Anthropic's paths on both endpoints.
	// https://docs.aws.amazon.com/bedrock/latest/userguide/inference-messages-api.html
	anthropicPrefix = "/anthropic"

	// openAIPrefix is in front of OpenAI's paths. On mantle it exists only
	// for OpenAI's closed models, and the others have no prefix. The wrong
	// one is refused.
	// https://docs.aws.amazon.com/bedrock/latest/userguide/inference-responses-api.html
	openAIPrefix = "/openai"

	responsesPath = "/v1/responses"
	chatPath      = "/v1/chat/completions"
)

// Logins returns the login for a signing name.
type Logins func(service string) credential.Login

// Client calls Bedrock in one region with one account.
type Client struct {
	runtimeURL string
	mantleURL  string
	runtime    credential.Login
	mantle     credential.Login
	transport  *transport.Client
}

var _ provider.Provider = (*Client)(nil)

type options struct {
	runtimeURL string
	mantleURL  string
	controlURL string
	settings   transport.Settings
	openAI     bool
}

// Option configures a Client or a Prover.
type Option func(*options)

// WithRuntimeURL replaces the address of the runtime endpoint.
func WithRuntimeURL(address string) Option {
	return func(options *options) { options.runtimeURL = strings.TrimSuffix(address, "/") }
}

// WithMantleURL replaces the address of the mantle endpoint.
func WithMantleURL(address string) Option {
	return func(options *options) { options.mantleURL = strings.TrimSuffix(address, "/") }
}

// WithControlURL replaces the address of the control plane, which a Prover
// asks.
func WithControlURL(address string) Option {
	return func(options *options) { options.controlURL = strings.TrimSuffix(address, "/") }
}

// WithSettings sets the timeouts of a Client.
func WithSettings(settings transport.Settings) Option {
	return func(options *options) { options.settings = settings }
}

// WithOpenAI makes a Prover check the agreement that OpenAI's models need on
// top. Set it when the upstream serves GPT.
func WithOpenAI() Option {
	return func(options *options) { options.openAI = true }
}

func newOptions(region string, with []Option) *options {
	chosen := &options{
		runtimeURL: fmt.Sprintf("https://bedrock-runtime.%s.amazonaws.com", region),
		mantleURL:  fmt.Sprintf("https://bedrock-mantle.%s.api.aws", region),
		controlURL: fmt.Sprintf("https://bedrock.%s.amazonaws.com", region),
	}
	for _, option := range with {
		option(chosen)
	}

	return chosen
}

// New returns a client for the region.
func New(region string, logins Logins, with ...Option) *Client {
	chosen := newOptions(region, with)

	return &Client{
		runtimeURL: chosen.runtimeURL, mantleURL: chosen.mantleURL,
		runtime: logins(ServiceRuntime), mantle: logins(ServiceMantle),
		transport: transport.New(chosen.settings, "Request-Id", "X-Request-Id", "X-Amzn-Requestid", "X-Amzn-Errortype"),
	}
}

// Call implements provider.Provider.
func (client *Client) Call(ctx context.Context, call provider.Call) (*provider.Response, humane.Error) {
	request, requestErr := client.request(call)
	if requestErr != nil {
		return nil, requestErr
	}

	response, sendErr := client.transport.Send(ctx, request)
	if sendErr != nil {
		return nil, sendErr
	}

	// The documented routes answer with server-sent events. This is for the
	// case that one answers in the format of InvokeModelWithResponseStream.
	if strings.HasPrefix(response.Header.Get("Content-Type"), eventStreamType) {
		response.Header.Set("Content-Type", "text/event-stream")
		response.Body = newEventReader(response.Body, call.Format)
	}

	return response, nil
}

func (client *Client) request(call provider.Call) (transport.Request, humane.Error) {
	request := transport.Request{Body: call.Body}

	path, header, pathErr := route(call)
	if pathErr != nil {
		return request, pathErr
	}

	request.Header = header

	if call.Operation == protocol.OperationCountTokens {
		body, bodyErr := withBareModel(call.Body)
		if bodyErr != nil {
			return request, bodyErr
		}

		request.URL, request.Login, request.Body = client.mantleURL+path, client.mantle, body

		return request, nil
	}

	switch call.Endpoint {
	case known.EndpointRuntime, "":
		request.URL, request.Login = client.runtimeURL+path, client.runtime
	case known.EndpointMantle:
		request.URL, request.Login = client.mantleURL+path, client.mantle
	default:
		return request, humane.New(fmt.Sprintf("Bedrock has no endpoint %q.", call.Endpoint), "Set the model's `endpoint` to `runtime` or `mantle`.")
	}

	return request, nil
}

func route(call provider.Call) (string, http.Header, humane.Error) {
	if call.Format == protocol.FormatMessages || call.Format == "" {
		path, pathErr := anthropic.Path(call)

		return anthropicPrefix + path, anthropic.Header(call.Header), pathErr
	}

	// AWS documents no operation that only compacts.
	if call.Operation != protocol.OperationGenerate && call.Operation != "" {
		return "", nil, transport.Unsupported(call)
	}

	prefix := openAIPrefix
	if call.Endpoint == known.EndpointMantle && !known.IsGPT(call.ModelID) {
		prefix = ""
	}

	switch call.Format {
	case protocol.FormatResponses:
		return prefix + responsesPath, nil, nil
	case protocol.FormatChat:
		return prefix + chatPath, nil, nil
	default:
		return "", nil, transport.Unsupported(call)
	}
}

// withBareModel removes the scope of an inference profile from the body,
// because mantle has no profiles.
func withBareModel(body []byte) ([]byte, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	model := object.Get("model").String()
	if slash := strings.LastIndex(model, "/"); slash >= 0 {
		model = model[slash+1:]
	}

	return object.Edit(scan.Text("model", known.BareID(model))), nil
}
