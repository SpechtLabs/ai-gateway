// Package spiffe asks the SPIFFE Workload API for a JWT-SVID, the identity
// token of the workload the gateway is. A provider that trusts the SPIFFE
// trust domain accepts it instead of a stored key.
//
// https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE_Workload_API.md
package spiffe

import (
	"context"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spiffe/go-spiffe/v2/svid/jwtsvid"
	"github.com/spiffe/go-spiffe/v2/workloadapi"

	"github.com/spechtlabs/ai-gateway/pkg/credential/static"
)

const (
	// socketVariable is where every SPIFFE workload finds the Workload API.
	// https://github.com/spiffe/spiffe/blob/main/standards/SPIFFE_Workload_Endpoint.md#4-locating-the-endpoint
	socketVariable = "SPIFFE_ENDPOINT_SOCKET"

	// timeout bounds one request to the agent.
	timeout = 20 * time.Second

	adviceSocket = "Set the environment variable `SPIFFE_ENDPOINT_SOCKET` to the socket of the SPIFFE agent, such as `unix:///run/spire/agent-sockets/spire-agent.sock`, and mount that socket into the gateway."
)

// Workload is the gateway as the SPIFFE agent sees it.
type Workload struct {
	socket string
	lookup static.Lookup
}

// Option configures a Workload.
type Option func(*Workload)

// WithSocket replaces the address from the environment, such as
// `unix:///run/spire/agent.sock`.
func WithSocket(address string) Option {
	return func(workload *Workload) { workload.socket = address }
}

// New returns the workload. Nothing is asked before the first token, so a
// gateway without an agent only fails if it asks for one.
func New(lookup static.Lookup, options ...Option) *Workload {
	workload := &Workload{lookup: lookup}
	for _, option := range options {
		option(workload)
	}

	return workload
}

// IdentityToken asks the agent for a JWT-SVID for the audience.
func (workload *Workload) IdentityToken(ctx context.Context, audience string) (string, humane.Error) {
	socket := workload.socket
	if socket == "" {
		socket, _ = workload.lookup(socketVariable)
	}

	if !strings.HasPrefix(socket, "unix://") && !strings.HasPrefix(socket, "tcp://") {
		return "", humane.New("The gateway doesn't know where the SPIFFE Workload API is.", adviceSocket)
	}

	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	svid, fetchErr := workloadapi.FetchJWTSVID(ctx, jwtsvid.Params{Audience: audience}, workloadapi.WithAddr(socket))
	if fetchErr != nil {
		return "", humane.Wrap(fetchErr, "The SPIFFE agent issued no identity token.",
			"Check that the agent runs and that it has a registration entry that matches the gateway.", adviceSocket)
	}

	return svid.Marshal(), nil
}
