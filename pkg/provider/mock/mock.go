// Package mock asks the fake provider of cmd/aigw-mock what it keeps, so that
// the retention rules can be tried out without a real provider.
package mock

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

// timeout bounds the question.
const timeout = 5 * time.Second

// Prover asks one fake provider.
type Prover struct {
	address string
	client  *http.Client
}

var _ retention.Prover = (*Prover)(nil)

// NewProver returns a prover for the fake provider at baseURL.
func NewProver(baseURL string) *Prover {
	return &Prover{address: strings.TrimSuffix(baseURL, "/") + "/control/retention", client: &http.Client{Timeout: timeout}}
}

// Prove implements retention.Prover.
func (prover *Prover) Prove(ctx context.Context) (retention.Level, string, humane.Error) {
	const advice = "Check that `aigw-mock` is running."

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, prover.address, http.NoBody)
	if requestErr != nil {
		return "", "", humane.Wrap(requestErr, "The mock provider's address is not valid.", "Check its `baseURL`.")
	}

	response, sendErr := prover.client.Do(request)
	if sendErr != nil {
		return "", "", humane.Wrap(sendErr, "The mock provider didn't answer.", advice)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return "", "", humane.New(fmt.Sprintf("The mock provider answered with status %d.", response.StatusCode), advice)
	}

	var answer struct {
		Level retention.Level `json:"level"`
	}
	if decodeErr := json.NewDecoder(response.Body).Decode(&answer); decodeErr != nil {
		return "", "", humane.Wrap(decodeErr, "The mock provider's answer can't be read.", advice)
	}

	return answer.Level, "mock", nil
}
