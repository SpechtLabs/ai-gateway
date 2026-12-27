// Package adminapi serves the gateway's own API: usage, sessions, budgets
// and administration, as described in api/schema/openapi.yaml. It also
// mounts the sign-in and the web UI.
//
//	adminapi.go   the Handler and what it needs
//	routes.go     the routes, and who may use them
//	respond.go    answers and errors
//	usage.go      events, totals and sessions
//	budgets.go    budgets and grants
//	users.go      users and blocks
//	groups.go     groups, and the rules that name them
//	upstreams.go  models and the health of upstreams
//	config.go     the loaded configuration
//	shadow.go     shadow runs
//
// People see their own usage. Viewers and admins see everyone's, and only
// admins change things. Every change leaves an entry in the audit log.
package adminapi

import (
	"cmp"
	"context"
	"net/http"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/hub"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store"
)

// Store is the part of pkg/store the API uses.
type Store interface {
	store.Reader
	store.Writer
}

// Linker matches the users an identity provider sent to the people who
// sent requests. store.Directory has this method.
type Linker interface {
	// LinkDirectory remembers which provisioned users of the issuer are
	// people who sent requests.
	LinkDirectory(ctx context.Context, issuer string) humane.Error
}

// Callers says who sent a request. session.Manager has this method.
type Callers interface {
	// Authenticate returns the caller.
	Authenticate(request *http.Request) (session.Caller, humane.Error)
}

// Budgets lists the budgets of a user. budget.Ruled has this method.
type Budgets interface {
	// All returns every budget of the user in the configured order, with
	// the limits the rules of the policies give them.
	All(ctx context.Context, principal identity.Principal, now time.Time) []budget.Applied
}

// Catalog knows models and upstreams.
type Catalog interface {
	// Models returns the entries of the model hub. With everything it
	// includes models the caller could ask for.
	Models(ctx context.Context, principal identity.Principal, everything bool) []hub.Entry

	// Upstreams returns every upstream.
	Upstreams() []Upstream
}

// Upstream is an upstream from the configuration.
type Upstream struct {
	// Name is the configured name.
	Name string

	// Type is the kind of provider.
	Type string

	// Residency is where it processes data.
	Residency string

	// Models are the models it can run.
	Models []UpstreamModel
}

// UpstreamModel is a model at an upstream.
type UpstreamModel struct {
	// Model is the name clients use.
	Model string

	// Candidate is how the shared state knows it, with its quota.
	Candidate state.Candidate
}

// ShadowNumbers reads the numbers of a shadow run while they are fresh.
type ShadowNumbers interface {
	// Report returns the numbers so far.
	Report(ctx context.Context, run v1alpha1.ShadowRun) (v1alpha1.ShadowReport, humane.Error)
}

// Handler serves the API, the sign-in and the web UI.
type Handler struct {
	store   Store
	state   state.Admin
	callers Callers
	budgets Budgets
	catalog Catalog

	linker Linker
	issuer string

	adminGroups  []string
	viewerGroups []string
	content      ContentStore
	readers      *readerCount
	support      *v1alpha1.Support
	config       ConfigView
	discovery    v1alpha1.Discovery
	numbers      ShadowNumbers
	review       ToolReview
	control      ToolControl
	clients      ClientSignIn
	serverTitles map[string]string
	keepClients  time.Duration
	tools        ToolServers
	candidates   []string
	signIn       http.Handler
	webUI        http.Handler
	prefix       string
	logger       *otelzap.Logger
	clock        func() time.Time

	mux *http.ServeMux
}

var (
	_ Callers = (*session.Manager)(nil)
	_ Budgets = (*budget.Ruled)(nil)
)

// Option configures a Handler.
type Option func(*Handler)

// WithAdminGroups names the groups that may change things. Without any,
// nobody can.
func WithAdminGroups(groups []string) Option {
	return func(handler *Handler) { handler.adminGroups = groups }
}

// WithProvisioning says that an identity provider sends the users of this
// issuer by SCIM. The lists of users and groups then match them to the
// people who sent requests before they answer, by the rule the directory
// uses, so that nobody is listed twice.
func WithProvisioning(linker Linker, issuer string) Option {
	return func(handler *Handler) { handler.linker, handler.issuer = linker, issuer }
}

// WithViewerGroups names the groups that may read everyone's usage.
func WithViewerGroups(groups []string) Option {
	return func(handler *Handler) { handler.viewerGroups = groups }
}

// WithConfig sets the configuration to show.
func WithConfig(config ConfigView) Option {
	return func(handler *Handler) { handler.config = config }
}

// WithSupport names whom people ask for help. Without a URL there is nobody.
func WithSupport(name, url string) Option {
	return func(handler *Handler) {
		if url != "" {
			handler.support = &v1alpha1.Support{Name: cmp.Or(name, "Support"), URL: url}
		}
	}
}

// WithDiscovery sets what the gateway tells programs about itself. The web
// UI shows it to people who set up a client.
func WithDiscovery(document v1alpha1.Discovery) Option {
	return func(handler *Handler) { handler.discovery = document }
}

// WithShadowNumbers sets where the numbers of running shadow runs come from.
func WithShadowNumbers(numbers ShadowNumbers) Option {
	return func(handler *Handler) { handler.numbers = numbers }
}

// WithShadowCandidates names the tags a shadow run can be started for.
func WithShadowCandidates(tags []string) Option {
	return func(handler *Handler) { handler.candidates = tags }
}

// WithSignIn mounts the sign-in at `/auth/`.
func WithSignIn(signIn http.Handler) Option {
	return func(handler *Handler) { handler.signIn = signIn }
}

// UIPath is where the web UI lives. The export in `web` is built for it.
const UIPath = "/ui/"

// WithWebUI mounts the web UI at UIPath. web.Handler brings its own caching and
// security headers.
func WithWebUI(webUI http.Handler) Option {
	return func(handler *Handler) { handler.webUI = webUI }
}

// WithPrefix names the path that people see in front of every address and a
// proxy takes away, such as `/aigw`. The default is none.
func WithPrefix(prefix string) Option {
	return func(handler *Handler) { handler.prefix = prefix }
}

// WithLogger injects the logger.
func WithLogger(logger *otelzap.Logger) Option {
	return func(handler *Handler) { handler.logger = logger }
}

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(handler *Handler) { handler.clock = clock }
}

// New returns the handler.
func New(stored Store, shared state.Admin, callers Callers, budgets Budgets, catalog Catalog, options ...Option) *Handler {
	handler := &Handler{
		store: stored, state: shared, callers: callers, budgets: budgets, catalog: catalog,
		logger: otelzap.New(zap.NewNop()), clock: time.Now, mux: http.NewServeMux(),
	}
	for _, option := range options {
		option(handler)
	}

	for _, route := range handler.routes() {
		handler.mux.Handle(route.pattern, handler.serve(route))
	}

	handler.mux.HandleFunc("/api/", handler.unknown)

	if handler.signIn != nil {
		handler.mux.Handle("/auth/", handler.signIn)
	}

	if handler.webUI != nil {
		// The UI has a prefix of its own, so that one address can serve it
		// next to the inference API, which owns `/v1/`.
		handler.mux.Handle(UIPath, http.StripPrefix(strings.TrimSuffix(UIPath, "/"), handler.webUI))

		// Without its own route, the mux would answer `/ui` with a redirect
		// that lacks the prefix.
		toUI := http.RedirectHandler(handler.prefix+UIPath, http.StatusFound)
		handler.mux.Handle("GET /{$}", toUI)
		handler.mux.Handle("GET "+strings.TrimSuffix(UIPath, "/"), toUI)
	}

	return handler
}

// ServeHTTP implements http.Handler.
func (handler *Handler) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	handler.mux.ServeHTTP(writer, request)
}
