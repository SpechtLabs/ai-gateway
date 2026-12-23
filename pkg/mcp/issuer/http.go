package issuer

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
)

const (
	// formSize bounds what a client sends to the token routes.
	formSize = 16 << 10

	// redirectsPerClient is how many redirect addresses a client may
	// register.
	redirectsPerClient = 10
)

// Handler serves the routes of the authorization server.
type Handler struct {
	server  *Server
	consent string
	logger  *otelzap.Logger
}

// NewHandler returns the routes. `consent` is the address of the page in
// the web UI where a person answers a request.
func NewHandler(server *Server, consent string, logger *otelzap.Logger) *Handler {
	return &Handler{server: server, consent: consent, logger: logger}
}

// Register adds the routes to the mux.
func (handler *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+PathAuthorize, handler.authorize)
	mux.HandleFunc("POST "+PathToken, handler.token)
	mux.HandleFunc("POST "+PathRevoke, handler.revoke)
	mux.HandleFunc("OPTIONS "+PathToken, preflight)
	mux.HandleFunc("OPTIONS "+PathRevoke, preflight)

	if handler.server.registration {
		mux.HandleFunc("POST "+PathRegister, handler.register)
		mux.HandleFunc("OPTIONS "+PathRegister, preflight)
	}
}

// open lets a page of any origin read the answer. These routes take no
// cookie and identify nobody by the browser, and clients that run in a
// browser need them.
func open(writer http.ResponseWriter) {
	writer.Header().Set("Access-Control-Allow-Origin", "*")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Pragma", "no-cache")
}

func preflight(writer http.ResponseWriter, _ *http.Request) {
	open(writer)
	writer.Header().Set("Access-Control-Allow-Methods", "POST")
	writer.Header().Set("Access-Control-Allow-Headers", "Content-Type, MCP-Protocol-Version")
	writer.WriteHeader(http.StatusNoContent)
}

// authorize is where a client sends the browser. It answers with a
// redirect: to the consent page, or back to the client with a problem.
func (handler *Handler) authorize(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Referrer-Policy", "no-referrer")

	asked, beginErr := handler.server.Begin(request.Context(), request.URL.Query())

	var (
		unknown *UnknownClientError
		problem *Problem
	)

	switch {
	case beginErr == nil:
		http.Redirect(writer, request, handler.consent+"?"+url.Values{"request": {asked.ID}}.Encode(), http.StatusFound)
	case errors.As(beginErr, &unknown):
		handler.logger.Ctx(request.Context()).Info("a sign-in of an MCP client was refused", zap.String("client", unknown.ID), zap.String("reason", unknown.Reason))

		failed, failedErr := handler.server.Failed(request.Context(), unknown.Reason)
		if failedErr != nil {
			http.Error(writer, failedErr.Display(), http.StatusServiceUnavailable)

			return
		}

		// The person is told on a page of the gateway. Nothing goes to
		// the address the request named.
		http.Redirect(writer, request, handler.consent+"?"+url.Values{"request": {failed}}.Encode(), http.StatusFound)
	case errors.As(beginErr, &problem):
		// Begin only returns a Problem once the address is one the client registered.
		http.Redirect(writer, request, handler.server.Refusal(asked, problem), http.StatusFound) //nolint:gosec // G710: see above.
	default:
		http.Error(writer, beginErr.Display(), http.StatusServiceUnavailable)
	}
}

// form reads what a client posted, which OAuth wants as a form.
func form(writer http.ResponseWriter, request *http.Request) (url.Values, bool) {
	request.Body = http.MaxBytesReader(writer, request.Body, formSize)

	if parseErr := request.ParseForm(); parseErr != nil {
		refuse(writer, invalid(codeInvalidRequest, "Send the parameters as a form of at most 16 KiB."))

		return nil, false
	}

	return request.PostForm, true
}

// refuse writes a refusal the way RFC 6749 describes.
func refuse(writer http.ResponseWriter, problem *Problem) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(problem.Status)
	_ = json.NewEncoder(writer).Encode(map[string]string{"error": problem.Code, "error_description": problem.Text})
}

// failed answers for an error that may be a refusal or the gateway's own
// trouble. Trouble is a 503, so that a client keeps its tokens.
func (handler *Handler) failed(ctx context.Context, writer http.ResponseWriter, err humane.Error) {
	if problem, refused := errors.AsType[*Problem](err); refused {
		refuse(writer, problem)

		return
	}

	handler.logger.Ctx(ctx).Error("the token routes of the MCP sign-in failed", zap.Error(err))
	writer.Header().Set("Retry-After", "5")
	refuse(writer, &Problem{Code: "temporarily_unavailable", Text: err.Error(), Status: http.StatusServiceUnavailable})
}

func (handler *Handler) token(writer http.ResponseWriter, request *http.Request) {
	open(writer)

	posted, parsed := form(writer, request)
	if !parsed {
		return
	}

	tokens, tokenErr := handler.server.Token(request.Context(), posted)
	if tokenErr != nil {
		handler.failed(request.Context(), writer, tokenErr)

		return
	}

	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(tokens) //nolint:gosec // G117: handing out the tokens is what this route is for.
}

func (handler *Handler) revoke(writer http.ResponseWriter, request *http.Request) {
	open(writer)

	posted, parsed := form(writer, request)
	if !parsed {
		return
	}

	if revokeErr := handler.server.Revoke(request.Context(), posted.Get("token")); revokeErr != nil {
		handler.failed(request.Context(), writer, revokeErr)

		return
	}

	writer.WriteHeader(http.StatusOK)
}

// registration is what a client sends to register itself, and gets back
// (RFC 7591).
type registration struct {
	ClientID   string   `json:"client_id,omitempty"`
	Name       string   `json:"client_name,omitempty"`
	Redirects  []string `json:"redirect_uris"`
	Method     string   `json:"token_endpoint_auth_method,omitempty"`
	Grants     []string `json:"grant_types,omitempty"`
	Responses  []string `json:"response_types,omitempty"`
	IssuedAt   int64    `json:"client_id_issued_at,omitempty"`
	Scope      string   `json:"scope,omitempty"`
	SecretEnds *int64   `json:"client_secret_expires_at,omitempty"`
}

func (handler *Handler) register(writer http.ResponseWriter, request *http.Request) {
	open(writer)

	var asked registration

	body, readErr := io.ReadAll(http.MaxBytesReader(writer, request.Body, formSize))
	if readErr != nil || json.Unmarshal(body, &asked) != nil {
		refuse(writer, invalid(codeInvalidMeta, "Send the registration as JSON of at most 16 KiB."))

		return
	}

	client, registerErr := handler.server.Register(request.Context(), asked.Name, asked.Redirects, asked.Method)
	if registerErr != nil {
		handler.failed(request.Context(), writer, registerErr)

		return
	}

	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(writer).Encode(registration{
		ClientID: client.ID, Name: client.Name, Redirects: client.Redirects, Method: methodNone,
		Grants: []string{grantCode, grantRefresh}, Responses: []string{responseCode}, IssuedAt: handler.server.clock().Unix(), Scope: Scope,
	})
}

// Register stores a client that describes itself. Its redirect addresses
// have to be on the person's own computer or among the ones an
// administrator allowed: a client that could name any address could have
// the code of whoever follows its link sent there.
func (server *Server) Register(ctx context.Context, name string, redirects []string, method string) (Client, humane.Error) {
	switch {
	case method != "" && method != methodNone:
		return Client{}, invalid(codeInvalidMeta, "The gateway only registers clients without a secret: `token_endpoint_auth_method` has to be `none`.")
	case len(redirects) == 0 || len(redirects) > redirectsPerClient:
		return Client{}, invalid(codeInvalidRedir, "Name one to ten `redirect_uris`.")
	}

	for _, redirect := range redirects {
		if !server.registrable(redirect) {
			return Client{}, invalid(codeInvalidRedir, "The redirect address "+strings.ToValidUTF8(redirect, "")+
				" is neither on the person's own computer nor one an administrator allowed in `mcp.clients.registration.redirects`.")
		}
	}

	client := Client{ID: secret(registeredPrefix), Name: shownName(name, ""), Redirects: redirects, Source: SourceRegistered}

	stored, storeErr := server.grants.RegisterClient(ctx, client, server.clock().UTC())
	if storeErr != nil {
		return Client{}, unavailable(storeErr)
	}

	if !stored {
		return Client{}, &Problem{Code: "temporarily_unavailable", Text: "The gateway holds as many registered clients as it keeps. Try again later.", Status: http.StatusServiceUnavailable}
	}

	return client, nil
}

// registrable reports whether a client may register a redirect address
// for itself.
func (server *Server) registrable(redirect string) bool {
	address, fine := usable(redirect)
	if !fine {
		return false
	}

	if loopback(address) {
		return true
	}

	return slices.Contains(server.redirects, redirect)
}
