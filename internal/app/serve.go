package app

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.opentelemetry.io/otel/trace/noop"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/convert"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/keyring"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/locker"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/keep"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/screen"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/change"
	mcpendpoint "github.com/spechtlabs/ai-gateway/pkg/mcp/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/journal"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/registry"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/signer"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/shadow"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/grace"
	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
	"github.com/spechtlabs/ai-gateway/pkg/state/stateotel"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/content"
	"github.com/spechtlabs/ai-gateway/pkg/telemetry/metric"
	"github.com/spechtlabs/ai-gateway/pkg/websearch"
	"github.com/spechtlabs/ai-gateway/pkg/websearch/agentcore"
	searchmock "github.com/spechtlabs/ai-gateway/pkg/websearch/mock"
	"github.com/spechtlabs/ai-gateway/pkg/worker"
)

const (
	// flushInterval is how soon settlements that waited are sent when Redis
	// is back.
	flushInterval = time.Second

	// scannedBlocks is how many blocks the secret scanner remembers. One
	// takes 200 bytes.
	scannedBlocks = 200_000
)

// Serve runs the inference API until ctx ends.
func (app *App) Serve(ctx context.Context, settings *config.Config) humane.Error {
	inference, openErr := app.openServe(ctx, settings, app.newConnections(settings))
	if openErr != nil {
		return openErr
	}
	defer inference.close(ctx)

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", private(settings.Server.PublicURL, inference.signals.meters.Handler()))
	inference.register(mux)

	runErr := lifecycle.NewServer(settings.Server.Listen, mux, inference.signals.Logger, serveOptions(settings, inference.ready, inference.drain)...).Run(ctx)

	inference.flush(ctx)

	return runErr
}

// serveOptions are how a server that answers inference requests starts and
// stops.
func serveOptions(settings *config.Config, ready func() bool, drain func()) []lifecycle.Option {
	if drain == nil {
		drain = func() {}
	}

	return []lifecycle.Option{
		lifecycle.WithOnShutdown(drain),
		lifecycle.WithReadiness(ready),
		// Probes that were written for LiteLLM ask here.
		lifecycle.WithProbePaths("/health/liveliness", "/health/readiness"),
		lifecycle.WithDrainDelay(settings.Server.DrainDelay), lifecycle.WithDrainTimeout(settings.Server.DrainTimeout),
	}
}

// openServe builds the inference API and starts what keeps it informed.
func (app *App) openServe(ctx context.Context, settings *config.Config, connections *connections) (*role, humane.Error) {
	inference, roleErr := app.newRole(ctx, "serve")
	if roleErr != nil {
		return nil, roleErr
	}

	signals := inference.signals

	metrics, metricsErr := signals.meters.NewRequest()
	if metricsErr != nil {
		return inference.failed(ctx, metricsErr)
	}

	store, release, storeErr := connections.openRedis(settings.State.Redis)
	if storeErr != nil {
		return inference.failed(ctx, storeErr)
	}

	inference.later(release)

	gate := retention.NewGate(residencies(settings))
	watcher := snapshot.New(store, gate, signals.Logger)
	shared := grace.New(stateotel.New(store, signals.Tracer), watcher.Blocked, signals.Logger)
	serving := &serving{settings: settings, connections: connections, gate: gate, watcher: watcher, shared: shared, metrics: metrics, signals: signals, counters: store, contents: store, denials: store, calls: store, vault: store, values: store, sessions: store, tally: store, mail: store, replica: processID(), version: app.build.Version}
	serving.refusals = refused.New(store, serving.replica)

	handlers, handlersErr := serving.handlers(ctx)
	if handlersErr != nil {
		return inference.failed(ctx, handlersErr)
	}

	tools, toolsErr := serving.mcp(ctx, handlers)
	if toolsErr != nil {
		return inference.failed(ctx, toolsErr)
	}

	handlers.tools = tools

	lease := lifecycle.NewLease(func(ctx context.Context) humane.Error {
		renewErr := store.Renew(ctx, serving.replica, lifecycle.LeaseDuration)
		shared.Observe(renewErr)

		return renewErr
	})

	// The lease has to outlive ctx: while open streams finish, the replica
	// must not count as dead.
	background, stop := context.WithCancel(context.WithoutCancel(ctx))
	inference.later(func(context.Context) { stop() })

	go lifecycle.Loop(background, "renew lease", lifecycle.LeaseInterval, signals.Logger, lease.Renew)
	go lifecycle.Loop(background, "refresh snapshot", app.refresh, signals.Logger, serving.refresh(handlers))
	go lifecycle.Loop(background, "settle late", flushInterval, signals.Logger, shared.Flush)
	go lifecycle.Loop(background, "count refusals", refused.Interval, signals.Logger, serving.refusals.Flush)

	drain, listenErr := handlers.listen(background, store, signals)
	if listenErr != nil {
		return inference.failed(ctx, listenErr)
	}

	inference.drain = drain

	inference.register = handlers.register
	inference.ready = func() bool {
		return watcher.Informed() && (lease.Held() || (shared.Away() && !shared.Expired()))
	}
	inference.flush = func(ctx context.Context) { serving.finish(ctx, handlers) }

	return inference, nil
}

// finish hands over what the replica still holds when it stops.
func (serving *serving) finish(ctx context.Context, handlers *handlers) {
	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()

	logger := serving.signals.Logger

	if countErr := serving.refusals.Flush(flushCtx); countErr != nil {
		logger.Ctx(flushCtx).Warn("the last refused requests were not counted", zap.Error(countErr))
	}

	// Content of the last requests is still on its way to Redis.
	handlers.kept.Wait(flushCtx)
	handlers.denied.Wait(flushCtx)
	handlers.calls.Wait(flushCtx)

	if countErr := handlers.denied.Finish(flushCtx); countErr != nil {
		logger.Ctx(flushCtx).Warn("the last unlisted refusals were not counted", zap.Error(countErr))
	}

	// On a Redis that a worker is about to fill, this waits for it.
	if flushErr := serving.shared.Drain(flushCtx); flushErr != nil {
		logger.Ctx(flushCtx).Error("some requests could not be settled, see the log entries of each")
	}
}

// serving holds the parts of the `serve` role.
type serving struct {
	settings    *config.Config
	connections *connections
	gate        *retention.Gate
	watcher     *snapshot.Watcher
	shared      *grace.Store
	metrics     *metric.Request
	signals     *signals
	counters    state.Counters
	contents    state.Contents
	denials     state.Denials
	calls       state.Calls
	vault       secretState

	// sessions is where replicas share the sessions with MCP servers.
	sessions state.Shared

	// mail carries a person's answers to a server's questions from the
	// replica that gets them to the one that holds the call.
	mail state.Mailbox

	// tally counts the calls of MCP tools per person, server and minute.
	tally    state.Tally
	values   issuer.Reader
	refusals *refused.Tally
	replica  string
	version  string
}

// refresh returns what looks for news in Redis, and acts on it.
func (serving *serving) refresh(handlers *handlers) func(ctx context.Context) humane.Error {
	return func(ctx context.Context) humane.Error {
		refreshErr := serving.watcher.Refresh(ctx)
		if refreshErr != nil {
			return refreshErr
		}

		if serving.watcher.Complete() {
			serving.shared.Restored()
		}

		handlers.sweep(ctx)

		return nil
	}
}

// sweep ends the MCP requests an administrator stopped since the last
// look, now and not when their calls happen to end.
func (handlers *handlers) sweep(ctx context.Context) {
	if handlers.tools != nil {
		handlers.tools.Sweep(ctx)
	}
}

// handlers are what the server offers.
type handlers struct {
	inference *endpoint.Handler
	tools     *mcpendpoint.Handler

	// signed signs the tokens for MCP servers with `auth: signed`, and
	// serves the public keys. Nil without such a server.
	signed   *signer.Signer
	registry *registry.Handler
	verifier identity.Verifier
	people   provisioned
	engine   *policy.Engine
	scanner  *secret.Scanner
	kept     *keep.Keeper
	denied   *refused.Recorder
	calls    *journal.Recorder
	mirror   *shadow.Mirror
	replay   *shadow.Replay
}

// register adds everything the replica answers to the mux.
func (handlers *handlers) register(mux *http.ServeMux) {
	handlers.inference.Register(mux)

	if handlers.tools != nil {
		handlers.tools.Register(mux)
		handlers.registry.Register(mux)
	}

	if handlers.signed != nil {
		mux.Handle("GET "+signer.Path, handlers.signed)
	}

	handlers.registerReplay(mux)
}

// listen starts what the MCP servers and clients of this replica need in
// the background: saying that its signing key is in use, and passing the
// news that somebody's tools changed on to the clients that wait for it.
// It returns what ends their streams when the replica stops taking
// requests. Two metrics say how much of it is going on. The records of
// refused requests and the copies for a shadow run leave from here too.
func (handlers *handlers) listen(ctx context.Context, feed state.Feed, signals *signals) (func(), humane.Error) {
	go lifecycle.Loop(ctx, "count unlisted refusals", refused.Interval, signals.Logger, handlers.denied.Flush)
	go handlers.mirror.Run(ctx)

	handlers.publishKey(ctx, signals)

	if handlers.tools == nil {
		return nil, nil
	}

	for _, watched := range []struct {
		name, description string
		read              func() int
	}{
		{"aigw_mcp_open_requests", "Requests to MCP servers under way on this replica.", handlers.tools.Open},
		{"aigw_mcp_listening_streams", "Streams on which MCP clients wait to hear that their tools changed, on this replica.", handlers.tools.Listening},
	} {
		watchErr := signals.meters.Watch(watched.name, watched.description, func() []metric.Value { return []metric.Value{{Number: float64(watched.read())}} })
		if watchErr != nil {
			return nil, watchErr
		}
	}

	go lifecycle.Loop(ctx, "tell clients that tools changed", change.Every, signals.Logger, change.NewWatcher(feed, handlers.tools.Changed).Poll)

	return handlers.tools.Drain, nil
}

// changed tells the MCP clients that wait for it that the tools of every
// server may be others: an administrator approved some, took some back or
// switched something off or on.
func (handlers *handlers) changed() {
	if handlers.tools != nil {
		handlers.tools.Changed(change.Change{})
	}
}

// publishKey goes on saying that the replica's signing key is in use, if
// it signs tokens for MCP servers.
func (handlers *handlers) publishKey(ctx context.Context, signals *signals) {
	if handlers.signed != nil {
		go lifecycle.Loop(ctx, "publish the signing key", signer.PublishEvery, signals.Logger, handlers.signed.Publish)
	}
}

// registerReplay accepts copies, if a sender is configured.
func (handlers *handlers) registerReplay(mux *http.ServeMux) {
	if handlers.replay != nil {
		mux.Handle("POST "+shadow.Path, handlers.replay)
	}
}

// screening is what checks a request against the policies.
func (serving *serving) screening(engine *policy.Engine, scanner *secret.Scanner) *screen.Screen {
	settings := serving.settings

	return screen.New(engine, scanner,
		screen.WithEnforcement(settings.Secrets.Mode == config.SecretsEnforce), screen.WithMetrics(serving.metrics), screen.WithLogger(serving.signals.Logger),
		screen.WithMCP(slices.Sorted(maps.Keys(settings.MCP.Servers)), settings.GatewayURL()))
}

func (serving *serving) handlers(ctx context.Context) (*handlers, humane.Error) {
	settings, logger := serving.settings, serving.signals.Logger

	providers, unavailable, providersErr := serving.connections.newProviders(ctx, settings, serving.gate, serving.signals)
	if providersErr != nil {
		return nil, providersErr
	}

	keys, keysErr := serving.connections.newKeys(ctx, settings.Sealing, "sealing.keys")
	if keysErr != nil {
		return nil, keysErr
	}

	engine := policy.New()
	decider := decide.New(settings, engine, serving.gate, unavailable)
	budgets := budget.New(settings.Budgets)

	scanner := newScanner(settings.Secrets, keys)
	screening := serving.screening(engine, scanner)

	mirror, mirrorErr := serving.newMirror()
	if mirrorErr != nil {
		return nil, mirrorErr
	}

	screening.Report(mirror.ComparesPolicies, mirror.ReportPolicies)
	serving.watch(decider, budgets, engine)
	serving.watchShadow(mirror, screening)

	executing := []execute.Option{
		execute.WithMaxConcurrent(settings.Server.MaxConcurrentPerUser), execute.WithLogger(logger), execute.WithMetrics(serving.metrics), execute.WithRefusals(serving.refusals),
		execute.WithBudgets(budgets), execute.WithFailover(settings.Failover), execute.WithDefaultMaxOutput(maxOutputs(settings)),
	}

	if len(keys) > 0 {
		executing = append(executing, execute.WithSealing(convert.New(seal.New(keyring.New(settings.Sealing.Active, keys))), settings.Failover.EncryptedAgentMessages))
	}

	if settings.Secrets.Mode != config.SecretsOff {
		executing = append(executing, execute.WithInspector(screening))
	}

	if searcher := serving.searcher(); searcher != nil {
		executing = append(executing, execute.WithSearch(execute.Search{
			Searcher: searcher, Price: budget.ToMicros(settings.WebSearch.PricePerThousand / 1000),
			MaxUses: settings.WebSearch.MaxUses, StoresNothing: settings.WebSearch.Retention == config.RetentionNone,
		}))
	}

	catalog, catalogErr := codexCatalog(settings)
	if catalogErr != nil {
		return nil, catalogErr
	}

	verifier, people := serving.verifier()
	limits := endpoint.WithBodyLimits(settings.Server.MaxBodyMiB<<20, settings.Server.MaxBufferedMiB<<20)
	found := &handlers{verifier: verifier, people: people, engine: engine, scanner: scanner, mirror: mirror, kept: serving.keeper(keys, logger), denied: refused.NewRecorder(serving.denials, refused.WithRecorderLogger(logger), refused.WithDropped(serving.metrics.RefusalDropped))}

	found.inference = endpoint.New(verifier, decider, execute.New(serving.shared, providers, serving.replica, append(slices.Clone(executing), execute.WithMirror(mirror))...),
		logger, serving.signals.Tracer, limits, endpoint.WithRules(screening), endpoint.WithSessionModels(serving.shared),
		endpoint.WithPublicURL(settings.Server.PublicURL), endpoint.WithMetrics(serving.metrics), endpoint.WithRefusals(serving.refusals),
		endpoint.WithDiscovery(discoveryOf(settings, serving.version)), endpoint.WithCodexCatalog(catalog),
		endpoint.WithContent(content.New(settings.Telemetry.Content, content.WithScanner(newScanner(config.Secrets{}, keys)))),
		endpoint.WithDenials(found.denied), endpoint.WithUpstreamTypes(upstreamTypes(settings)),
		endpoint.WithKeeper(found.kept))

	if len(settings.Shadow.Senders) == 0 {
		return found, nil
	}

	rebuild := &replaying{
		verifier: verifier, decider: decider, names: slices.Collect(maps.Keys(providers)), gate: serving.gate, replica: serving.replica,
		screening: screening, limits: limits, executing: append(slices.Clone(executing), execute.WithMetrics(metric.Discard()), execute.WithRefusals(nil)),
	}
	found.replay = shadow.NewReplay(verifier, settings.Shadow.Senders, rebuild.handler, serving.counters, shadow.WithReplayLogger(logger))

	return found, nil
}

// replaying builds the inference API for copies of live requests.
type replaying struct {
	verifier  identity.Verifier
	decider   *decide.Decider
	names     []string
	gate      *retention.Gate
	replica   string
	screening *screen.Screen
	limits    endpoint.Option
	executing []execute.Option
}

// handler implements shadow.Build. Nothing it does leaves a trace.
func (replaying *replaying) handler(store state.Store, caller provider.Provider, clock func() time.Time) http.Handler {
	silent := otelzap.New(zap.NewNop())
	recorded := make(map[string]provider.Provider, len(replaying.names))

	for _, name := range replaying.names {
		recorded[name] = provider.NewGuarded(name, caller, replaying.gate)
	}

	options := append(slices.Clone(replaying.executing), execute.WithLogger(silent), execute.WithClock(clock))
	mux := http.NewServeMux()

	endpoint.New(replaying.verifier, replaying.decider, execute.New(store, recorded, replaying.replica, options...), silent, noop.NewTracerProvider().Tracer(""),
		replaying.limits, endpoint.WithRules(replaying.screening), endpoint.WithSessionModels(store), endpoint.WithClock(clock)).Register(mux)

	return mux
}

// verifier accepts the tokens of the configured issuers and applies what
// the identity provider sent by SCIM.
func (serving *serving) verifier() (identity.Verifier, provisioned) {
	verifier, people := newProvisioned(serving.settings, jwt.New(serving.settings.Auth.Issuers))
	people.watch(serving.watcher)

	return verifier, people
}

func (serving *serving) newMirror() (*shadow.Mirror, humane.Error) {
	candidates := map[string]shadow.Candidate{}

	for tag, address := range serving.settings.Shadow.Candidates {
		reference := serving.settings.Shadow.Credential
		if reference == "" {
			reference = "gcp-id://" + address
		}

		source, sourceErr := serving.connections.secrets.Source(reference)
		if sourceErr != nil {
			return nil, humane.Wrap(sourceErr, "`shadow.credential` can't be used.", "Correct the reference.")
		}

		candidates[tag] = shadow.Candidate{URL: address, Login: credential.NewBearer(source)}
	}

	return shadow.NewMirror(candidates, serving.counters, serving.signals.Logger), nil
}

func (serving *serving) watchShadow(mirror *shadow.Mirror, screening *screen.Screen) {
	serving.watcher.Handle(state.DocumentShadow, func(content []byte) humane.Error {
		run, parseErr := shadow.Parse(content)
		if parseErr != nil {
			return parseErr
		}

		mirror.Use(run)

		if run == nil || run.Tag != shadow.TagPolicies {
			screening.Try(nil)
		}

		return nil
	})
	serving.watcher.Handle(state.DocumentCandidatePolicies, func(content []byte) humane.Error {
		if len(content) == 0 {
			screening.Try(nil)

			return nil
		}

		set, unpackErr := policy.Unpack(content)
		if unpackErr != nil {
			return unpackErr
		}

		screening.Try(set)

		return nil
	})
}

// watch takes in what workers publish.
func (serving *serving) watch(decider *decide.Decider, budgets *budget.Book, engine *policy.Engine) {
	serving.watcher.Handle(state.DocumentPrices, func(content []byte) humane.Error {
		prices, parseErr := worker.ParsePrices(content)
		if parseErr != nil {
			return parseErr
		}

		decider.SetPrices(prices)

		return nil
	})

	if serving.settings.UserLimits != "" {
		serving.watcher.Require(state.DocumentLimits, func(content []byte) humane.Error {
			limits, parseErr := budget.ParseLimits(content, serving.settings.Budgets)
			if parseErr != nil {
				return parseErr
			}

			budgets.SetLimits(limits)

			return nil
		})
		serving.connections.own.limit(serving.watcher, state.DocumentLimits)
	}

	if serving.settings.Policies != "" {
		serving.watcher.Require(state.DocumentPolicies, engine.Follow(keptRules(serving.signals)))
		serving.connections.own.limit(serving.watcher, state.DocumentPolicies)
	}
}

func (serving *serving) searcher() websearch.Searcher {
	settings := serving.settings.WebSearch

	switch settings.Provider {
	case "agentcore":
		return agentcore.New(settings.Gateway, serving.connections.connector.AWS(agentcore.Service, settings.Region, settings.Role))
	case "mock":
		return searchmock.New(settings.Gateway)
	default:
		return nil
	}
}

// newScanner derives its key from the sealing key, which all replicas
// share.
// keeper returns what copies the content of requests. With `store.content:
// none` it is nil, and no body is copied. Without sealing keys it is nil
// too: content is never kept in the clear.
func (serving *serving) keeper(keys []keyring.Key, logger *otelzap.Logger) *keep.Keeper {
	settings := serving.settings

	return keep.New(serving.contents, newLocker(settings.Sealing, keys), settings.Store.Content, settings.Store.MaxContentBytes,
		keep.WithScanner(newScanner(config.Secrets{}, keys)), keep.WithLogger(logger))
}

// newLocker returns what seals stored content, or nil without keys.
func newLocker(settings config.Sealing, keys []keyring.Key) *locker.Locker {
	if len(keys) == 0 {
		return nil
	}

	return locker.New(keyring.New(settings.Active, keys))
}

func newScanner(settings config.Secrets, keys []keyring.Key) *secret.Scanner {
	key := []byte("development")
	if len(keys) > 0 {
		// The first key, not the active one: a rotation would change the
		// placeholders.
		key = keys[0].Secret
	}

	derived := hmac.New(sha256.New, key)
	derived.Write([]byte("aigw secret fingerprints"))

	return secret.New(derived.Sum(nil), secret.WithCache(secret.NewMemory(scannedBlocks)), secret.WithoutDetectors(settings.Disable))
}

func maxOutputs(settings *config.Config) map[string]int64 {
	limits := map[string]int64{}
	for _, model := range settings.Models {
		limits[model.Name] = model.DefaultMaxOutput
	}

	return limits
}

func residencies(settings *config.Config) map[string]string {
	byUpstream := make(map[string]string, len(settings.Upstreams))
	for name, upstream := range settings.Upstreams {
		byUpstream[name] = upstream.Residency
	}

	return byUpstream
}

// private hides a handler from the address people use, and from whoever comes
// through a load balancer. The caller writes the Host header, so another
// name there proves nothing: a request that was forwarded isn't the scraper,
// which asks the process itself.
func private(publicURL string, handler http.Handler) http.Handler {
	public := ""
	if parsed, parseErr := url.Parse(publicURL); parseErr == nil {
		public = parsed.Hostname()
	}

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		asked := url.URL{Host: request.Host}
		forwarded := request.Header.Get("X-Forwarded-For") != "" || request.Header.Get("Forwarded") != ""

		if forwarded || (public != "" && public != "localhost" && strings.EqualFold(asked.Hostname(), public)) {
			http.NotFound(writer, request)

			return
		}

		handler.ServeHTTP(writer, request)
	})
}

// upstreamTypes says which kind of provider each upstream is, for the name
// of the provider in a request's span.
func upstreamTypes(settings *config.Config) map[string]config.UpstreamType {
	kinds := make(map[string]config.UpstreamType, len(settings.Upstreams))
	for name, upstream := range settings.Upstreams {
		kinds[name] = upstream.Type
	}

	return kinds
}
