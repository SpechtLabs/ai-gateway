// Package provider defines how the gateway calls a provider.
//
//	interface.go   the Provider interface and the types it speaks
//	guarded.go     the wrapper that checks the retention clearance
//	anthropic/     providers with Anthropic's Messages API
//	mock/          asks cmd/aigw-mock what it keeps
//	providerotel/  the same interface, wrapped with OpenTelemetry spans
//	mocks/         a hand-written mock
package provider

import (
	"context"
	"io"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
)

// Call is one request to a provider.
type Call struct {
	// Clearance allows the call. Guarded refuses one without it.
	Clearance retention.Clearance

	// Format is the API format of the body.
	Format protocol.Format

	// Operation is what the call does. Empty means generate.
	Operation protocol.Operation

	// ModelID is the string the provider knows the model by. It is already
	// in the body, but some providers want it in the address.
	ModelID string

	// Endpoint is `runtime` or `mantle` on Bedrock, and empty elsewhere.
	Endpoint string

	// Stream is set when the body asks for server-sent events.
	Stream bool

	// ZeroRetention demands that the provider keeps nothing, where a
	// request can say so.
	ZeroRetention bool

	// Body is sent as it is.
	Body []byte

	// Header holds the client's headers. The provider picks the ones it
	// knows and never forwards the client's credentials.
	Header http.Header
}

// Response is the provider's answer. Close the body.
type Response struct {
	// Status is the HTTP status.
	Status int

	// Header holds the headers that are safe to pass on to the client.
	Header http.Header

	// Body is the answer as it arrives.
	Body io.ReadCloser
}

// Provider calls one upstream.
type Provider interface {
	// Call sends a request and returns as soon as the headers arrive. An
	// error means that there was no answer.
	Call(ctx context.Context, call Call) (*Response, humane.Error)
}
