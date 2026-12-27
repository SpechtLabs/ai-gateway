package adminapi

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/guard/retention"
	"github.com/spechtlabs/ai-gateway/pkg/hub"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/session"
	"github.com/spechtlabs/ai-gateway/pkg/metering/budget"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	routing "github.com/spechtlabs/ai-gateway/pkg/routing/route"
	"github.com/spechtlabs/ai-gateway/pkg/state"
	"github.com/spechtlabs/ai-gateway/pkg/store/mocks"
)

// noon is a Wednesday.
var noon = time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)

func away() humane.Error { return humane.New("Something is away.", "Wait.") }

// fakeState is a small Redis: grants, blocks and documents.
type fakeState struct {
	state.Admin

	mutex     sync.Mutex
	failing   bool
	failAfter int // Fails once this many changes went through, if set.
	changes   int
	granted   map[string]int64
	blocked   map[string]string
	documents map[string]state.Document
}

func newFakeState() *fakeState {
	return &fakeState{granted: map[string]int64{}, blocked: map[string]string{}, documents: map[string]state.Document{}}
}

// change counts a change, unless Redis is away.
func (fake *fakeState) change() humane.Error {
	if fake.failing || (fake.failAfter > 0 && fake.changes >= fake.failAfter) {
		return away()
	}

	fake.changes++

	return nil
}

func (fake *fakeState) Budgets(_ context.Context, _ string, budgets []state.Budget, _ time.Time) ([]state.BudgetState, humane.Error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	states := make([]state.BudgetState, len(budgets))
	for index, asked := range budgets {
		granted := cost.Micros(fake.granted[asked.Name])
		states[index] = state.BudgetState{Name: asked.Name, Spent: 5, Limit: asked.Limit + granted, Granted: granted, Unlimited: asked.Unlimited, End: asked.End}
	}

	return states, nil
}

func (fake *fakeState) Grant(_ context.Context, _ string, raised state.Budget, amount int64, now time.Time) (time.Time, humane.Error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	if changeErr := fake.change(); changeErr != nil {
		return time.Time{}, changeErr
	}

	fake.granted[raised.Name] += amount

	if raised.Duration > 0 {
		// The window opened an hour ago.
		return now.Add(time.Duration(raised.Duration)*time.Second - time.Hour), nil
	}

	return time.Unix(raised.End, 0), nil
}

func (fake *fakeState) Block(_ context.Context, user, reason string) humane.Error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	if changeErr := fake.change(); changeErr != nil {
		return changeErr
	}

	fake.blocked[user] = reason

	return nil
}

func (fake *fakeState) Unblock(_ context.Context, user string) humane.Error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	if changeErr := fake.change(); changeErr != nil {
		return changeErr
	}

	delete(fake.blocked, user)

	return nil
}

func (fake *fakeState) Snapshot(context.Context) (state.Snapshot, humane.Error) {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	return state.Snapshot{Blocked: maps.Clone(fake.blocked), Proofs: []retention.Proof{
		{Upstream: "bedrock", Level: retention.LevelNone, Source: "asked AWS", CheckedAt: noon.Add(-time.Minute)},
		{Upstream: "foundry", Level: retention.LevelNone, Source: "asked Azure", CheckedAt: noon.Add(-time.Hour)},
	}}, nil
}

func (fake *fakeState) Health(_ context.Context, candidates []state.Candidate, _ time.Time) ([]state.CandidateHealth, humane.Error) {
	health := make([]state.CandidateHealth, len(candidates))
	for index, candidate := range candidates {
		if candidate.Pool != nil {
			health[index] = state.CandidateHealth{Used: 7, Limit: 80}
		} else {
			health[index] = state.CandidateHealth{SkippedUntil: noon.Add(time.Minute).Unix()}
		}
	}

	return health, nil
}

func (fake *fakeState) Publish(_ context.Context, document state.Document) humane.Error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()

	if changeErr := fake.change(); changeErr != nil {
		return changeErr
	}

	fake.documents[document.Name] = document

	return nil
}

// fakeCallers reads the caller from the test's own headers.
type fakeCallers struct{}

func (fakeCallers) Authenticate(request *http.Request) (session.Caller, humane.Error) {
	user := request.Header.Get("X-Test-User")
	if user == "" {
		return session.Caller{}, humane.New("You aren't signed in.", "Sign in.")
	}

	group, _, _ := strings.Cut(user, "-")

	principal := identity.Principal{ID: "entra:" + user, Name: user, Groups: []string{group}}

	return session.Caller{Principal: principal, SignedIn: principal, Cookie: request.Header.Get("X-Test-Cookie") != ""}, nil
}

type fakeCatalog struct{}

func (fakeCatalog) Models(_ context.Context, _ identity.Principal, everything bool) []hub.Entry {
	entries := []hub.Entry{{
		Model: v1alpha1.Model{Name: "opus", Allowed: true, Route: []v1alpha1.ModelRoute{{Upstream: "bedrock", Type: "bedrock", ModelID: "o"}, {Upstream: "foundry", Type: "foundry", ModelID: "g"}}},
		Targets: []routing.Target{
			{Upstream: "bedrock", ModelID: "o"},
			{Upstream: "foundry", ModelID: "g", Quota: &routing.Quota{TokensPerMinute: 100}},
		},
	}}

	if everything {
		entries = append(entries, hub.Entry{Model: v1alpha1.Model{Name: "fable", GrantedTo: []string{"research"}}})
	}

	return entries
}

func (fakeCatalog) Upstreams() []Upstream {
	return []Upstream{
		{Name: "foundry", Type: "foundry", Models: []UpstreamModel{{Model: "gpt", Candidate: state.Candidate{Upstream: "foundry", ModelID: "g", Pool: &state.Pool{Limit: 100}}}}},
		{Name: "bedrock", Type: "bedrock", Models: []UpstreamModel{{Model: "opus", Candidate: state.Candidate{Upstream: "bedrock", ModelID: "o"}}}},
	}
}

// memory is a Store of both mocks.
type memory struct {
	*mocks.Reader
	*mocks.Writer
}

type world struct {
	handler *Handler
	state   *fakeState
	stored  memory
}

func newBook() *budget.Ruled {
	return budget.NewRuled(budget.New([]config.Budget{
		{Name: "weekly", Window: config.Window{Type: config.WindowFixed, Every: "week", Start: "monday", Timezone: "UTC"}, Default: &config.Limit{Dollars: 100}},
		{Name: "session", Window: config.Window{Type: config.WindowSession, Duration: 5 * time.Hour}, Default: &config.Limit{Dollars: 10}},
		{Name: "free", Window: config.Window{Type: config.WindowFixed, Every: "day", Timezone: "UTC"}, Default: &config.Limit{Unlimited: true}},
	}, nil), nil)
}

func newWorld(options ...Option) *world {
	test := &world{state: newFakeState(), stored: memory{Reader: &mocks.Reader{People: []v1alpha1.User{{ID: "entra:user-1", Name: "Eva", Groups: []string{"user"}}}}, Writer: &mocks.Writer{}}}
	test.handler = New(test.stored, test.state, fakeCallers{}, newBook(), fakeCatalog{}, append([]Option{
		WithAdminGroups([]string{"admin"}), WithViewerGroups([]string{"viewer"}), WithShadowCandidates([]string{"candidate"}),
		WithClock(func() time.Time { return noon }),
	}, options...)...)

	return test
}

// send sends a request as a user and returns the status and the body.
func send(t *testing.T, handler http.Handler, user, method, target, body string, change func(http.Header)) (int, string) {
	t.Helper()

	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if user != "" {
		request.Header.Set("X-Test-User", user)
	}

	if change != nil {
		change(request.Header)
	}

	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)

	content, _ := io.ReadAll(recorder.Result().Body)

	return recorder.Code, string(content)
}

func decodeInto(t *testing.T, body string, into any) {
	t.Helper()

	if decodeErr := json.Unmarshal([]byte(body), into); decodeErr != nil {
		t.Fatalf("%v in %s", decodeErr, body)
	}
}
