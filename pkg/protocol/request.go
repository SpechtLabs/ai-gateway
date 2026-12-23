package protocol

import (
	"net/http"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// Request holds the facts the gateway needs. The body stays as it is.
type Request struct {
	// Format is the API format of the body.
	Format Format

	// Model is the model the client asked for.
	Model string

	// OtherModels are further models the request names, such as a fallback
	// or an advisor.
	OtherModels []string

	// Stream is set when the client wants server-sent events.
	Stream bool

	// MaxOutput is the client's limit for the output. 0 means none.
	MaxOutput int64

	// Tools is set when the request offers tools.
	Tools bool

	// Effort is how hard the client asks the model to think, such as `high`.
	// Empty leaves it to the model.
	Effort string

	// WebSearch is set when the request offers the web search of Anthropic
	// or OpenAI.
	WebSearch bool

	// MCP are the MCP servers the request shows, by the names of its
	// tools and by what it asks the provider to connect to.
	MCP []scan.MCPServer

	// Stores names the parts of the request that are not known to work
	// without the provider storing something.
	Stores []string

	// Opening identifies the conversation by how it began, for clients that
	// don't send a session ID.
	Opening string

	// Body gives access to single fields.
	Body scan.Object
}

// Failure is an error for the client.
type Failure struct {
	// Status is the HTTP status.
	Status int

	// RequestID tells people which request to ask about.
	RequestID string

	// Final is set when trying again is pointless, such as with an empty
	// budget.
	Final bool

	// Budget is set when a budget is used up.
	Budget bool

	// Code names the problem for programs. See ErrorCode.
	Code Code

	// RetryAfter is when to try again. 0 means unknown.
	RetryAfter time.Duration

	// Problem is shown with its advice. Its causes are left out, because
	// they can contain internal names.
	Problem humane.Error
}

// Reason says in one word why the request is refused, for a metric.
func (failure Failure) Reason() string {
	switch {
	case failure.Budget:
		return "budget"
	case failure.Status == http.StatusUnauthorized:
		return "sign_in"
	case failure.Status == http.StatusForbidden:
		return "access"
	case failure.Status == http.StatusNotFound:
		return "not_found"
	case failure.Status == http.StatusTooManyRequests:
		return "limit"
	case failure.Status >= http.StatusInternalServerError:
		return "gateway"
	default:
		return "request"
	}
}

// Share is what one model used of an answer.
type Share struct {
	// Model is the model as the provider names it. It is empty when the
	// provider doesn't say, which means the model that was asked.
	Model string

	// Usage counts its tokens.
	Usage cost.Usage
}

// Meter reads the token usage out of a response while it passes through.
type Meter interface {
	// Feed takes the next bytes of a stream of server-sent events.
	Feed(chunk []byte)

	// Whole takes a complete response that is not a stream.
	Whole(body []byte)

	// Usage returns the tokens so far, and whether the provider reported
	// them to the end.
	Usage() (cost.Usage, bool)

	// Reported reports whether the provider counted any tokens.
	Reported() bool

	// Shares returns the usage by the model that ran, in the order the
	// models ran. A provider can answer with another model than the one
	// asked for, or with several, and each has its own price. It is empty
	// when the provider names no model; Usage is then all there is.
	Shares() []Share

	// Model returns the model that wrote the answer as the provider names
	// it, which is another one than was asked after the provider fell back
	// by itself. It is empty when the provider doesn't say.
	Model() string

	// Failed returns the kind of error the provider reported inside a
	// stream, such as `overloaded_error`, and "" without one. The status of
	// such an answer is 200, because the error came after the headers.
	Failed() string
}

// Codec knows one API format.
type Codec interface {
	// Parse reads the facts out of a request body. It refuses what the
	// gateway can't check or has no price for.
	Parse(body []byte) (*Request, humane.Error)

	// NewMeter returns a meter for one response.
	NewMeter() Meter

	// WriteError sends an error in the format.
	WriteError(writer http.ResponseWriter, failure Failure)

	// StreamError returns the event that ends a stream with an error. It is
	// empty for formats without streams.
	StreamError(failure Failure) []byte
}
