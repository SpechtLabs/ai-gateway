package endpoint

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
)

// Issued tells who a token stands for that the gateway issued itself, to
// a client that signed in with OAuth. *issuer.Checker is one.
type Issued interface {
	// Check returns the person as their sign-in described them, and the
	// name of the client. The error is issuer.ErrNoToken,
	// issuer.ErrOtherServer or identity.ErrIssuerUnreachable.
	Check(ctx context.Context, token, server string) (identity.Principal, string, humane.Error)
}

// signIn is what the handler needs to let clients in that sign in with
// OAuth.
type signIn struct {
	tokens   Issued
	apply    func(principal identity.Principal) (identity.Principal, humane.Error)
	gateway  string
	metadata []byte
}

// WithSignIn lets clients in that signed in with OAuth at the gateway.
// `apply` asks the directory about a person, as the verifier does for a
// token of the identity provider. `gateway` is the address clients use
// and `dashboard` that of the web UI, where the sign-in happens.
func WithSignIn(tokens Issued, apply func(principal identity.Principal) (identity.Principal, humane.Error), gateway, dashboard string, features issuer.Features) Option {
	return func(handler *Handler) {
		// The document never changes while the process runs.
		metadata, _ := json.Marshal(issuer.DescribeServer(gateway, dashboard, features))

		handler.signIn = &signIn{tokens: tokens, apply: apply, gateway: gateway, metadata: metadata}
	}
}

// registerSignIn adds the documents a client finds the sign-in with.
func (handler *Handler) registerSignIn(mux *http.ServeMux) {
	if handler.signIn == nil {
		return
	}

	mux.HandleFunc("GET "+issuer.PathResourceMetadata+"/mcp/{"+serverValue+"}", handler.describeResource)
	mux.HandleFunc("GET "+issuer.PathServerMetadata, handler.describeIssuer)

	// Clients of older revisions look for the issuer's document below
	// the path of the MCP server.
	mux.HandleFunc("GET "+issuer.PathServerMetadata+"/mcp/{"+serverValue+"}", handler.describeIssuer)
}

func document(writer http.ResponseWriter, content []byte) {
	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Access-Control-Allow-Origin", "*")
	writer.Header().Set("Cache-Control", "public, max-age=300")
	_, _ = writer.Write(content)
}

// describeResource answers for every name alike: nobody learns from it
// which MCP servers there are.
func (handler *Handler) describeResource(writer http.ResponseWriter, request *http.Request) {
	content, _ := json.Marshal(issuer.DescribeResource(handler.signIn.gateway, request.PathValue(serverValue)))

	document(writer, content)
}

func (handler *Handler) describeIssuer(writer http.ResponseWriter, _ *http.Request) {
	document(writer, handler.signIn.metadata)
}

// challenge tells a client without a valid token where to get one. The
// header is the only place the protocol has for that.
func (handler *Handler) challenge(writer http.ResponseWriter, request *http.Request, problem humane.Error) {
	if handler.signIn == nil {
		// Without this header some clients take the answer for a
		// server that doesn't speak the protocol.
		writer.Header().Set("WWW-Authenticate", "Bearer")

		return
	}

	value := `Bearer resource_metadata="` + issuer.ResourceMetadataOf(handler.signIn.gateway, request.PathValue(serverValue)) + `", scope="` + issuer.Scope + `"`

	if errors.Is(problem, issuer.ErrNoToken) || errors.Is(problem, issuer.ErrOtherServer) {
		value += `, error="invalid_token"`
	}

	writer.Header().Set("WWW-Authenticate", value)
}

// issued checks a token of the gateway's own.
func (handler *Handler) issued(request *http.Request, token string) (identity.Principal, int, humane.Error) {
	if handler.signIn == nil {
		return identity.Principal{}, http.StatusUnauthorized, issuer.ErrNoToken
	}

	principal, _, checkErr := handler.signIn.tokens.Check(request.Context(), token, request.PathValue(serverValue))

	switch {
	case checkErr == nil:
	case errors.Is(checkErr, identity.ErrIssuerUnreachable):
		return identity.Principal{}, http.StatusServiceUnavailable, checkErr
	default:
		return identity.Principal{}, http.StatusUnauthorized, checkErr
	}

	// The token says who signed in. Whether the identity provider still
	// has them, and in which groups, is asked now.
	principal, applyErr := handler.signIn.apply(principal)
	if applyErr != nil {
		return identity.Principal{}, http.StatusForbidden, applyErr
	}

	return principal, http.StatusOK, nil
}
