package issuer

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// Source is how the gateway knows a client.
type Source string

const (
	// SourceEntered is a client an administrator entered in `mcp.clients`.
	SourceEntered Source = "entered"

	// SourceDocument is a client whose ID is the address of a document
	// that describes it. Whoever controls the address is the client.
	SourceDocument Source = "document"

	// SourceRegistered is a client that registered itself. Its name is
	// whatever it said.
	SourceRegistered Source = "registered"
)

const (
	// documentSize is how much of a metadata document is read.
	documentSize = 64 << 10

	// documentTimeout bounds fetching one.
	documentTimeout = 5 * time.Second

	// documentKept is how long a document is used before it is fetched
	// again, and documentFailed how long a failure is remembered, so that
	// a request can't make the gateway call an address over and over.
	documentKept   = 10 * time.Minute
	documentFailed = 30 * time.Second

	// documentsKept is how many documents are remembered at once.
	documentsKept = 512

	// registeredPrefix starts the ID of a client that registered itself.
	registeredPrefix = "aigw_client_"

	// nameSize is how long a client's name may be on the consent page.
	nameSize = 80
)

// Client is a program that asks for tokens.
type Client struct {
	// ID is what it calls itself in requests.
	ID string `json:"id"`

	// Name is what people are shown.
	Name string `json:"name"`

	// Redirects are the addresses a browser may be sent back to.
	Redirects []string `json:"redirects"`

	// Source is how the gateway knows it.
	Source Source `json:"source"`
}

// Doer sends an HTTP request. The guarded client of pkg/mcp/dial is one.
type Doer interface {
	Do(request *http.Request) (*http.Response, error)
}

// Clients finds out who a client is.
type Clients struct {
	entered    map[string]Client
	documents  Doer
	registered Grants
	insecure   bool
	clock      func() time.Time

	lock  sync.Mutex
	known map[string]fetched
}

type fetched struct {
	client  Client
	problem humane.Error
	until   time.Time
}

// ClientsOption configures Clients.
type ClientsOption func(*Clients)

// WithDocuments lets clients name themselves by the address of a metadata
// document, fetched with the given client. It has to refuse private
// addresses: the address comes from whoever sends a request.
func WithDocuments(doer Doer) ClientsOption {
	return func(clients *Clients) { clients.documents = doer }
}

// WithRegistered lets clients in that registered themselves.
func WithRegistered(grants Grants) ClientsOption {
	return func(clients *Clients) { clients.registered = grants }
}

// WithInsecureDocuments accepts documents over plain HTTP, for a stack on
// a developer's computer.
func WithInsecureDocuments(allowed bool) ClientsOption {
	return func(clients *Clients) { clients.insecure = allowed }
}

// WithClientsClock injects the clock.
func WithClientsClock(clock func() time.Time) ClientsOption {
	return func(clients *Clients) { clients.clock = clock }
}

// NewClients returns the clients an administrator entered, and whatever
// the options add.
func NewClients(entered []Client, options ...ClientsOption) *Clients {
	clients := &Clients{entered: make(map[string]Client, len(entered)), clock: time.Now, known: map[string]fetched{}}

	for _, client := range entered {
		client.Source = SourceEntered
		clients.entered[client.ID] = client
	}

	for _, option := range options {
		option(clients)
	}

	return clients
}

// Find returns the client with an ID. The error is an *UnknownClientError
// when there is none, and its text is safe to show.
func (clients *Clients) Find(ctx context.Context, id string) (Client, humane.Error) {
	if client, isEntered := clients.entered[id]; isEntered {
		return client, nil
	}

	if strings.HasPrefix(id, registeredPrefix) && clients.registered != nil {
		client, found, findErr := clients.registered.RegisteredClient(ctx, id)
		if findErr != nil {
			return Client{}, findErr
		}

		if found {
			client.Source = SourceRegistered

			return client, nil
		}
	}

	if clients.documents != nil && clients.documentAddress(id) {
		return clients.document(ctx, id)
	}

	return Client{}, &UnknownClientError{ID: id, Reason: "The gateway doesn't know this client."}
}

// documentAddress reports whether an ID is an address a metadata document
// may be at: HTTPS, with a path, and without anything that could mean two
// documents or none (draft-ietf-oauth-client-id-metadata-document,
// section 3).
func (clients *Clients) documentAddress(id string) bool {
	address, parseErr := url.Parse(id)
	if parseErr != nil || address.Host == "" || address.User != nil || address.Fragment != "" || strings.Contains(id, "#") {
		return false
	}

	if address.Scheme != "https" && (address.Scheme != "http" || !clients.insecure) {
		return false
	}

	if address.Path == "" || address.Path == "/" {
		return false
	}

	for segment := range strings.SplitSeq(address.Path, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}

	return true
}

// document returns the client a metadata document describes, from memory
// if it was fetched a short while ago.
func (clients *Clients) document(ctx context.Context, id string) (Client, humane.Error) {
	now := clients.clock()

	clients.lock.Lock()
	seen, isKnown := clients.known[id]
	clients.lock.Unlock()

	if isKnown && now.Before(seen.until) {
		return seen.client, seen.problem
	}

	client, problem := clients.fetch(ctx, id)

	kept := documentKept
	if problem != nil {
		kept = documentFailed
	}

	clients.lock.Lock()
	defer clients.lock.Unlock()

	if len(clients.known) >= documentsKept {
		// Addresses come from requests. Forgetting all of them is cheap
		// and keeps a flood of made-up ones from growing the table.
		clients.known = map[string]fetched{}
	}

	clients.known[id] = fetched{client: client, problem: problem, until: now.Add(kept)}

	return client, problem
}

// metadata is the part of a client metadata document the gateway reads.
type metadata struct {
	ClientID  string   `json:"client_id"`
	Name      string   `json:"client_name"`
	Redirects []string `json:"redirect_uris"`
	Method    string   `json:"token_endpoint_auth_method"`
	Secret    string   `json:"client_secret"`
}

func (clients *Clients) fetch(ctx context.Context, id string) (Client, humane.Error) {
	ctx, cancel := context.WithTimeout(ctx, documentTimeout)
	defer cancel()

	unknown := func(reason string) (Client, humane.Error) {
		return Client{}, &UnknownClientError{ID: id, Reason: reason}
	}

	// The address comes from a stranger. The client it is fetched with
	// refuses private and local addresses at the dial and follows no
	// redirect, and Find only takes an HTTPS address with a path.
	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, id, http.NoBody) //nolint:gosec // G704: see above.
	if requestErr != nil {
		return unknown("Its ID is no address the gateway can fetch.")
	}

	request.Header.Set("Accept", "application/json")

	response, sendErr := clients.documents.Do(request)
	if sendErr != nil {
		return unknown("The gateway could not fetch the document that describes it.")
	}

	defer func() { _ = response.Body.Close() }()

	// A redirect would let the document of one address speak for another.
	if response.StatusCode != http.StatusOK {
		return unknown("The address of the document that describes it answered with status " + strconv.Itoa(response.StatusCode) + ".")
	}

	body, readErr := io.ReadAll(io.LimitReader(response.Body, documentSize+1))
	if readErr != nil || len(body) > documentSize {
		return unknown("The document that describes it is too large or could not be read.")
	}

	var described metadata
	if decodeErr := json.Unmarshal(body, &described); decodeErr != nil {
		return unknown("The document that describes it is no JSON.")
	}

	return described.client(id)
}

// client checks a document against the address it came from.
func (described metadata) client(id string) (Client, humane.Error) {
	unknown := func(reason string) (Client, humane.Error) {
		return Client{}, &UnknownClientError{ID: id, Reason: reason}
	}

	switch {
	case described.ClientID != id:
		// Otherwise any page that serves somebody else's document could
		// pass for that client.
		return unknown("The document that describes it names another client.")
	case described.Secret != "" || (described.Method != "" && described.Method != methodNone):
		return unknown("It wants to prove itself with a secret, and the gateway only knows clients without one.")
	case len(described.Redirects) == 0:
		return unknown("The document that describes it names no redirect address.")
	}

	for _, redirect := range described.Redirects {
		if _, fine := usable(redirect); !fine {
			return unknown("The document that describes it names a redirect address a browser can't be sent to.")
		}
	}

	return Client{ID: id, Name: shownName(described.Name, id), Redirects: described.Redirects, Source: SourceDocument}, nil
}

// shownName is a client's name as a person may read it: one line of
// printable text. Without one it is the host of its address.
func shownName(name, id string) string {
	clean := strings.Map(func(char rune) rune {
		// Format characters turn text around or hide it: U+202E makes
		// "evil" read as "live".
		if unicode.IsControl(char) || unicode.Is(unicode.Cf, char) {
			return -1
		}

		return char
	}, strings.TrimSpace(name))

	if runes := []rune(clean); len(runes) > nameSize {
		clean = string(runes[:nameSize]) + "..."
	}

	if clean != "" {
		return clean
	}

	if address, parseErr := url.Parse(id); parseErr == nil && address.Host != "" {
		return address.Host
	}

	return "A program without a name"
}
