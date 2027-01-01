package app

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/hub"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/connect"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/shadow"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
	"github.com/spechtlabs/ai-gateway/pkg/store/postgres"
	"github.com/spechtlabs/ai-gateway/web"
)

// entraExchange is the audience Entra expects in a token of another
// platform.
// https://learn.microsoft.com/en-us/entra/workload-id/workload-identity-federation
const entraExchange = "gcp-id://api://AzureADTokenExchange"

// Admin serves the web UI and the usage API until ctx ends.
func (app *App) Admin(ctx context.Context, path string) humane.Error {
	settings, loadErr := app.LoadConfig(ctx, path)
	if loadErr != nil {
		return loadErr
	}

	people, openErr := app.openAdmin(ctx, settings, path, app.newConnections(settings))
	if openErr != nil {
		return openErr
	}
	defer people.close(ctx)

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", private(settings.DashboardURL(), people.signals.meters.Handler()))
	people.register(mux)

	return lifecycle.NewServer(settings.Admin.Listen, mux, people.signals.Logger, lifecycle.WithReadiness(people.ready), lifecycle.WithDrainTimeout(closeTimeout)).Run(ctx)
}

// openAdmin builds the web UI and the usage API. path is the configuration
// file, which admins can read there.
func (app *App) openAdmin(ctx context.Context, settings *config.Config, path string, connections *connections) (*role, humane.Error) {
	if settings.Store.Postgres.Address == "" {
		return nil, humane.New("The admin role needs a database.", "Set `store.postgres.address`, and run `aigw migrate`.")
	}

	people, roleErr := app.newRole(ctx, "admin")
	if roleErr != nil {
		return nil, roleErr
	}

	signals := people.signals

	shared, release, sharedErr := connections.openRedis(settings.State.Redis)
	if sharedErr != nil {
		return people.failed(ctx, sharedErr)
	}

	people.later(release)

	database, giveBack, databaseErr := connections.openDatabase(ctx, settings)
	if databaseErr != nil {
		return people.failed(ctx, databaseErr)
	}

	people.later(giveBack)

	// A session asks the directory at every use, not only at sign-in.
	_, known := newProvisioned(settings, jwt.New(settings.Auth.Issuers))

	manager, managerErr := connections.newSignIn(settings, known, shared, signals, rememberSignIn(database, signals))
	if managerErr != nil {
		return people.failed(ctx, managerErr)
	}

	view, viewErr := connections.view(ctx, path)
	if viewErr != nil {
		return people.failed(ctx, viewErr)
	}

	budgets, limited, engine, watcher := watchDocuments(settings, shared, signals, connections.own)

	known.show(&view, settings, limited, engine)

	// The limits stay current while the last requests finish.
	background, stop := context.WithCancel(context.WithoutCancel(ctx))
	people.later(func(context.Context) { stop() })

	known.watch(watcher)

	go lifecycle.Loop(background, "refresh snapshot", app.refresh, signals.Logger, watcher.Refresh)

	provisioning, scimErr := connections.newSCIM(background, settings, database, shared, signals)
	if scimErr != nil {
		return people.failed(ctx, scimErr)
	}

	pieces, partsErr := connections.adminParts(ctx, settings, shared, manager, signals, database, database, database, engine)
	if partsErr != nil {
		return people.failed(ctx, partsErr)
	}

	pieces.letClientsSignIn(connections.clientIssuer(settings, shared, database, known, watcher.Blocked, signals, database, engine))
	pieces.start(background, shared, database)

	handler := adminapi.New(database, shared, manager, budget.NewRuled(budgets, engine), newCatalog(settings, engine), append(pieces.options,
		adminapi.WithAdminGroups(settings.Auth.AdminGroups), adminapi.WithViewerGroups(settings.Auth.ViewerGroups),
		adminapi.WithConfig(view), listsProvisioned(settings, database), adminapi.WithSupport(settings.Admin.Support.Name, settings.Admin.Support.URL), adminapi.WithDiscovery(discoveryOf(settings, app.build.Version)), adminapi.WithLogger(signals.Logger), adminapi.WithSignIn(pieces.signIn), adminapi.WithPrefix(settings.PathPrefix()), adminapi.WithWebUI(web.NewHandler(web.WithPrefix(settings.PathPrefix()))),
		adminapi.WithShadowCandidates(slices.Sorted(maps.Keys(settings.Shadow.Candidates))), adminapi.WithShadowNumbers(&numbers{counters: shared}),
	)...)

	people.register = func(mux *http.ServeMux) {
		mux.Handle("/", handler)
		mux.Handle("GET "+connect.DocumentPath, pieces.signIn)
		provisioning(mux)
	}
	people.ready = watcher.Informed

	return people, nil
}

// watchDocuments keeps the limits of the file and the policies current.
// Admins see both as soon as replicas apply them.
func watchDocuments(settings *config.Config, shared state.Replica, signals *signals, mine *own) (*budget.Book, *atomic.Pointer[budget.Limits], *policy.Engine, *snapshot.Watcher) {
	budgets, limited := budget.New(settings.Budgets), &atomic.Pointer[budget.Limits]{}
	watcher := snapshot.New(shared, retention.NewGate(nil), signals.Logger)

	watcher.Handle(state.DocumentLimits, func(content []byte) humane.Error {
		limits, parseErr := budget.ParseLimits(content, settings.Budgets)
		if parseErr != nil {
			return parseErr
		}

		budgets.SetLimits(limits)
		limited.Store(limits)

		return nil
	})
	mine.limit(watcher, state.DocumentLimits)

	engine := watchPolicies(settings, watcher, signals)
	mine.limit(watcher, state.DocumentPolicies)

	return budgets, limited, engine, watcher
}

// watchPolicies keeps the policies current that replicas decide with. The
// rules decide what the lists show, so the role isn't ready before it has
// them.
func watchPolicies(settings *config.Config, watcher *snapshot.Watcher, signals *signals) *policy.Engine {
	engine := policy.New()
	if settings.Policies != "" {
		watcher.Require(state.DocumentPolicies, engine.Follow(keptRules(signals)))
	}

	return engine
}

// keptRules logs that the published policies have a kind that doesn't
// compile. The engine took the other kinds and decides with the rules of
// that kind which it had before.
func keptRules(signals *signals) func(humane.Error) {
	return func(problem humane.Error) {
		signals.Logger.Error("policies of one kind don't compile, the ones before stay and the other kinds were loaded", zap.Error(problem))
	}
}

// rememberSignIn makes whoever signs in to the web UI a user, so that an
// admin finds them before their first request. A gateway without SCIM knows
// nobody otherwise. A failure is logged and the person is signed in anyway:
// their first request records them as well.
func rememberSignIn(database *postgres.Database, signals *signals) session.Option {
	return session.WithSignedIn(func(ctx context.Context, principal identity.Principal, at time.Time) {
		if recordErr := database.SignedIn(ctx, principal.ID, principal.Name, principal.Groups, at); recordErr != nil {
			signals.Logger.Ctx(ctx).Warn("a sign-in could not be recorded, so the person is no user before their first request", zap.Error(recordErr))
		}
	})
}

func (connections *connections) newSignIn(settings *config.Config, known provisioned, values session.Values, signals *signals, more ...session.Option) (*session.Manager, humane.Error) {
	login, verifier := settings.SignIn(), known.tokens
	chosen := session.Settings{
		Name: login.Issuer, Issuer: settings.IssuerURL(login.Issuer), ClientID: login.ClientID, Scopes: login.Scopes,
		PublicURL: settings.DashboardURL(),
	}

	reference := login.ClientSecret
	if reference == "" {
		reference = entraExchange
	}

	options := []session.Option{session.WithLogger(signals.Logger), session.WithDirectory(known.apply)}

	// On a laptop there is no platform that signs an identity token.
	if login.ClientSecret != "" || !settings.Development {
		source, sourceErr := connections.secrets.Source(reference)
		if sourceErr != nil {
			return nil, humane.Wrap(sourceErr, "`auth.login.clientSecret` can't be used.", "Correct the reference.")
		}

		options = append(options, session.WithCredential(func(ctx context.Context) (session.Credential, humane.Error) {
			value, tokenErr := source.Token(ctx)
			if login.ClientSecret != "" {
				return session.Credential{Secret: value}, tokenErr
			}

			return session.Credential{Assertion: value}, tokenErr
		}))
	}

	return session.New(chosen, verifier, values, append(options, more...)...), nil
}

func (connections *connections) view(ctx context.Context, path string) (adminapi.ConfigView, humane.Error) {
	content, readErr := connections.files.Read(ctx, path)
	if readErr != nil {
		return adminapi.ConfigView{}, readErr
	}

	shown, redactErr := adminapi.Redact(content)
	if redactErr != nil {
		return adminapi.ConfigView{}, humane.Wrap(redactErr, fmt.Sprintf("The configuration %q can't be shown.", path), "Run `aigw config validate`.")
	}

	return adminapi.ConfigView{YAML: shown}, nil
}

// numbers implements adminapi.ShadowNumbers.
type numbers struct {
	counters state.Counters
}

// Report implements adminapi.ShadowNumbers.
func (numbers *numbers) Report(ctx context.Context, run v1alpha1.ShadowRun) (v1alpha1.ShadowReport, humane.Error) {
	fields, examples, countErr := numbers.counters.Counted(ctx, shadow.Counter(run.ID))
	if countErr != nil {
		return v1alpha1.ShadowReport{}, countErr
	}

	return shadow.NewReport(run, fields, examples), nil
}

// catalogView implements adminapi.Catalog.
type catalogView struct {
	settings *config.Config
	models   *hub.Catalog
	routes   *route.Table
}

func newCatalog(settings *config.Config, engine *policy.Engine) *catalogView {
	return &catalogView{settings: settings, models: hub.New(settings, engine), routes: route.New(settings.Upstreams)}
}

// Models implements adminapi.Catalog.
func (view *catalogView) Models(ctx context.Context, principal identity.Principal, everything bool) []hub.Entry {
	return view.models.Models(ctx, principal, everything)
}

// Upstreams implements adminapi.Catalog.
func (view *catalogView) Upstreams() []adminapi.Upstream {
	listed := make([]adminapi.Upstream, 0, len(view.settings.Upstreams))

	for name, upstream := range view.settings.Upstreams {
		item := adminapi.Upstream{Name: name, Type: string(upstream.Type), Residency: upstream.Residency}

		for _, entry := range upstream.Models {
			target, known := view.routes.Get(name, entry.Model)
			if !known {
				continue
			}

			item.Models = append(item.Models, adminapi.UpstreamModel{Model: entry.Model, Candidate: candidateOf(target)})
		}

		listed = append(listed, item)
	}

	return listed
}

// contentStore says what the admin API has to know about stored content.
// It reads the sealing keys only where content is kept, because nothing
// else in this role needs them.
func (connections *connections) contentStore(ctx context.Context, settings *config.Config) (adminapi.ContentStore, humane.Error) {
	stored := adminapi.ContentStore{On: settings.Store.StoresContent(), Keep: settings.Store.KeepContent, Readers: settings.Auth.ContentReaders}
	if !stored.On {
		return stored, nil
	}

	keys, keysErr := connections.newKeys(ctx, settings.Sealing, "sealing.keys")
	if keysErr != nil {
		return stored, humane.Wrap(keysErr, "The stored content can't be opened without the sealing keys.",
			"Give the admin role the same `sealing.keys` as the replicas, or set `store.content` to `none`.")
	}

	if sealing := newLocker(settings.Sealing, keys); sealing != nil {
		stored.Opener = sealing
	}

	return stored, nil
}
