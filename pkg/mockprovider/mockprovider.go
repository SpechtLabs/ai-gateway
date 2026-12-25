// Package mockprovider fakes the outside world for local work and tests:
// several model providers, a web search, and an OIDC issuer that signs a
// token for anyone who asks. Never run it where others can reach it.
//
//	mockprovider.go  the server and its addresses
//	provider.go      one fake provider: its state, and how it takes a call
//	behavior.go      how a provider answers, and how it fails
//	control.go       the controls for tests
//	received.go      what a provider remembers about its calls
//
//	conversation.go  finds the last prompt and the tool results in a request
//	script.go        the [[...]] commands in a prompt
//	tools.go         the tools a request offers
//	reply.go         decides what to answer, whatever the format
//	sse.go           sends events, and breaks off when told to
//
//	messages.go      Anthropic's Messages API
//	responses.go     OpenAI's Responses API
//	chat.go          Chat Completions
//	systemone.go     decisions
//
//	vault.go         encrypted content, readable only by the provider that made it
//	tokens.go        the token usage and the simulated prompt cache
//	quota.go         tokens per minute, counted as Bedrock does
//
//	search.go        the web search
//	issuer.go        the OIDC issuer
//	signin.go        its sign-in page and tokens
package mockprovider

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"

	mcpmock "github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
)

// slowTool is how long the tool `slow` of the MCP servers takes.
const slowTool = 3 * time.Second

// tools are the fake MCP servers.
type tools struct {
	modern   *mcpmock.Server
	legacy   *mcpmock.Server
	older    *mcpmock.SSE
	personal *mcpmock.Server
	consent  *mcpmock.Issuer

	// signed wants a token the gateway signed, and exchanged one that
	// trade gives for a person's own.
	signed    *mcpmock.Server
	exchanged *mcpmock.Server
	trade     *mcpmock.Exchange
}

// Server is the fake outside world.
type Server struct {
	issuer   *issuer
	searches *searches
	gateway  string
	clock    func() time.Time
	tools    tools

	mutex     sync.Mutex
	providers map[string]*provider
}

// Option configures a Server.
type Option func(*Server)

// The names the fake MCP servers expect in a token: the audience of one
// the gateway signs, and what an exchanged one is for.
const (
	SignedAudience    = "mock-signed"
	ExchangedAudience = "mock-exchanged"
)

// WithGateway says where the gateway is reached, for the MCP server that
// checks the gateway's signature against its public keys. Without it that
// server lets nobody in.
func WithGateway(address string) Option {
	return func(server *Server) { server.gateway = strings.TrimSuffix(address, "/") }
}

// WithClock injects the clock for quotas and timestamps. Tokens of the issuer
// always use the real time.
func WithClock(clock func() time.Time) Option {
	return func(server *Server) { server.clock = clock }
}

// New returns a server whose issuer has the given address.
func New(issuerURL string, options ...Option) (*Server, error) {
	tokens, issuerErr := newIssuer(issuerURL)
	if issuerErr != nil {
		return nil, issuerErr
	}

	server := &Server{
		issuer: tokens, searches: &searches{}, clock: time.Now, providers: map[string]*provider{},
		tools: tools{
			modern: mcpmock.NewModern(mcpmock.WithDelay(slowTool), mcpmock.WithQuestions()), legacy: mcpmock.NewLegacy(mcpmock.WithDelay(slowTool), mcpmock.WithQuestions()), older: mcpmock.NewSSE(mcpmock.WithDelay(slowTool)),
			personal: mcpmock.NewModern(mcpmock.WithDelay(slowTool)),
			signed:   mcpmock.NewModern(mcpmock.WithDelay(slowTool)), exchanged: mcpmock.NewLegacy(mcpmock.WithDelay(slowTool)),
			trade: mcpmock.NewExchange(tokens.subject),
			// A browser reaches the consent page where it reaches the issuer
			// of the sign-in, whatever name the gateway knows the mock by.
			consent: mcpmock.NewIssuer(mcpmock.WithBrowserURL(issuerURL)),
		},
	}
	for _, option := range options {
		option(server)
	}

	return server, nil
}

// Handler returns all routes. A provider exists as soon as somebody uses its
// name. The one without a name is the default.
func (server *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	mux.HandleFunc("POST /search", server.searches.search)
	mux.HandleFunc("GET /control/searches", server.searches.list)

	for _, name := range []string{"", "/{provider}"} {
		server.registerControls(mux, name)

		// Foundry, Bedrock and Oracle put their APIs below these paths.
		for _, below := range []string{"", "/openai", "/anthropic", "/providers/microsoft"} {
			base := "POST " + name + below + "/v1"
			mux.HandleFunc(base+"/messages", server.with(generate(messages{})))
			mux.HandleFunc(base+"/messages/count_tokens", server.with(countTokens))
			mux.HandleFunc(base+"/responses", server.with(generate(responses{})))
			mux.HandleFunc(base+"/responses/compact", server.with(generate(compact{})))
			mux.HandleFunc(base+"/chat/completions", server.with(generate(chat{})))
			mux.HandleFunc(base+"/systemone", server.with(generate(systemOne{})))
		}
	}

	server.issuer.register(mux)

	// One MCP server of each revision, for the gateway's MCP endpoints.
	mux.Handle("/mcp/modern", server.tools.modern)
	mux.Handle("/mcp/legacy", server.tools.legacy)
	mux.Handle("/mcp/older", server.tools.older)

	// And one that every person signs in to themselves, with its own
	// authorization server, which asks for consent on a page.
	server.tools.consent.Register(mux)
	server.tools.consent.Protect(mux, "/mcp/personal", server.tools.personal)

	// Two that are told who calls without a sign-in of the person: by a
	// token the gateway signs, and by one the person's own is exchanged
	// for at this server.
	mux.Handle("/mcp/signed", mcpmock.Signed(server.gateway+"/.well-known/jwks.json", SignedAudience, server.tools.signed))
	mux.Handle("POST /exchange/token", server.tools.trade)
	mux.Handle("/mcp/exchanged", server.tools.trade.Protect(ExchangedAudience, server.tools.exchanged))

	return mux
}

// with finds the provider a request is for.
func (server *Server) with(handle func(*provider, http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		handle(server.provider(request.PathValue("provider")), writer, request)
	}
}

func (server *Server) provider(name string) *provider {
	server.mutex.Lock()
	defer server.mutex.Unlock()

	found, known := server.providers[name]
	if !known {
		found = newProvider(name, server.clock)
		server.providers[name] = found
	}

	return found
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)

	_ = json.NewEncoder(writer).Encode(value)
}
