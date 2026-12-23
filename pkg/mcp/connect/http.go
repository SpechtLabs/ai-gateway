package connect

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
)

// ActionConnect is the audit log's action for a sign-in at an MCP server
// that came back from its authorization server. Its target is the server,
// and the result is among its details.
const ActionConnect = "mcp.connect"

// Handler takes the browser back from an authorization server.
type Handler struct {
	flow   *Flow
	who    func(request *http.Request) (string, bool)
	prefix string
	logger *otelzap.Logger
	record func(ctx context.Context, entry v1alpha1.AuditEntry)
}

// HandlerOption changes how a handler is built.
type HandlerOption func(*Handler)

// WithPrefix sets the path of the dashboard's address, which a proxy
// takes away before a request gets here.
func WithPrefix(prefix string) HandlerOption {
	return func(handler *Handler) { handler.prefix = prefix }
}

// WithLogger sets where the handler logs.
func WithLogger(logger *otelzap.Logger) HandlerOption {
	return func(handler *Handler) { handler.logger = logger }
}

// WithRecord sets what writes a sign-in to the audit log: one that
// worked, and one the gateway or the server refused.
func WithRecord(record func(ctx context.Context, entry v1alpha1.AuditEntry)) HandlerOption {
	return func(handler *Handler) { handler.record = record }
}

// NewHandler returns the handler. `who` names the person whose browser
// session a request belongs to.
func NewHandler(flow *Flow, who func(request *http.Request) (string, bool), options ...HandlerOption) *Handler {
	handler := &Handler{flow: flow, who: who, logger: otelzap.New(zap.NewNop()), record: func(context.Context, v1alpha1.AuditEntry) {}}

	for _, option := range options {
		option(handler)
	}

	return handler
}

// Register mounts the callback and the gateway's client metadata.
func (handler *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+CallbackPath, handler.callback)
	mux.HandleFunc("GET "+DocumentPath, handler.document)
}

// callback finishes a sign-in and sends the browser to the page that says
// how it went. Nothing here goes back to an address the answer named.
func (handler *Handler) callback(writer http.ResponseWriter, request *http.Request) {
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Referrer-Policy", "no-referrer")

	user, signedIn := handler.who(request)
	if !signedIn {
		// The session ended while the person was at the server. After the
		// sign-in the browser comes back here with the same answer.
		back := url.Values{"return": {handler.prefix + CallbackPath + "?" + request.URL.RawQuery}}
		http.Redirect(writer, request, handler.prefix+"/auth/login?"+back.Encode(), http.StatusSeeOther)

		return
	}

	result := url.Values{"result": {string(Connected)}}

	server, finishErr := handler.flow.Finish(request.Context(), user, request.URL.Query())

	var stopped *StoppedError

	switch {
	case finishErr == nil:
	case errors.As(finishErr, &stopped):
		server = stopped.Server
		result.Set("result", string(stopped.Outcome))

		if stopped.Detail != "" {
			result.Set("detail", stopped.Detail)
		}
	default:
		result.Set("result", string(Failed))
		result.Set("detail", finishErr.Error())
	}

	if server != "" {
		result.Set("server", server)
	}

	// The answer of a server never holds a token. The user is the
	// gateway's own.
	handler.logger.Ctx(request.Context()).Info("mcp connect", zap.String("user", user), zap.String("server", server), zap.String("result", result.Get("result")))

	// A link that ran out says nothing about anyone. Everything else does.
	if outcome := Outcome(result.Get("result")); server != "" && outcome != Expired {
		handler.record(request.Context(), v1alpha1.AuditEntry{
			At: handler.flow.clock().UTC(), Actor: user, Action: ActionConnect, Target: server, Details: map[string]string{"result": string(outcome)},
		})
	}

	http.Redirect(writer, request, handler.prefix+"/ui/tools/connected?"+result.Encode(), http.StatusSeeOther)
}

// document describes the gateway as an OAuth client (a client ID metadata
// document). It names the gateway's own addresses and nothing else, so it
// needs no sign-in, and authorization servers have none.
func (handler *Handler) document(writer http.ResponseWriter, _ *http.Request) {
	encoded, _ := json.Marshal(map[string]any{
		"client_id": handler.flow.base + DocumentPath, "client_name": "AI Gateway", "client_uri": handler.flow.base,
		"redirect_uris": []string{handler.flow.Redirect()}, "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "token_endpoint_auth_method": "none",
	})

	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "public, max-age=3600")
	_, _ = writer.Write(encoded)
}
