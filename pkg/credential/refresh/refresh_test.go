package refresh_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential/refresh"
)

// issuer hands out numbered tokens that live for an hour.
type issuer struct {
	calls   atomic.Int64
	now     atomic.Int64
	failing atomic.Bool
	gate    chan struct{}
}

func (issuer *issuer) clock() time.Time { return time.Unix(issuer.now.Load(), 0) }

func (issuer *issuer) advance(by time.Duration) { issuer.now.Add(int64(by / time.Second)) }

func (issuer *issuer) fetch(_ context.Context, key refresh.Key) (refresh.Token, humane.Error) {
	count := issuer.calls.Add(1)

	if issuer.gate != nil {
		<-issuer.gate
	}

	if issuer.failing.Load() {
		return refresh.Token{}, humane.New("The issuer is down.", "Wait.")
	}

	return refresh.Token{Value: fmt.Sprintf("%s-%d", key.Scope, count), Expires: issuer.clock().Add(time.Hour)}, nil
}

func mustToken(t *testing.T, source *refresh.Source) string {
	t.Helper()

	token, tokenErr := source.Token(t.Context())
	if tokenErr != nil {
		t.Fatal(tokenErr.Display())
	}

	return token
}

func waitFor(t *testing.T, what string, done func() bool) {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if done() {
			return
		}
	}

	t.Fatalf("timed out: %s", what)
}

func TestManyCallersCauseOneRefresh(t *testing.T) {
	t.Parallel()

	fake := &issuer{gate: make(chan struct{})}
	source := refresh.New(fake.fetch, refresh.WithClock(fake.clock)).Source(refresh.Key{Scope: "a"})

	var callers sync.WaitGroup
	for range 100 {
		callers.Go(func() {
			if token, tokenErr := source.Token(t.Context()); tokenErr != nil || token != "a-1" {
				t.Errorf("token %q, error %v", token, tokenErr)
			}
		})
	}

	close(fake.gate)
	callers.Wait()

	if calls := fake.calls.Load(); calls != 1 {
		t.Errorf("%d refreshes, want 1", calls)
	}
}

func TestRefreshInTheBackground(t *testing.T) {
	t.Parallel()

	fake := &issuer{}
	source := refresh.New(fake.fetch, refresh.WithClock(fake.clock)).Source(refresh.Key{Scope: "a"})

	mustToken(t, source)
	fake.advance(54 * time.Minute)

	if token := mustToken(t, source); token != "a-1" || fake.calls.Load() != 1 {
		t.Errorf("renewed too early: %q after %d calls", token, fake.calls.Load())
	}

	fake.advance(2 * time.Minute)

	if token := mustToken(t, source); token != "a-1" {
		t.Errorf("the caller waited for %q", token)
	}

	waitFor(t, "the new token", func() bool { return mustToken(t, source) == "a-2" })
}

// While the issuer is down, the old token serves until it ends.
func TestFailedRefresh(t *testing.T) {
	t.Parallel()

	fake := &issuer{}
	source := refresh.New(fake.fetch, refresh.WithClock(fake.clock)).Source(refresh.Key{Scope: "a"})

	mustToken(t, source)
	fake.failing.Store(true)
	fake.advance(56 * time.Minute)

	if token := mustToken(t, source); token != "a-1" {
		t.Errorf("token = %q", token)
	}

	waitFor(t, "the failed refresh", func() bool { return fake.calls.Load() == 2 })
	fake.advance(5 * time.Minute)

	if _, tokenErr := source.Token(t.Context()); tokenErr == nil {
		t.Error("an expired token was returned")
	}
}

func TestInvalidate(t *testing.T) {
	t.Parallel()

	fake := &issuer{}
	source := refresh.New(fake.fetch, refresh.WithClock(fake.clock)).Source(refresh.Key{Scope: "a"})

	first := mustToken(t, source)
	source.Invalidate(first)

	second := mustToken(t, source)
	if second != "a-2" {
		t.Fatalf("token = %q after a rejected one", second)
	}

	// Another request was rejected with the old token, but the new one is
	// already there.
	source.Invalidate(first)

	if third := mustToken(t, source); third != second {
		t.Errorf("a late rejection dropped the new token, got %q", third)
	}
}

// LiteLLM mixed up tokens for GPT and Claude because its key had no scope.
func TestKeysAreSeparate(t *testing.T) {
	t.Parallel()

	base := refresh.Key{Identity: "i", Tenant: "t", Audience: "a", Scope: "s"}
	keys := []refresh.Key{base, base, base, base, base}
	keys[1].Identity, keys[2].Tenant, keys[3].Audience, keys[4].Scope = "x", "x", "x", "x"

	fake := &issuer{}
	cache := refresh.New(fake.fetch, refresh.WithClock(fake.clock))

	for _, key := range keys {
		mustToken(t, cache.Source(key))
		mustToken(t, cache.Source(key))
	}

	if calls := fake.calls.Load(); calls != int64(len(keys)) {
		t.Errorf("%d tokens for %d keys", calls, len(keys))
	}
}

// A caller that gives up doesn't stop the refresh others wait for.
func TestCanceledCaller(t *testing.T) {
	t.Parallel()

	fake := &issuer{gate: make(chan struct{})}
	source := refresh.New(fake.fetch, refresh.WithClock(fake.clock)).Source(refresh.Key{Scope: "a"})

	canceled, cancel := context.WithCancel(t.Context())
	cancel()

	if _, tokenErr := source.Token(canceled); !errors.Is(tokenErr, context.Canceled) {
		t.Errorf("error = %v", tokenErr)
	}

	close(fake.gate)

	if token := mustToken(t, source); token != "a-1" {
		t.Errorf("token = %q", token)
	}
}
