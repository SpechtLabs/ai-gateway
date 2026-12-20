// Package scim is the SCIM 2.0 server that an identity provider sends users
// and groups to (RFC 7643 and RFC 7644). It is written for the provisioning
// service of Microsoft Entra first, which differs from the RFCs in places:
// each such place says so where it is handled.
//
//	scim.go       the server, its routes and its answers
//	users.go      /Users
//	groups.go     /Groups
//	patch.go      PATCH operations on a resource
//	paths.go      attribute paths and filters
//	access.go     who may call: static tokens, tokens of an issuer, federation
//	token.go      the token endpoint of the federation, its limit and its audit
//	discovery.go  /ServiceProviderConfig, /ResourceTypes and /Schemas
//
// The server keeps what it is sent through store.Directory and calls a hook
// after every change, so that the caller can publish the directory. It never
// logs a body or a credential.
package scim

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

const (
	// Path is where the server answers. A load balancer needs one rule for
	// this prefix.
	Path = "/scim/v2/"

	// TokenPath is where an identity provider exchanges its own signed
	// token for one of the gateway.
	TokenPath = Path + "oauth/token"

	// ContentType is the media type of SCIM.
	ContentType = "application/scim+json"

	// maxBody bounds a request. A group with 5,000 members is below half
	// a megabyte.
	maxBody = 4 << 20
)

// Server answers SCIM requests.
type Server struct {
	directory store.Directory
	access    *Access
	clock     func() time.Time
	logger    *otelzap.Logger
	changed   func()
	strict    bool
	source    func(request *http.Request) string
	attempts  *limiter
	mux       *http.ServeMux
}

var _ http.Handler = (*Server)(nil)

// Option configures a Server.
type Option func(*Server)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(server *Server) { server.clock = clock }
}

// WithLogger sets where refused and failed requests are logged.
func WithLogger(logger *otelzap.Logger) Option {
	return func(server *Server) { server.logger = logger }
}

// WithChanged sets what is called after every change, to publish it.
func WithChanged(changed func()) Option {
	return func(server *Server) { server.changed = changed }
}

// WithStrictMembers refuses to add a member the server doesn't know,
// instead of keeping a placeholder for them.
func WithStrictMembers(strict bool) Option {
	return func(server *Server) { server.strict = strict }
}

// WithSource sets what names the sender of a token request, for the limit
// and the audit log. Without it, that is the address the connection comes
// from, which behind a proxy is the proxy.
func WithSource(source func(request *http.Request) string) Option {
	return func(server *Server) { server.source = source }
}

// WithTokenLimit sets how many token requests of one source are answered in
// a span of time: this many that are refused, and this many that get a
// token. The default is DefaultTokenRequests a minute.
func WithTokenLimit(most int, per time.Duration) Option {
	return func(server *Server) { server.attempts = newLimiter(most, per) }
}

// New returns a server that keeps users and groups in the directory and
// lets in whom access lets in.
func New(directory store.Directory, access *Access, options ...Option) *Server {
	server := &Server{
		directory: directory, access: access, clock: time.Now, logger: otelzap.New(zap.NewNop()), changed: func() {}, mux: http.NewServeMux(),
		source: peer, attempts: newLimiter(DefaultTokenRequests, time.Minute),
	}

	for _, option := range options {
		option(server)
	}

	routes := map[string]func(call) (reply, *failure){
		"GET " + Path + "ServiceProviderConfig": server.config,
		"GET " + Path + "ResourceTypes":         server.resourceTypes,
		"GET " + Path + "ResourceTypes/{id}":    server.resourceType,
		"GET " + Path + "Schemas":               server.schemas,
		"GET " + Path + "Schemas/{id}":          server.schema,
		"GET " + Path + "Users":                 server.listUsers,
		"POST " + Path + "Users":                server.createUser,
		"GET " + Path + "Users/{id}":            server.readUser,
		"PUT " + Path + "Users/{id}":            server.replaceUser,
		"PATCH " + Path + "Users/{id}":          server.patchUser,
		"DELETE " + Path + "Users/{id}":         server.deleteUser,
		"GET " + Path + "Groups":                server.listGroups,
		"POST " + Path + "Groups":               server.createGroup,
		"GET " + Path + "Groups/{id}":           server.readGroup,
		"PUT " + Path + "Groups/{id}":           server.replaceGroup,
		"PATCH " + Path + "Groups/{id}":         server.patchGroup,
		"DELETE " + Path + "Groups/{id}":        server.deleteGroup,
	}

	for pattern, handle := range routes {
		server.mux.Handle(pattern, server.serve(handle))
	}

	server.mux.HandleFunc("POST "+TokenPath, server.token)
	server.mux.HandleFunc(Path, func(writer http.ResponseWriter, request *http.Request) {
		write(writer, reply{}, refuse(http.StatusNotFound, "", "There is nothing at this address. The server has /Users, /Groups, /ServiceProviderConfig, /ResourceTypes and /Schemas."))
	})

	return server
}

// ServeHTTP implements http.Handler.
func (server *Server) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	server.mux.ServeHTTP(writer, request)
}

// call is a request of a client that may call.
type call struct {
	request *http.Request
	client  string
	body    []byte
}

func (request call) ctx() context.Context {
	return request.request.Context()
}

// base is the address of the server, for the locations of resources.
func (request call) base() string {
	return "https://" + request.request.Host + strings.TrimSuffix(Path, "/")
}

// reply is a successful answer.
type reply struct {
	status   int
	body     any //nolint:golint-sl,nolintlint // Whatever encodes to the JSON of the answer.
	location string
}

// failure is an answer that says what was wrong, in the form of RFC 7644,
// section 3.12.
type failure struct {
	status int
	kind   string
	detail string
	cause  error
}

func refuse(status int, kind, detail string) *failure {
	return &failure{status: status, kind: kind, detail: detail}
}

// failed turns a problem of the store into an answer.
func failed(problem humane.Error) *failure {
	if _, missing := errors.AsType[*store.NotFoundError](problem); missing {
		return refuse(http.StatusNotFound, "", problem.Error())
	}

	if _, conflict := errors.AsType[*store.ConflictError](problem); conflict {
		return refuse(http.StatusConflict, "uniqueness", problem.Error())
	}

	if _, invalid := errors.AsType[*store.InvalidError](problem); invalid {
		return refuse(http.StatusBadRequest, "invalidValue", problem.Error())
	}

	return &failure{status: http.StatusInternalServerError, detail: "The gateway could not store the change. Try again.", cause: problem}
}

func (server *Server) serve(handle func(call) (reply, *failure)) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		client, clientErr := server.access.Client(request)
		if clientErr != nil {
			server.logger.Ctx(request.Context()).Warn("scim request refused", zap.String("path", request.URL.Path), zap.Error(clientErr))
			writer.Header().Set("WWW-Authenticate", "Bearer")
			write(writer, reply{}, refuse(http.StatusUnauthorized, "", "The request has no credential this gateway accepts."))

			return
		}

		body, readErr := io.ReadAll(http.MaxBytesReader(writer, request.Body, maxBody))
		if readErr != nil {
			write(writer, reply{}, refuse(http.StatusRequestEntityTooLarge, "", "The request is larger than 4 MB."))

			return
		}

		answer, problem := handle(call{request: request, client: client, body: body})
		if problem != nil && problem.status >= http.StatusInternalServerError {
			server.logger.Ctx(request.Context()).Error("scim request failed", zap.String("method", request.Method), zap.String("path", request.URL.Path),
				zap.String("client", client), zap.Error(problem.cause))
		}

		write(writer, answer, problem)
	})
}

func write(writer http.ResponseWriter, answer reply, problem *failure) {
	writer.Header().Set("Content-Type", ContentType)

	if problem != nil {
		writer.WriteHeader(problem.status)

		body := object{keySchemas: []string{schemaError}, "status": strconv.Itoa(problem.status), "detail": problem.detail}
		if problem.kind != "" {
			body["scimType"] = problem.kind
		}

		_ = json.NewEncoder(writer).Encode(body)

		return
	}

	if answer.location != "" {
		writer.Header().Set("Location", answer.location)
	}

	if answer.body == nil {
		writer.Header().Del("Content-Type")
		writer.WriteHeader(http.StatusNoContent)

		return
	}

	writer.WriteHeader(answer.status)
	_ = json.NewEncoder(writer).Encode(answer.body)
}

// entry returns the audit entry of a change by this client.
func (server *Server) entry(request call, action, target string, details map[string]string) v1alpha1.AuditEntry {
	return v1alpha1.AuditEntry{At: server.clock().UTC(), Actor: "scim:" + request.client, Action: action, Target: target, Details: details}
}

// decode reads a resource from a request and removes what a client can't
// set.
func decode(body []byte) (object, *failure) {
	var resource object

	if decodeErr := json.Unmarshal(body, &resource); decodeErr != nil || resource == nil {
		return nil, refuse(http.StatusBadRequest, "invalidSyntax", "The body of the request is not a JSON object.")
	}

	protect(resource)

	return resource, nil
}

// protect removes the attributes the server owns, and the password, which
// the gateway has no use for and therefore doesn't keep.
func protect(resource object) {
	for _, name := range []string{"id", keyMeta, keySchemas, "groups", "password"} {
		delete(resource, find(resource, name))
	}

	// A null is an attribute without a value, which is no attribute.
	for name, value := range resource {
		if value == nil {
			delete(resource, name)
		}
	}
}

// stored reads a resource the server kept.
func stored(resource []byte) object {
	decoded := object{}

	// What the server stored is what it encoded.
	_ = json.Unmarshal(resource, &decoded)

	return decoded
}

// encode writes a resource for keeping.
func encode(resource object) []byte {
	encoded, encodeErr := json.Marshal(resource)
	if encodeErr != nil {
		return []byte(`{}`) // What was decoded from JSON can be encoded.
	}

	return encoded
}

// changedKeys names the attributes two versions of a resource differ in.
func changedKeys(before, after object) string {
	var names []string

	for _, name := range sortedKeys(before) {
		if _, kept := after[name]; !kept || !same(before[name], after[name]) {
			names = append(names, name)
		}
	}

	for _, name := range sortedKeys(after) {
		if _, had := before[name]; !had {
			names = append(names, name)
		}
	}

	slices.Sort(names)

	return strings.Join(names, ",")
}

func same(left, right any) bool { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	return string(encodeValue(left)) == string(encodeValue(right))
}

func encodeValue(value any) []byte { //nolint:golint-sl,nolintlint // A SCIM value has any JSON type.
	encoded, _ := json.Marshal(value) //nolint:errchkjson // What was decoded from JSON can be encoded.

	return encoded
}

func sortedKeys(holder object) []string {
	return slices.Sorted(maps.Keys(holder))
}

// schemasOf lists the schemas of a resource: its own, and every extension
// it has attributes of.
func schemasOf(core string, resource object) []string {
	schemas := []string{core}

	for _, name := range sortedKeys(resource) {
		if len(name) > 4 && strings.EqualFold(name[:4], "urn:") {
			schemas = append(schemas, name)
		}
	}

	return schemas
}

func meta(kind, location string, created, changed time.Time) object {
	return object{
		keyResourceType: kind, keyLocation: location,
		"created": created.UTC().Format("2006-01-02T15:04:05.000Z"), "lastModified": changed.UTC().Format("2006-01-02T15:04:05.000Z"),
	}
}

// window reads `startIndex` and `count`. A count of 0 asks for the total
// alone.
func window(request *http.Request) (int, int, bool, *failure) {
	query := request.URL.Query()
	start, count, totalOnly := 1, 0, false

	if given := query.Get("startIndex"); given != "" {
		parsed, parseErr := strconv.Atoi(given)
		if parseErr != nil {
			return 0, 0, false, refuse(http.StatusBadRequest, "invalidValue", "startIndex is not a number.")
		}

		start = max(parsed, 1)
	}

	if given := query.Get("count"); given != "" {
		parsed, parseErr := strconv.Atoi(given)
		if parseErr != nil {
			return 0, 0, false, refuse(http.StatusBadRequest, "invalidValue", "count is not a number.")
		}

		count, totalOnly = max(parsed, 0), parsed <= 0
	}

	return start, count, totalOnly, nil
}

// list is a ListResponse of RFC 7644, section 3.4.2.
func list(resources []object, total, start int) reply {
	if resources == nil {
		resources = []object{}
	}

	return reply{status: http.StatusOK, body: object{
		keySchemas: []string{schemaList}, "totalResults": total, "startIndex": start, "itemsPerPage": len(resources), "Resources": resources,
	}}
}

// wants reports whether an answer should contain an attribute, by the
// `attributes` and `excludedAttributes` parameters.
func wants(request *http.Request, attribute string) bool {
	named := func(parameter string) bool {
		for name := range strings.SplitSeq(request.URL.Query().Get(parameter), ",") {
			if strings.EqualFold(strings.TrimSpace(name), attribute) {
				return true
			}
		}

		return false
	}

	if named("excludedAttributes") {
		return false
	}

	return request.URL.Query().Get("attributes") == "" || named("attributes")
}

// unsupported is the answer to a filter the server can't apply.
func unsupported(filter string) *failure {
	return refuse(http.StatusBadRequest, "invalidFilter", fmt.Sprintf("The filter %q is not supported. Use `eq`, alone or joined by `and`, on userName, externalId, id, displayName or emails[type eq \"work\"].value.", filter))
}
