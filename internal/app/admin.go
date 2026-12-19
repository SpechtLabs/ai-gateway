package app

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"sync/atomic"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/adminapi"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/jwt"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/shadow"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/state/snapshot"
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

	if settings.Store.Postgres.Address == "" {
		return humane.New("The admin role needs a database.", "Set `store.postgres.address`, and run `aigw migrate`.")
	}

	signals, signalsErr := app.newSignals(ctx, "admin")
	if signalsErr != nil {
		return signalsErr
	}
	defer signals.close(ctx)

	connections := app.newConnections(settings)

	shared, sharedErr := connections.newRedis(settings.State.Redis)
	if sharedErr != nil {
		return sharedErr
	}
	defer func() { _ = shared.Close() }()

	database, databaseErr := connections.newDatabase(ctx, settings)
	if databaseErr != nil {
		return databaseErr
	}
	defer database.Close()

	if currentErr := database.Current(ctx); currentErr != nil {
		return currentErr
	}

	manager, managerErr := connections.newSignIn(settings, shared, signals)
	if managerErr != nil {
		return managerErr
	}

	view, viewErr := connections.view(ctx, path)
	if viewErr != nil {
		return viewErr
	}

	budgets, limited, watcher := watchLimits(settings, shared, signals)

	view.People = func() map[string]string {
		if limits := limited.Load(); limits != nil {
			return adminapi.NamedUsers(settings, limits.Users())
		}

		return adminapi.NamedUsers(settings, nil)
	}

	go lifecycle.Loop(ctx, "refresh snapshot", snapshot.Interval, signals.Logger, watcher.Refresh)

	signIn := http.NewServeMux()
	manager.Register(signIn)

	mux := http.NewServeMux()
	mux.Handle("GET /metrics", private(settings.Admin.PublicURL, signals.meters.Handler()))
	mux.Handle("/", adminapi.New(database, shared, manager, budgets, newCatalog(settings),
		adminapi.WithAdminGroups(settings.Auth.AdminGroups), adminapi.WithViewerGroups(settings.Auth.ViewerGroups),
		adminapi.WithConfig(view), adminapi.WithLogger(signals.Logger), adminapi.WithSignIn(signIn), adminapi.WithWebUI(web.NewHandler()),
		adminapi.WithShadowCandidates(slices.Sorted(maps.Keys(settings.Shadow.Candidates))), adminapi.WithShadowNumbers(&numbers{counters: shared}),
	))

	return lifecycle.NewServer(settings.Admin.Listen, mux, signals.Logger, lifecycle.WithReadiness(watcher.Informed), lifecycle.WithDrainTimeout(closeTimeout)).Run(ctx)
}

// watchLimits keeps the limits of the file current. Admins see them as soon
// as replicas apply them.
func watchLimits(settings *config.Config, shared state.Replica, signals *signals) (*budget.Book, *atomic.Pointer[budget.Limits], *snapshot.Watcher) {
	budgets, limited := budget.New(settings.Budgets, settings.ModelGroups), &atomic.Pointer[budget.Limits]{}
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

	return budgets, limited, watcher
}

func (connections *connections) newSignIn(settings *config.Config, values session.Values, signals *signals) (*session.Manager, humane.Error) {
	login, verifier := settings.Auth.Login, jwt.New(settings.Auth.Issuers)
	chosen := session.Settings{Name: login.Issuer, ClientID: login.ClientID, Scopes: login.Scopes, PublicURL: settings.Admin.PublicURL}

	if position := slices.IndexFunc(settings.Auth.Issuers, func(issuer config.Issuer) bool { return issuer.Name == login.Issuer }); position >= 0 {
		chosen.Issuer = settings.Auth.Issuers[position].Issuer
	}

	reference := login.ClientSecret
	if reference == "" {
		reference = entraExchange
	}

	options := []session.Option{session.WithLogger(signals.Logger)}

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

	return session.New(chosen, verifier, values, options...), nil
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
	decider  *decide.Decider
	routes   *route.Table
}

func newCatalog(settings *config.Config) *catalogView {
	return &catalogView{settings: settings, decider: decide.New(settings, retention.NewGate(nil), nil), routes: route.New(settings.Routes, settings.Upstreams)}
}

// Models implements adminapi.Catalog. A model can be smaller at one upstream
// than at another, so the smallest counts.
func (view *catalogView) Models(principal identity.Principal) []v1alpha1.Model {
	models := view.decider.Models(principal)
	listed := make([]v1alpha1.Model, 0, len(models))

	for _, model := range models {
		item := v1alpha1.Model{Name: model.Name, DisplayName: model.DisplayName, Metadata: model.Metadata}

		for _, target := range view.routes.Candidates(principal, model.Name) {
			limits := view.limits(target.Upstream, model.Name)
			item.ContextWindow, item.MaxOutput = smaller(item.ContextWindow, limits.ContextWindow), smaller(item.MaxOutput, limits.MaxOutput)
		}

		listed = append(listed, item)
	}

	return listed
}

func (view *catalogView) limits(upstream, model string) config.Limits {
	for _, entry := range view.settings.Upstreams[upstream].Models {
		if entry.Model == model {
			return entry.Limits
		}
	}

	return config.Limits{}
}

// smaller ignores 0, which means unknown.
func smaller(left, right int64) int64 {
	if left == 0 || right == 0 {
		return max(left, right)
	}

	return min(left, right)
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
