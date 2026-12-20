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
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/endpoint"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/screen"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/guard/secret"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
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
	signals, signalsErr := app.newSignals(ctx, "serve")
	if signalsErr != nil {
		return signalsErr
	}
	defer signals.close(ctx)

	metrics, metricsErr := signals.meters.NewRequest()
	if metricsErr != nil {
		return metricsErr
	}

	connections := app.newConnections(settings)

	store, storeErr := connections.newRedis(settings.State.Redis)
	if storeErr != nil {
		return storeErr
	}
	defer func() { _ = store.Close() }()

	gate := retention.NewGate(residencies(settings))
	watcher := snapshot.New(store, gate, signals.Logger)
	shared := grace.New(stateotel.New(store, signals.Tracer), watcher.Blocked, signals.Logger)
	serving := &serving{settings: settings, connections: connections, gate: gate, watcher: watcher, shared: shared, metrics: metrics, signals: signals, counters: store, replica: processID(), version: app.build.Version}
	serving.refusals = refused.New(store, serving.replica)

	handlers, handlersErr := serving.handlers(ctx)
	if handlersErr != nil {
		return handlersErr
	}

	lease := lifecycle.NewLease(func(ctx context.Context) humane.Error {
		renewErr := store.Renew(ctx, serving.replica, lifecycle.LeaseDuration)
		shared.Observe(renewErr)

		return renewErr
	})

	// The lease has to outlive ctx: while open streams finish, the replica
	// must not count as dead.
	background, stop := context.WithCancel(context.WithoutCancel(ctx))
	defer stop()

	go lifecycle.Loop(background, "renew lease", lifecycle.LeaseInterval, signals.Logger, lease.Renew)
	go lifecycle.Loop(background, "refresh snapshot", snapshot.Interval, signals.Logger, watcher.Refresh)
	go lifecycle.Loop(background, "settle late", flushInterval, signals.Logger, shared.Flush)
	go lifecycle.Loop(background, "count refusals", refused.Interval, signals.Logger, serving.refusals.Flush)
	go handlers.mirror.Run(background)

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", private(settings.Server.PublicURL, signals.meters.Handler()))
	handlers.inference.Register(mux)
	handlers.registerReplay(mux)

	server := lifecycle.NewServer(settings.Server.Listen, mux, signals.Logger,
		lifecycle.WithReadiness(func() bool {
			return watcher.Informed() && (lease.Held() || (shared.Away() && !shared.Expired()))
		}),
		// Probes that were written for LiteLLM ask here.
		lifecycle.WithProbePaths("/health/liveliness", "/health/readiness"),
		lifecycle.WithDrainDelay(settings.Server.DrainDelay), lifecycle.WithDrainTimeout(settings.Server.DrainTimeout))

	runErr := server.Run(ctx)

	flushCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), closeTimeout)
	defer cancel()

	if countErr := serving.refusals.Flush(flushCtx); countErr != nil {
		signals.Logger.Ctx(flushCtx).Warn("the last refused requests were not counted", zap.Error(countErr))
	}

	if flushErr := shared.Flush(flushCtx); flushErr != nil {
		signals.Logger.Ctx(flushCtx).Error("some requests could not be settled, see the log entries of each")
	}

	return runErr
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
	refusals    *refused.Tally
	replica     string
	version     string
}

// handlers are what the server offers.
type handlers struct {
	inference *endpoint.Handler
	mirror    *shadow.Mirror
	replay    *shadow.Replay
}

// registerReplay accepts copies, if a sender is configured.
func (handlers *handlers) registerReplay(mux *http.ServeMux) {
	if handlers.replay != nil {
		mux.Handle("POST "+shadow.Path, handlers.replay)
	}
}

func (serving *serving) handlers(ctx context.Context) (*handlers, humane.Error) {
	settings, logger := serving.settings, serving.signals.Logger

	providers, unavailable, providersErr := serving.connections.newProviders(ctx, settings, serving.gate, serving.signals)
	if providersErr != nil {
		return nil, providersErr
	}

	keys, keysErr := serving.connections.newKeys(ctx, settings.Sealing)
	if keysErr != nil {
		return nil, keysErr
	}

	decider := decide.New(settings, serving.gate, unavailable)
	budgets := budget.New(settings.Budgets, settings.ModelGroups)
	engine := policy.New()

	screening := screen.New(engine, newScanner(settings.Secrets, keys), decider.Groups,
		screen.WithEnforcement(settings.Secrets.Mode == config.SecretsEnforce), screen.WithMetrics(serving.metrics), screen.WithLogger(logger))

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

	verifier := jwt.New(settings.Auth.Issuers)
	limits := endpoint.WithBodyLimits(settings.Server.MaxBodyMiB<<20, settings.Server.MaxBufferedMiB<<20)
	found := &handlers{mirror: mirror}

	found.inference = endpoint.New(verifier, decider, execute.New(serving.shared, providers, serving.replica, append(slices.Clone(executing), execute.WithMirror(mirror))...),
		logger, serving.signals.Tracer, limits, endpoint.WithRules(screening), endpoint.WithAutoModels(serving.shared),
		endpoint.WithPublicURL(settings.Server.PublicURL), endpoint.WithMetrics(serving.metrics), endpoint.WithRefusals(serving.refusals),
		endpoint.WithDiscovery(discoveryOf(settings, serving.version)), endpoint.WithCodexCatalog(catalog),
		endpoint.WithContent(content.New(settings.Telemetry.Content, content.WithScanner(newScanner(config.Secrets{}, keys)))))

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
		replaying.limits, endpoint.WithRules(replaying.screening), endpoint.WithAutoModels(store), endpoint.WithClock(clock)).Register(mux)

	return mux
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
	}

	if serving.settings.Policies != "" {
		serving.watcher.Require(state.DocumentPolicies, func(content []byte) humane.Error {
			set, unpackErr := policy.Unpack(content)
			if unpackErr != nil {
				return unpackErr
			}

			engine.Use(set)

			return nil
		})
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

// private hides a handler from the address people use.
func private(publicURL string, handler http.Handler) http.Handler {
	public := ""
	if parsed, parseErr := url.Parse(publicURL); parseErr == nil {
		public = parsed.Host
	}

	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if public != "" && strings.EqualFold(request.Host, public) {
			http.NotFound(writer, request)

			return
		}

		handler.ServeHTTP(writer, request)
	})
}
