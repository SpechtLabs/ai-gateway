package shadow

import (
	"net/http"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// Path is where a candidate takes copies.
const Path = "/internal/shadow/v1/requests"

// Copy is one request with everything the live gateway saw. It travels
// between two versions, so fields may be added, but never change.
type Copy struct {
	// Run is the ID of the shadow run.
	Run string `json:"run"`

	// RequestID is the live one.
	RequestID string `json:"requestID"`

	// ReceivedAt is when the live gateway got the request.
	ReceivedAt time.Time `json:"receivedAt"`

	// Path is the API path.
	Path string `json:"path"`

	// Header holds the client's headers with its token, so that signing in
	// is tested too.
	Header http.Header `json:"header"`

	// Body is what the client sent.
	Body []byte `json:"body"`

	// Budgets are the live budgets by name with their limits.
	Budgets map[string]int64 `json:"budgets"`

	// Started is the answer of the shared state.
	Started state.Started `json:"started"`

	// Sent is the hash of the body the provider got.
	Sent string `json:"sent"`

	// Status, ContentType and Response are the provider's answer.
	Status      int    `json:"status"`
	ContentType string `json:"contentType"`
	Response    []byte `json:"response"`

	// Event is what the live gateway charged.
	Event state.Event `json:"event"`
}
