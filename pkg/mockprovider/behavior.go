package mockprovider

import (
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Fault is a way to fail other than with a status.
type Fault string

// The faults.
const (
	// FaultHang never sends a byte.
	FaultHang Fault = "hang"

	// FaultBreak closes the connection in the middle of the answer.
	FaultBreak Fault = "break"

	// FaultError sends an error event in the middle of a stream. An answer
	// that isn't streamed becomes a 500.
	FaultError Fault = "error"
)

// Wording is how a provider refuses encrypted content it can't read.
type Wording string

// The wordings.
const (
	// WordingAzure is `invalid_encrypted_content`.
	WordingAzure Wording = "azure"

	// WordingBedrock is `invalid encrypted protected value`.
	WordingBedrock Wording = "bedrock"
)

// Behavior controls how a provider answers.
type Behavior struct {
	// Status is sent instead of an answer when it is not 0.
	Status int `json:"status"`

	// RetryAfterSeconds is the Retry-After header of a forced 429. A negative
	// value leaves it out.
	RetryAfterSeconds int `json:"retryAfterSeconds"`

	// Fault is another way to fail.
	Fault Fault `json:"fault"`

	// AfterChunks is how much of an answer is sent before a break or an
	// error. A shorter answer fails right before its end.
	AfterChunks int `json:"afterChunks"`

	// Count is how many calls fail. 0 means all until the next change.
	Count int `json:"count"`

	// Chunks is the number of pieces of a stream.
	Chunks int `json:"chunks"`

	// ChunkDelayMillis is the pause between them.
	ChunkDelayMillis int `json:"chunkDelayMillis"`

	// EncryptedError is the wording for unreadable encrypted content.
	EncryptedError Wording `json:"encryptedError"`

	// FixedUsage reports the same input for every call: InputTokens and
	// CacheReadTokens. Otherwise the input is measured and a cache simulated.
	FixedUsage bool `json:"fixedUsage"`
}

// defaultBehavior depends on the name: the default provider has a fixed
// usage, so that tests know the cost, and names that start with "bedrock"
// refuse encrypted content in Bedrock's words.
func defaultBehavior(name string) Behavior {
	behavior := Behavior{
		Chunks: 20, ChunkDelayMillis: 20, RetryAfterSeconds: 1, AfterChunks: 3,
		EncryptedError: WordingAzure, FixedUsage: name == "",
	}

	if strings.HasPrefix(name, "bedrock") {
		behavior.EncryptedError = WordingBedrock
	}

	return behavior
}

func (behavior Behavior) check() error {
	switch behavior.Fault {
	case "", FaultHang, FaultBreak, FaultError:
	default:
		return fmt.Errorf("unknown fault %q", behavior.Fault)
	}

	if behavior.EncryptedError != WordingAzure && behavior.EncryptedError != WordingBedrock {
		return fmt.Errorf("unknown encryptedError %q", behavior.EncryptedError)
	}

	if behavior.Status != 0 && (behavior.Status < 400 || behavior.Status > 599) {
		return fmt.Errorf("status %d is not an error", behavior.Status)
	}

	return nil
}

// next returns the behavior for one call and the one for those after it.
func (behavior Behavior) next() (now, later Behavior) {
	later = behavior
	if behavior.Count == 0 {
		return behavior, later
	}

	later.Count--
	if later.Count == 0 {
		later.Status, later.Fault = 0, ""
	}

	return behavior, later
}

// adjust applies the pace that a prompt asks for.
func (behavior Behavior) adjust(commands script) Behavior {
	if commands.chunks > 0 {
		behavior.Chunks = commands.chunks
	}

	if commands.slow > 0 {
		behavior.ChunkDelayMillis = int(commands.slow / time.Millisecond)
	}

	return behavior
}

func (behavior Behavior) pause() time.Duration {
	return time.Duration(behavior.ChunkDelayMillis) * time.Millisecond
}

// problem is a refused call, before it is put into a format.
type problem struct {
	status        int
	code, message string
}

func forced(status int) problem {
	return problem{status: status, code: codeOf(status), message: "the mock was told to fail"}
}

func codeOf(status int) string {
	switch status {
	case http.StatusBadRequest:
		return "invalid_request"
	case http.StatusUnauthorized:
		return "invalid_api_key"
	case http.StatusTooManyRequests:
		return "rate_limit_exceeded"
	default:
		return "server_error"
	}
}

// openAIProblem is the error body of all formats but Messages.
func openAIProblem(refused problem) any {
	kind := "server_error"

	switch {
	case refused.status == http.StatusTooManyRequests:
		kind = "tokens"
	case refused.status < http.StatusInternalServerError:
		kind = "invalid_request_error"
	}

	detail := map[string]any{"code": refused.code, "message": refused.message, "param": nil, "type": kind}
	if refused.code == codeEncrypted {
		detail["param"] = "input"
	}

	return map[string]any{"error": detail}
}
