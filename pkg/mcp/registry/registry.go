// Package registry serves the gateway's MCP servers in the format of the
// MCP registry, so that a client that reads a registry finds them without
// anybody writing them into a file.
//
//	registry.go  the routes and who may see what
//	wire.go      the JSON the registry API defines
//
// It follows the generic registry API, version 0.1, with the `server.json`
// schema of 2025-12-11:
// https://github.com/modelcontextprotocol/registry/blob/main/docs/reference/api/openapi.yaml
//
// A server is listed as `<the gateway's host, reversed>/<key>` with one
// remote, its address at the gateway. A caller sees the servers they may
// use. Without a sign-in nobody sees anything, unless an administrator
// opened the registry and marked servers as public.
package registry

import (
	"cmp"
	"encoding/base64"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
)

const (
	// Version is the one version every server has. The gateway serves
	// whatever is behind the address, so there is nothing to choose.
	Version = "1.0.0"

	// latest is the name clients ask the newest version by.
	latest = "latest"

	// defaultLimit and maxLimit bound a page, as the official registry
	// does.
	defaultLimit = 30
	maxLimit     = 100

	// maxText is the longest title and description the schema allows.
	maxText = 100

	base = "/v0.1/servers"

	// versions is the part of a path that follows the name of a server.
	versions = "versions"
)

// Server is one MCP server as the registry lists it.
type Server struct {
	// Key is the server's key at the gateway.
	Key string

	// Title and Description are what people read.
	Title       string
	Description string

	// Public lists the server for callers who are not signed in, where
	// the registry is open to them.
	Public bool
}

// Handler serves the registry.
type Handler struct {
	servers   []Server
	gateway   string
	header    bool
	verifier  identity.Verifier
	allows    func(identity.Principal, string) bool
	blocked   func() map[string]string
	anonymous bool
}

// listed is a server with what the registry says about it.
type listed struct {
	Server
	detail detail
}

// Option changes how the registry is built.
type Option func(*options)

type options struct {
	anonymous bool
	header    bool
	blocked   func() map[string]string
}

// WithAnonymous lets callers without a sign-in see the public servers.
func WithAnonymous(anonymous bool) Option {
	return func(set *options) { set.anonymous = anonymous }
}

// WithHeader says in every entry that the server wants a token in the
// `Authorization` header, for a gateway where programs can't sign in by
// themselves. A client then asks the person for it.
func WithHeader(header bool) Option {
	return func(set *options) { set.header = header }
}

// WithBlocked gives the people who are blocked, by ID.
func WithBlocked(blocked func() map[string]string) Option {
	return func(set *options) { set.blocked = blocked }
}

// New returns the registry of the servers at the gateway's address.
// `allows` says whether a person may use a server.
func New(gateway string, servers []Server, verifier identity.Verifier, allows func(identity.Principal, string) bool, changes ...Option) *Handler {
	set := options{blocked: func() map[string]string { return nil }}
	for _, change := range changes {
		change(&set)
	}

	handler := &Handler{
		servers: slices.Clone(servers), gateway: strings.TrimRight(gateway, "/"), header: set.header,
		verifier: verifier, allows: allows, blocked: set.blocked, anonymous: set.anonymous,
	}

	// Every name starts with the same namespace, so this is the order
	// of the names, which the cursor relies on.
	slices.SortFunc(handler.servers, func(left, right Server) int { return strings.Compare(left.Key, right.Key) })

	return handler
}

// address is where clients reach the gateway: what the configuration
// says, and without that the address this request came to.
func (handler *Handler) address(request *http.Request) string {
	if handler.gateway != "" {
		return handler.gateway
	}

	scheme := "http"
	if request.TLS != nil || request.Header.Get("X-Forwarded-Proto") == "https" {
		scheme = "https"
	}

	return scheme + "://" + request.Host
}

// Namespace is the gateway's host the way the registry names things:
// reversed, as in `com.example.aigw`. An IP address stays as it is.
func Namespace(gateway string) string {
	host := gateway

	if parsed, parseErr := url.Parse(gateway); parseErr == nil && parsed.Hostname() != "" {
		host = parsed.Hostname()
	}

	if net.ParseIP(host) != nil {
		return strings.ReplaceAll(host, ":", "-")
	}

	labels := strings.Split(strings.ToLower(host), ".")
	slices.Reverse(labels)

	return strings.Join(labels, ".")
}

// Name is what a server is called in the registry.
func Name(gateway, key string) string {
	return Namespace(gateway) + "/" + key
}

func describe(namespace, gateway string, server Server, header bool) detail {
	described := detail{
		Schema: schema, Name: namespace + "/" + server.Key, Title: short(server.Title),
		Description: short(server.Description), Version: Version,
		Remotes: []remote{{Type: "streamable-http", URL: gateway + "/mcp/" + server.Key}},
	}

	if described.Description == "" {
		described.Description = short("The MCP server " + cmp.Or(server.Title, server.Key) + ", through the gateway.")
	}

	if header {
		described.Remotes[0].Headers = []input{{
			Name: "Authorization", Required: true, Secret: true,
			Description: "`Bearer` and the token that `aigw token` prints. It is valid for a short time.",
		}}
	}

	return described
}

// short cuts a text to what the schema allows, at a whole character.
func short(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) <= maxText {
		return text
	}

	return string([]rune(text)[:maxText-1]) + "…"
}

// Register adds the routes. A name has a slash in it, which a client
// sends encoded or as it is.
func (handler *Handler) Register(mux *http.ServeMux) {
	mux.HandleFunc("GET "+base, handler.list)
	mux.HandleFunc("GET "+base+"/{rest...}", handler.one)
	mux.HandleFunc("OPTIONS "+base, preflight)
	mux.HandleFunc("OPTIONS "+base+"/", preflight)
}

// open sets the headers GitHub Copilot asks of a registry. A browser
// sends no cookie along, and the gateway takes none here.
func open(writer http.ResponseWriter) {
	header := writer.Header()
	header.Set("Access-Control-Allow-Origin", "*")
	header.Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	header.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
}

func preflight(writer http.ResponseWriter, _ *http.Request) {
	open(writer)
	writer.WriteHeader(http.StatusNoContent)
}

// visible returns the servers the caller may see. It has answered
// already when it reports false.
func (handler *Handler) visible(writer http.ResponseWriter, request *http.Request) ([]listed, bool) {
	open(writer)
	// What a person may use is theirs to see, not a cache's.
	writer.Header().Set("Cache-Control", "private, no-store")
	writer.Header().Set("Vary", "Authorization")

	token, hasBearer := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")
	if !hasBearer || token == "" {
		if handler.anonymous {
			return handler.listed(request, func(server Server) bool { return server.Public }), true
		}

		writer.Header().Set("WWW-Authenticate", "Bearer")
		fail(writer, http.StatusUnauthorized, "Sign in to see the MCP servers: send the token from `aigw token` as `Authorization: Bearer <token>`.")

		return nil, false
	}

	principal, verifyErr := handler.verifier.Verify(request.Context(), token)
	if verifyErr != nil {
		writer.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
		fail(writer, http.StatusUnauthorized, verifyErr.Error())

		return nil, false
	}

	if _, blocked := handler.blocked()[principal.ID]; blocked {
		fail(writer, http.StatusForbidden, "Your account is blocked. Contact an administrator.")

		return nil, false
	}

	return handler.listed(request, func(server Server) bool { return handler.allows(principal, server.Key) }), true
}

// listed describes the servers to keep, in the order of their names.
func (handler *Handler) listed(request *http.Request, keep func(Server) bool) []listed {
	gateway := handler.address(request)
	namespace := Namespace(gateway)
	kept := make([]listed, 0, len(handler.servers))

	for _, server := range handler.servers {
		if keep(server) {
			kept = append(kept, listed{Server: server, detail: describe(namespace, gateway, server, handler.header)})
		}
	}

	return kept
}

func filter(servers []listed, keep func(listed) bool) []listed {
	kept := make([]listed, 0, len(servers))

	for _, server := range servers {
		if keep(server) {
			kept = append(kept, server)
		}
	}

	return kept
}

func (handler *Handler) list(writer http.ResponseWriter, request *http.Request) {
	servers, allowed := handler.visible(writer, request)
	if !allowed {
		return
	}

	query := request.URL.Query()

	if wanted := query.Get("version"); wanted != "" && wanted != latest && wanted != Version {
		servers = nil
	}

	if search := strings.ToLower(query.Get("search")); search != "" {
		servers = filter(servers, func(server listed) bool {
			return strings.Contains(strings.ToLower(server.detail.Name), search) || strings.Contains(strings.ToLower(server.detail.Title), search)
		})
	}

	limit, limitErr := strconv.Atoi(query.Get("limit"))
	if limitErr != nil || limit < 1 {
		limit = defaultLimit
	}

	limit = min(limit, maxLimit)

	// The cursor is the name of the last server of the page before.
	if after, cursorErr := base64.RawURLEncoding.DecodeString(query.Get("cursor")); cursorErr == nil && len(after) > 0 {
		servers = filter(servers, func(server listed) bool { return server.detail.Name > string(after) })
	}

	page := page{Servers: make([]entry, 0, min(limit, len(servers)))}

	for _, server := range servers[:min(limit, len(servers))] {
		page.Servers = append(page.Servers, entryOf(server))
	}

	if len(servers) > limit {
		page.Metadata.NextCursor = base64.RawURLEncoding.EncodeToString([]byte(servers[limit-1].detail.Name))
	}

	page.Metadata.Count = len(page.Servers)

	answer(writer, http.StatusOK, page)
}

// asked takes the path below the list apart: the name of a server, and
// the version if one is named. The name has a slash in it, which a client
// sends encoded or as it is, so the routes of the mux can't tell the
// parts apart.
func asked(request *http.Request) (name, version string, single, valid bool) {
	parts := strings.Split(strings.TrimPrefix(request.URL.EscapedPath(), base+"/"), "/")

	for index, part := range parts {
		plain, unescapeErr := url.PathUnescape(part)
		if unescapeErr != nil {
			return "", "", false, false
		}

		parts[index] = plain
	}

	// With the slash as it is, the name takes two parts.
	if len(parts) >= 3 && parts[2] == versions && parts[1] != versions {
		parts = append([]string{parts[0] + "/" + parts[1]}, parts[2:]...)
	}

	switch {
	case len(parts) == 2 && parts[1] == versions:
		return parts[0], "", false, true
	case len(parts) == 3 && parts[1] == versions:
		return parts[0], parts[2], true, true
	default:
		return "", "", false, false
	}
}

// one answers for a single server: its versions, or one of them.
// Somebody who may not use a server learns no more than that there is
// none of that name.
func (handler *Handler) one(writer http.ResponseWriter, request *http.Request) {
	servers, allowed := handler.visible(writer, request)
	if !allowed {
		return
	}

	name, version, single, valid := asked(request)
	at := slices.IndexFunc(servers, func(server listed) bool { return server.detail.Name == name })

	switch {
	case !valid || at < 0:
		fail(writer, http.StatusNotFound, "Server not found")
	case !single:
		list := page{Servers: []entry{entryOf(servers[at])}}
		list.Metadata.Count = 1

		answer(writer, http.StatusOK, list)
	case version != latest && version != Version:
		fail(writer, http.StatusNotFound, "Version not found")
	default:
		answer(writer, http.StatusOK, entryOf(servers[at]))
	}
}

func answer(writer http.ResponseWriter, status int, body any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}

func fail(writer http.ResponseWriter, status int, text string) {
	answer(writer, status, problem{Error: text})
}
