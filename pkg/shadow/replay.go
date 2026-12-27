package shadow

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/provider" //nolint:depguard // It implements a provider that repeats an answer. It calls none.
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// maxCopy bounds a copy with its answer, both in base64.
const maxCopy = 256 << 20

// Build returns the whole handler of the inference API with another store
// and other providers.
type Build func(store state.Store, caller provider.Provider, clock func() time.Time) http.Handler

// Replay handles copies.
type Replay struct {
	verifier identity.Verifier
	senders  []string
	build    Build
	counters state.Counters
	logger   *otelzap.Logger
}

// ReplayOption configures a Replay.
type ReplayOption func(*Replay)

// WithReplayLogger logs comparisons that are lost.
func WithReplayLogger(logger *otelzap.Logger) ReplayOption {
	return func(replay *Replay) { replay.logger = logger }
}

// NewReplay returns the handler for copies. Senders are the user IDs whose
// copies count. A copy brings its own budget state, so nobody else may send
// one.
func NewReplay(verifier identity.Verifier, senders []string, build Build, counters state.Counters, options ...ReplayOption) *Replay {
	replay := &Replay{verifier: verifier, senders: senders, build: build, counters: counters, logger: otelzap.New(zap.NewNop())}
	for _, option := range options {
		option(replay)
	}

	return replay
}

// ServeHTTP implements http.Handler.
func (replay *Replay) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	token, _ := strings.CutPrefix(request.Header.Get("Authorization"), "Bearer ")

	sender, verifyErr := replay.verifier.Verify(request.Context(), token)
	if verifyErr != nil || !slices.Contains(replay.senders, sender.ID) {
		http.Error(writer, "only the live gateway sends copies", http.StatusForbidden)

		return
	}

	copied := &Copy{}
	if decodeErr := json.NewDecoder(http.MaxBytesReader(writer, request.Body, maxCopy)).Decode(copied); decodeErr != nil {
		http.Error(writer, "the copy can't be read", http.StatusBadRequest)

		return
	}

	differences := replay.compare(request.Context(), copied)
	fields := map[string]int64{fieldCompared: 1}

	if len(differences) == 0 {
		fields[fieldIdentical] = 1
	}

	for _, difference := range differences {
		fields[difference.field()] = 1
	}

	if countErr := replay.counters.Count(request.Context(), Counter(copied.Run), fields, copied.RequestID, KeepNumbers); countErr != nil {
		replay.logger.Ctx(request.Context()).Warn("a comparison is lost", zap.Error(countErr))
		http.Error(writer, "the result can't be stored", http.StatusServiceUnavailable)

		return
	}

	writer.WriteHeader(http.StatusNoContent)
}

// compare handles the copy like a live request.
func (replay *Replay) compare(ctx context.Context, copied *Copy) []Difference {
	store, caller := &fixedStore{copied: copied}, &fixedProvider{copied: copied}

	request := httptest.NewRequestWithContext(ctx, http.MethodPost, copied.Path, bytes.NewReader(copied.Body))
	request.Header = copied.Header.Clone()

	recorder := httptest.NewRecorder()
	replay.build(store, caller, func() time.Time { return copied.ReceivedAt }).ServeHTTP(recorder, request)

	return differences(copied, store, caller, recorder.Code, recorder.Body.Bytes())
}

// fixedStore answers what the live state answered. It has nothing it could
// write to.
type fixedStore struct {
	copied  *Copy
	start   *state.Start
	missing bool
	settled *state.Event
}

var _ state.Store = (*fixedStore)(nil)

// Start implements state.Store. It picks the live upstream.
func (store *fixedStore) Start(_ context.Context, start state.Start) (state.Started, humane.Error) {
	store.start = &start

	started := store.copied.Started
	started.Candidate = slices.IndexFunc(start.Candidates, func(candidate state.Candidate) bool { return candidate.Upstream == store.copied.Event.Upstream })

	if started.Candidate < 0 {
		store.missing = true

		return state.Started{Verdict: state.VerdictNone}, nil
	}

	return started, nil
}

// TakeBack implements state.Store.
func (*fixedStore) TakeBack(context.Context, state.Start) humane.Error { return nil }

// Next implements state.Store. There is no recorded answer from elsewhere.
func (*fixedStore) Next(context.Context, state.Start, []string) (state.Started, humane.Error) {
	return state.Started{Verdict: state.VerdictNone}, nil
}

// Fail implements state.Store.
func (*fixedStore) Fail(context.Context, state.Failure) humane.Error { return nil }

// Settle implements state.Store. It keeps the event for the comparison.
func (store *fixedStore) Settle(_ context.Context, settlement state.Settlement) humane.Error {
	store.settled = &settlement.Event

	return nil
}

// SessionModel implements state.Store. The live gateway already chose.
func (store *fixedStore) SessionModel(_ context.Context, _, _, proposed string) (string, humane.Error) {
	if store.copied.Event.Model != "" {
		return store.copied.Event.Model, nil
	}

	return proposed, nil
}

// fixedProvider repeats the recorded answer. It has no connection.
type fixedProvider struct {
	copied  *Copy
	called  bool
	differs bool
}

var _ provider.Provider = (*fixedProvider)(nil)

// Call implements provider.Provider.
func (caller *fixedProvider) Call(_ context.Context, call provider.Call) (*provider.Response, humane.Error) {
	caller.called = true
	caller.differs = hash(call.Body) != caller.copied.Sent

	return &provider.Response{
		Status: caller.copied.Status, Header: http.Header{"Content-Type": {caller.copied.ContentType}},
		Body: io.NopCloser(bytes.NewReader(caller.copied.Response)),
	}, nil
}
