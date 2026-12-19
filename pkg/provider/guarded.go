package provider

import (
	"context"
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
)

// Guarded refuses every call without a valid clearance for its upstream. It
// is the only way the gateway calls providers.
type Guarded struct {
	upstream string
	inner    Provider
	gate     *retention.Gate
}

var _ Provider = (*Guarded)(nil)

// NewGuarded wraps the provider of an upstream.
func NewGuarded(upstream string, inner Provider, gate *retention.Gate) *Guarded {
	return &Guarded{upstream: upstream, inner: inner, gate: gate}
}

// Call implements Provider.
func (guarded *Guarded) Call(ctx context.Context, call Call) (*Response, humane.Error) {
	if call.Clearance.Upstream() != guarded.upstream || !guarded.gate.StillValid(call.Clearance) {
		return nil, humane.New(fmt.Sprintf("The upstream %q is not cleared for this request.", guarded.upstream),
			"Check in the worker's log whether the proof of its data retention expired.")
	}

	response, callErr := guarded.inner.Call(ctx, call)
	if callErr != nil {
		return nil, humane.Wrap(callErr, fmt.Sprintf("The call to upstream %q failed.", guarded.upstream), "See the cause.")
	}

	return response, nil
}
