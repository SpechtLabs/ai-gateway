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
	"regexp"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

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
		body, betas, bodyErr := forMantle(call.Body)
		if bodyErr != nil {
			return request, bodyErr
		}

		if len(betas) > 0 {
			request.Header.Set("Anthropic-Beta", strings.Join(betas, ","))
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

		header := anthropic.Header(call.Header)
		if beforeNewVersion(call.ModelID) {
			header.Set("Anthropic-Version", oldVersion)
		}

		return anthropicPrefix + path, header, pathErr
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

// forMantle makes the body of a request that was prepared for the runtime
// endpoint fit mantle, where tokens are counted. Mantle has no inference
// profiles, names the models without their date, and reads the betas from
// the header: "anthropic.claude-haiku-4-5" there is
// "anthropic.claude-haiku-4-5-20251001-v1:0" on runtime. The betas are
// returned for the header.
// https://platform.claude.com/docs/en/build-with-claude/claude-in-amazon-bedrock
// https://platform.claude.com/docs/en/api/beta-headers
func forMantle(body []byte) ([]byte, []string, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, nil, parseErr
	}

	model := object.Get("model").String()
	if slash := strings.LastIndex(model, "/"); slash >= 0 {
		model = model[slash+1:]
	}

	changes := []scan.Change{scan.Text("model", dated.ReplaceAllString(known.BareID(model), ""))}

	var betas []string

	if inBody := object.Get(betaField); inBody.Exists() {
		for _, name := range inBody.Array() {
			if name.Type == gjson.String && plainName.MatchString(name.Str) {
				betas = append(betas, name.Str)
			}
		}

		changes = append(changes, scan.Change{Name: betaField})
	}

	return object.Edit(changes...), betas, nil
}

const (
	// betaField is where the runtime endpoint reads Anthropic's betas.
	betaField = "anthropic_beta"

	// oldVersion is the version of Anthropic's API that every Claude
	// model on Bedrock takes. AWS's own examples use it.
	oldVersion = "2023-06-01"
)

var (
	// dated is the end of a model ID on the runtime endpoint: the date of
	// the snapshot and the version of the endpoint's model.
	dated = regexp.MustCompile(`(-\d{8})?-v\d+(:\d+)?$`)

	// plainName is a beta. Anything else doesn't go into a header.
	plainName = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,64}$`)

	// numbered reads the number out of the name of a Claude model, in the
	// old order (`claude-3-5-sonnet`) and the new (`claude-sonnet-4-6`). A
	// date behind the first number is no second one.
	numbered = regexp.MustCompile(`claude-(?:[a-z]+-)?(\d)(?:-(\d{1,2})(?:-|$))?`)
)

// beforeNewVersion reports whether a Claude model refuses the version of
// the API that the current SDKs send by default. "Models numbered 4.6 or
// lower don't support `2026-10-21` on Bedrock, and requests to them that
// send it can return a 400 error", read on 2026-12-23.
// https://platform.claude.com/docs/en/build-with-claude/claude-on-amazon-bedrock
func beforeNewVersion(modelID string) bool {
	found := numbered.FindStringSubmatch(modelID)
	if found == nil {
		return false
	}

	major, _ := strconv.Atoi(found[1])
	minor, _ := strconv.Atoi(found[2])

	return major < 4 || (major == 4 && minor <= 6) //nolint:mnd // Claude 4.6, see above.
}
