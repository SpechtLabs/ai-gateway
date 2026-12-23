package issuer

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"maps"
	"net/url"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

// The actions the audit log gets.
const (
	// ActionAllow is a person's yes to a client.
	ActionAllow = "mcp.client.allow"

	// ActionRevoke takes a client's access away again.
	ActionRevoke = "mcp.client.revoke"
)

const (
	// stateSize is how much a client may ask to get back unchanged.
	stateSize = 2048

	challengeMethod = "S256"
)

// Request is what a client asked for, kept until the person answers.
type Request struct {
	// ID identifies it in the address of the consent page.
	ID string `json:"id"`

	// Client is who asks.
	Client Client `json:"client"`

	// Redirect is where the browser goes with the answer.
	Redirect string `json:"redirect"`

	// State is what the client gets back unchanged.
	State string `json:"state,omitempty"`

	// Challenge is the digest of the secret only the client has, which
	// it shows when it fetches its tokens (RFC 7636).
	Challenge string `json:"challenge"`

	// Server is the key of the MCP server the tokens are for, and
	// Resource its address as the client named it.
	Server   string `json:"server"`
	Resource string `json:"resource"`

	// CreatedAt is when the request came.
	CreatedAt time.Time `json:"createdAt"`

	// Problem is set instead of everything else for a request the
	// gateway can't send an answer for: it says why, for the person.
	Problem string `json:"problem,omitempty"`
}

// RedirectHost is where the browser goes afterwards, as a person is told.
func (request Request) RedirectHost() string { return shownHost(request.Redirect) }

// grantedCode is what a code stands for.
type grantedCode struct {
	Request Request `json:"request"`
	Person  Person  `json:"person"`
}

// Server issues tokens.
type Server struct {
	clients *Clients
	values  Values
	grants  Grants

	issuer    string
	resources map[string]string
	keep      time.Duration
	clock     func() time.Time

	apply   func(principal identity.Principal) (identity.Principal, humane.Error)
	allows  func(principal identity.Principal, server string) bool
	blocked func() map[string]string
	record  func(ctx context.Context, entry v1alpha1.AuditEntry)

	registration bool
	redirects    []string
}

// Option configures a Server.
type Option func(*Server)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(server *Server) { server.clock = clock }
}

// WithKeep sets how long a grant lasts before the person is asked again.
func WithKeep(keep time.Duration) Option {
	return func(server *Server) { server.keep = keep }
}

// WithDirectory sets what is asked about a person whenever a client
// renews its token: whether the identity provider still has them.
func WithDirectory(apply func(principal identity.Principal) (identity.Principal, humane.Error)) Option {
	return func(server *Server) { server.apply = apply }
}

// WithAccess sets who may use which MCP server.
func WithAccess(allows func(principal identity.Principal, server string) bool) Option {
	return func(server *Server) { server.allows = allows }
}

// WithBlocked sets who is blocked, by ID.
func WithBlocked(blocked func() map[string]string) Option {
	return func(server *Server) { server.blocked = blocked }
}

// WithRecord sets where the audit log's entries go.
func WithRecord(record func(ctx context.Context, entry v1alpha1.AuditEntry)) Option {
	return func(server *Server) { server.record = record }
}

// WithRegistration lets clients register themselves, with redirect
// addresses on the person's own computer or among the given ones.
func WithRegistration(redirects []string) Option {
	return func(server *Server) { server.registration, server.redirects = true, redirects }
}

// DefaultKeep is how long a grant lasts unless set.
const DefaultKeep = 30 * 24 * time.Hour

// New returns a server that issues tokens for the MCP servers with the
// given keys at the gateway's address.
func New(gateway string, servers []string, clients *Clients, values Values, grants Grants, options ...Option) *Server {
	server := &Server{
		clients: clients, values: values, grants: grants, issuer: Origin(gateway), resources: make(map[string]string, len(servers)),
		keep: DefaultKeep, clock: time.Now,
		apply:   func(principal identity.Principal) (identity.Principal, humane.Error) { return principal, nil },
		allows:  func(identity.Principal, string) bool { return true },
		blocked: func() map[string]string { return nil },
		record:  func(context.Context, v1alpha1.AuditEntry) {},
	}

	for _, key := range servers {
		server.resources[canonical(ResourceOf(gateway, key))] = key
	}

	for _, option := range options {
		option(server)
	}

	return server
}

// canonical is an address as two spellings of it compare equal: scheme
// and host in lower case, and no slash at the end.
func canonical(address string) string {
	parsed, parseErr := url.Parse(address)
	if parseErr != nil {
		return address
	}

	parsed.Scheme, parsed.Host = strings.ToLower(parsed.Scheme), strings.ToLower(parsed.Host)
	parsed.Path = strings.TrimRight(parsed.Path, "/")

	return parsed.String()
}

// Begin checks what a client asks for and keeps it for the person's
// answer.
//
// It fails in two ways. An *UnknownClientError means that the browser
// can't be sent back, because the gateway doesn't know where to: the
// person is told. A *Problem goes back to the client, to the address
// that Back returns.
func (server *Server) Begin(ctx context.Context, query url.Values) (Request, humane.Error) {
	client, clientErr := server.clients.Find(ctx, query.Get("client_id"))
	if clientErr != nil {
		return Request{}, clientErr
	}

	redirect := query.Get("redirect_uri")
	if redirect == "" || !registered(client, redirect) {
		// Never send the browser to an address the client didn't
		// register: the code would go to whoever made the link.
		return Request{}, &UnknownClientError{ID: client.ID, Reason: "The program asked to send your browser to an address it never registered."}
	}

	request := Request{Client: client, Redirect: redirect, State: query.Get("state"), Challenge: query.Get("code_challenge"), Resource: query.Get("resource"), CreatedAt: server.clock().UTC()}

	if problem := server.check(query, &request); problem != nil {
		return request, problem
	}

	request.ID = rand.Text() + rand.Text()

	encoded, encodeErr := json.Marshal(request)
	if encodeErr != nil {
		return request, &Problem{Code: codeServerError, Text: "The request could not be kept."}
	}

	if putErr := server.values.Put(ctx, requestKey(request.ID), encoded, requestLifetime); putErr != nil {
		return request, humane.Wrap(putErr, "The request could not be kept.", "Try again in a few seconds.")
	}

	return request, nil
}

// Failed keeps why a request can't be answered, for the page that tells
// the person. The text never travels in an address, where anybody could
// put their own.
func (server *Server) Failed(ctx context.Context, reason string) (string, humane.Error) {
	failed := Request{ID: rand.Text() + rand.Text(), Problem: reason, CreatedAt: server.clock().UTC()}

	encoded, encodeErr := json.Marshal(failed)
	if encodeErr != nil {
		return "", humane.Wrap(encodeErr, "The request could not be kept.", "Try again.")
	}

	if putErr := server.values.Put(ctx, requestKey(failed.ID), encoded, requestLifetime); putErr != nil {
		return "", humane.Wrap(putErr, "The request could not be kept.", "Try again in a few seconds.")
	}

	return failed.ID, nil
}

// check is the part of Begin whose refusals go back to the client.
func (server *Server) check(query url.Values, request *Request) *Problem {
	switch {
	case len(request.State) > stateSize:
		request.State = ""

		return invalid(codeInvalidRequest, "`state` is longer than 2048 characters.")
	case query.Get("response_type") != responseCode:
		return invalid(codeUnsupportedRT, "The gateway only knows `response_type=code`.")
	case query.Get("code_challenge_method") != challengeMethod:
		// Without this, whoever sees the code on its way back could use it.
		return invalid(codeInvalidRequest, "Send a `code_challenge` with `code_challenge_method=S256`.")
	case len(request.Challenge) < 43 || len(request.Challenge) > 128:
		return invalid(codeInvalidRequest, "`code_challenge` has to be 43 to 128 characters long.")
	case len(query["resource"]) != 1:
		return invalid(codeInvalidTarget, "Name the MCP server the token is for as `resource`, with its address at the gateway, once.")
	}

	key, known := server.resources[canonical(request.Resource)]
	if !known {
		// The same answer for a server that doesn't exist and one that
		// is somebody else's: the consent page tells them apart for the
		// person, who is signed in by then.
		return invalid(codeInvalidTarget, "`resource` is no MCP server of this gateway.")
	}

	request.Server = key

	return nil
}

// Back is the address a browser is sent to with an answer for the client:
// the redirect address with the parameters, the state and who answers
// (RFC 9207).
func (server *Server) Back(request Request, parameters url.Values) string {
	address, parseErr := url.Parse(request.Redirect)
	if parseErr != nil {
		return request.Redirect
	}

	query := address.Query()

	maps.Copy(query, parameters)

	if request.State != "" {
		query.Set("state", request.State)
	}

	query.Set("iss", server.issuer)
	address.RawQuery = query.Encode()

	return address.String()
}

// Refusal is the address that tells the client about a problem.
func (server *Server) Refusal(request Request, problem *Problem) string {
	return server.Back(request, url.Values{"error": {problem.Code}, "error_description": {problem.Text}})
}

// ErrNoRequest means that a request was answered already or waited for
// longer than ten minutes.
var ErrNoRequest = humane.New("This request is no longer open.", "Go back to the program and start the sign-in again.")

// Pending returns a request that waits for its answer.
func (server *Server) Pending(ctx context.Context, id string) (Request, humane.Error) {
	return server.pending(ctx, id, false)
}

func (server *Server) pending(ctx context.Context, id string, remove bool) (Request, humane.Error) {
	var request Request

	encoded, takeErr := server.values.Take(ctx, requestKey(id), remove)
	if takeErr != nil {
		return request, humane.Wrap(takeErr, "The request could not be read.", "Try again in a few seconds.")
	}

	if encoded == nil || json.Unmarshal(encoded, &request) != nil {
		return request, ErrNoRequest
	}

	return request, nil
}

// May reports whether a person may use the MCP server a request names.
// Somebody who is blocked may use none.
func (server *Server) May(principal identity.Principal, request Request) bool {
	if _, blocked := server.blocked()[principal.ID]; blocked {
		return false
	}

	return server.allows(principal, request.Server)
}

// ErrNotAllowed means that the person may not use the MCP server.
var ErrNotAllowed = humane.New("You can't use this MCP server.", "Ask an administrator which servers you can use.")

// Decide takes the person's answer and returns where their browser goes
// with it. A request is answered once. `signedIn` is the person as their
// sign-in described them, and `principal` the same person after the
// directory was asked.
func (server *Server) Decide(ctx context.Context, id string, signedIn Person, principal identity.Principal, allow bool) (string, humane.Error) {
	request, pendingErr := server.pending(ctx, id, true)
	if pendingErr != nil {
		return "", pendingErr
	}

	if request.Problem != "" {
		return "", ErrNoRequest
	}

	if !allow {
		return server.Refusal(request, &Problem{Code: codeAccessDenied, Text: "The person said no."}), nil
	}

	if !server.May(principal, request) {
		return "", ErrNotAllowed
	}

	code := secret(codePrefix)

	encoded, encodeErr := json.Marshal(grantedCode{Request: request, Person: signedIn})
	if encodeErr != nil {
		return "", humane.Wrap(encodeErr, "The answer could not be kept.", "Start the sign-in again from the program.")
	}

	if putErr := server.values.Put(ctx, codeKey(code), encoded, codeLifetime); putErr != nil {
		return "", humane.Wrap(putErr, "The answer could not be kept.", "Try again in a few seconds.")
	}

	server.record(ctx, v1alpha1.AuditEntry{
		At: server.clock().UTC(), Actor: signedIn.ID, Action: ActionAllow, Target: signedIn.ID, TargetName: signedIn.Name,
		Details: map[string]string{"server": request.Server, "client": request.Client.ID, "program": request.Client.Name, "redirect": request.RedirectHost()},
	})

	return server.Back(request, url.Values{responseCode: {code}}), nil
}
