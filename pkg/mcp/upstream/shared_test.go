package upstream_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/dial"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/rpc"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/upstream"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// replicas are two clients for one server of the revisions with a
// handshake, as two replicas of the gateway have them.
type replicas struct {
	fake         *mock.Server
	shared       *statemocks.Shared
	first, other *upstream.Client
	now          time.Time
	lock         sync.Mutex
}

func (built *replicas) clock() time.Time {
	built.lock.Lock()
	defer built.lock.Unlock()

	return built.now
}

func (built *replicas) pass(step time.Duration) {
	built.lock.Lock()
	defer built.lock.Unlock()

	built.now = built.now.Add(step)
}

func newReplicas(t *testing.T, shared bool) *replicas {
	t.Helper()

	built := &replicas{fake: mock.NewLegacy(), shared: &statemocks.Shared{}, now: time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)}
	server := httptest.NewServer(built.fake)
	t.Cleanup(server.Close)

	options := []upstream.Option{upstream.WithClock(built.clock)}
	if shared {
		options = append(options, upstream.WithSharedSessions(built.shared))
	}

	doer := dial.NewClient(dial.WithPrivate(true))
	built.first = upstream.New("wiki", server.URL, doer, options...)
	built.other = upstream.New("wiki", server.URL, doer, options...)

	return built
}

// sessions returns the sessions the server saw calls in, and how many
// handshakes it got.
func (built *replicas) sessions() ([]string, int) {
	var (
		seen       []string
		handshakes int
	)

	for _, got := range built.fake.Received() {
		switch got.Method {
		case rpc.MethodInitialize:
			handshakes++
		case rpc.MethodToolsCall:
			seen = append(seen, got.Session)
		}
	}

	return seen, handshakes
}

func echo(t *testing.T, client *upstream.Client, owner string) {
	t.Helper()

	answer, sendErr := client.Send(t.Context(), call(owner, 1, "echo", `{"text":"hello"}`))
	if sendErr != nil {
		t.Fatalf("Send() = %s", sendErr.Display())
	}

	defer func() { _ = answer.Body.Close() }()

	if answer.StatusCode != http.StatusOK {
		t.Fatalf("status %d", answer.StatusCode)
	}
}

func same(sessions []string) bool {
	for _, session := range sessions {
		if session == "" || session != sessions[0] {
			return false
		}
	}

	return true
}

func TestReplicasShareTheSessionOfAClient(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, true)

	echo(t, built.first, "eva")
	echo(t, built.other, "eva")
	echo(t, built.first, "eva")

	if seen, handshakes := built.sessions(); !same(seen) || handshakes != 1 {
		t.Errorf("the server saw the sessions %v after %d handshakes, want one session and one handshake", seen, handshakes)
	}

	// Somebody else has a session of their own.
	echo(t, built.other, "ben")

	if seen, handshakes := built.sessions(); same(seen) || handshakes != 2 {
		t.Errorf("another person got the sessions %v after %d handshakes", seen, handshakes)
	}

	// The copy names no person.
	if values, _ := built.shared.Len(); values != 2 {
		t.Errorf("%d sessions are shared, want 2", values)
	}
}

// Without the shared store every replica has its own, as before.
func TestReplicasWithoutASharedStore(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, false)

	echo(t, built.first, "eva")
	echo(t, built.other, "eva")

	if seen, handshakes := built.sessions(); same(seen) || handshakes != 2 {
		t.Errorf("the server saw %v after %d handshakes, want two sessions", seen, handshakes)
	}
}

// A server that restarts forgets its sessions. The replica that notices
// opens a new one, and the other follows without a handshake of its own.
func TestReplicasFollowANewSession(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, true)

	echo(t, built.first, "eva")
	echo(t, built.other, "eva")

	built.fake.Forget()

	echo(t, built.first, "eva")
	echo(t, built.other, "eva")
	echo(t, built.first, "eva")

	seen, handshakes := built.sessions()

	// The server also saw the two calls it refused, in the old session.
	last := seen[len(seen)-1]
	if handshakes != 2 || last == seen[0] || seen[len(seen)-2] != last || len(slices.Compact(slices.Sorted(slices.Values(seen)))) != 2 {
		t.Errorf("the server saw %v after %d handshakes, want one new session for both replicas", seen, handshakes)
	}
}

// Two replicas that open a session at the same moment end up with one.
func TestReplicasThatOpenAtOnce(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, true)

	var group sync.WaitGroup

	for _, client := range []*upstream.Client{built.first, built.other, built.first, built.other} {
		group.Go(func() { echo(t, client, "eva") })
	}

	group.Wait()

	// From here on both use the one that was first.
	before := len(built.fake.Received())

	echo(t, built.first, "eva")
	echo(t, built.other, "eva")

	after := built.fake.Received()[before:]
	if len(after) != 2 || after[0].Session == "" || after[0].Session != after[1].Session {
		t.Errorf("after opening at once the replicas use different sessions")
	}
}

// A session in use stays shared, and the store is not asked on every call.
func TestASharedSessionIsKeptWhileItIsUsed(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, true)

	for range 10 {
		echo(t, built.first, "eva")
	}

	if _, extended := built.shared.Len(); extended != 0 {
		t.Errorf("the copy was kept for longer %d times within a moment", extended)
	}

	built.pass(20 * time.Minute)
	echo(t, built.first, "eva")
	echo(t, built.first, "eva")

	if _, extended := built.shared.Len(); extended != 1 {
		t.Errorf("the copy was kept for longer %d times after 20 minutes, want once", extended)
	}
}

// A store that fails costs the sharing, and no call.
func TestASharedStoreThatFails(t *testing.T) {
	t.Parallel()

	built := newReplicas(t, true)
	built.shared.Failure = humane.New("Redis is away.", "Wait.")

	echo(t, built.first, "eva")
	echo(t, built.other, "eva")
	echo(t, built.first, "eva")

	if seen, handshakes := built.sessions(); len(seen) != 3 || handshakes != 2 || strings.Contains(strings.Join(seen, ""), " ") {
		t.Errorf("the server saw %v after %d handshakes, want every call answered from a session per replica", seen, handshakes)
	}
}
