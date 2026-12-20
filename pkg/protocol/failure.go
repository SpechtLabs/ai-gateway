package protocol

import (
	"net/http"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Message returns a problem with its advice as one text.
func Message(problem humane.Error) string {
	return strings.Join(append([]string{problem.Error()}, problem.Advice()...), " ")
}

// SetRetry tells the SDKs of Anthropic and OpenAI whether to try again, and
// every program what went wrong.
func SetRetry(header http.Header, failure Failure) {
	header.Set(ErrorHeader, string(failure.ErrorCode()))

	if failure.Final {
		header.Set("X-Should-Retry", "false")
	}

	if failure.RetryAfter > 0 {
		header.Set("Retry-After", strconv.Itoa(int((failure.RetryAfter+time.Second-1)/time.Second)))
	}
}
