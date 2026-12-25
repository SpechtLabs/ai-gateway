package lifecycle_test

import (
	"context"
	"io"
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/spechtlabs/ai-gateway/pkg/lifecycle"
)

func newLogger() *otelzap.Logger { return otelzap.New(zap.NewNop()) }

// An open stream ends normally while the server drains, and the load
// balancer sees early that it should look elsewhere.
func TestDrain(t *testing.T) {
	t.Parallel()

	// A free port. Nothing else asks for it in the moment between.
	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	address := listener.Addr().String()
	_ = listener.Close()

	entered, release := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /slow", func(writer http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-release

		_, _ = writer.Write([]byte("done"))
	})

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	finished := make(chan humane.Error, 1)
	server := lifecycle.NewServer(address, mux, newLogger(), lifecycle.WithDrainDelay(300*time.Millisecond), lifecycle.WithDrainTimeout(5*time.Second))

	go func() { finished <- server.Run(ctx) }()

	awaitStatus(t, "http://"+address+"/readyz", http.StatusOK)

	slow := make(chan string, 1)

	go func() {
		_, body := get(t, "http://"+address+"/slow")
		slow <- body
	}()

	<-entered
	stop()
	awaitStatus(t, "http://"+address+"/readyz", http.StatusServiceUnavailable)

	if status, _ := get(t, "http://"+address+"/healthz"); status != http.StatusOK {
		t.Errorf("a draining server is still alive, but /healthz = %d", status)
	}

	close(release)

	if body := <-slow; body != "done" {
		t.Errorf("the open request got %q", body)
	}

	if runErr := <-finished; runErr != nil {
		t.Errorf("Run() = %v", runErr)
	}
}

func get(t *testing.T, address string) (int, string) {
	t.Helper()

	request, requestErr := http.NewRequestWithContext(context.WithoutCancel(t.Context()), http.MethodGet, address, http.NoBody)
	if requestErr != nil {
		t.Error(requestErr)

		return 0, ""
	}

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		return 0, ""
	}

	defer func() { _ = response.Body.Close() }()

	body, _ := io.ReadAll(response.Body)

	return response.StatusCode, string(body)
}

func awaitStatus(t *testing.T, address string, want int) {
	t.Helper()

	last := 0

	for range 500 {
		if last, _ = get(t, address); last == want {
			return
		}

		time.Sleep(10 * time.Millisecond)
	}

	t.Fatalf("%s = %d, want %d", address, last, want)
}

// A request that is mostly headers is refused before anything reads it. Go
// takes 1 MB unless told otherwise.
func TestHeadersAreBounded(t *testing.T) {
	t.Parallel()

	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	address := listener.Addr().String()
	_ = listener.Close()

	ctx, stop := context.WithCancel(t.Context())
	finished := make(chan humane.Error, 1)

	mux := http.NewServeMux()
	mux.HandleFunc("GET /", func(http.ResponseWriter, *http.Request) {})

	server := lifecycle.NewServer(address, mux, newLogger(), lifecycle.WithDrainDelay(0), lifecycle.WithDrainTimeout(time.Second))
	go func() { finished <- server.Run(ctx) }()

	awaitStatus(t, "http://"+address+"/readyz", http.StatusOK)

	for size, want := range map[int]int{32 << 10: http.StatusOK, 80 << 10: http.StatusRequestHeaderFieldsTooLarge} {
		if status, _ := get(t, "http://"+address+"/?return="+strings.Repeat("a", size)); status != want {
			t.Errorf("a request line of %d kB = %d, want %d", size>>10, status, want)
		}
	}

	stop()

	if runErr := <-finished; runErr != nil {
		t.Errorf("Run() = %v", runErr)
	}
}

func TestNotReady(t *testing.T) {
	t.Parallel()

	var ready atomic.Bool

	mux := http.NewServeMux()
	lifecycle.NewServer("", mux, newLogger(), lifecycle.WithReadiness(ready.Load), lifecycle.WithProbePaths("/health/liveliness", "/health/readiness"))

	ask := func(path string) int {
		recorder := &statusWriter{}
		request, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, path, http.NoBody)
		mux.ServeHTTP(recorder, request)

		return recorder.status
	}

	for _, want := range []int{http.StatusServiceUnavailable, http.StatusOK} {
		ready.Store(want == http.StatusOK)

		// The paths of another server's probes get the same answers.
		for _, path := range []string{"/readyz", "/health/readiness"} {
			if got := ask(path); got != want {
				t.Errorf("%s = %d, want %d", path, got, want)
			}
		}

		for _, path := range []string{"/healthz", "/health/liveliness"} {
			if got := ask(path); got != http.StatusOK {
				t.Errorf("%s = %d, want 200 whether ready or not", path, got)
			}
		}
	}
}

type statusWriter struct {
	status int
}

func (*statusWriter) Header() http.Header               { return http.Header{} }
func (*statusWriter) Write(part []byte) (int, error)    { return len(part), nil }
func (writer *statusWriter) WriteHeader(statusCode int) { writer.status = statusCode }

// A job that fails runs again, and the loop ends with its context.
func TestLoop(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 35*time.Second)
		defer stop()

		runs := 0

		lifecycle.Loop(ctx, "test", 10*time.Second, newLogger(), func(context.Context) humane.Error {
			runs++

			return humane.New("It failed.", "Try again.")
		})

		if runs != 4 {
			t.Errorf("the job ran %d times in 35 seconds, want 4", runs)
		}
	})
}

// A job that fails the same way every minute says so once, then rarely, and
// says when it works again. Another failure is new and is logged at once.
func TestLoopLogsARepeatedFailureOnce(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		ctx, stop := context.WithTimeout(t.Context(), 405*time.Second)
		defer stop()

		core, logs := observer.New(zap.InfoLevel)
		runs := 0

		lifecycle.Loop(ctx, "test", 10*time.Second, otelzap.New(zap.New(core)), func(context.Context) humane.Error {
			runs++

			switch {
			case runs <= 35:
				return humane.New("The role may not read this.", "Grant it.")
			case runs == 36:
				return nil
			case runs <= 38:
				return humane.New("The network is down.", "Wait.")
			default:
				return nil
			}
		})

		got := make([]string, 0, logs.Len())
		for _, entry := range logs.All() {
			got = append(got, entry.Message)
		}

		// Runs 1 and 31 of the first failure, the recovery, run 37 of the
		// second failure, and its recovery.
		want := []string{"job failed", "job failed", "job works again", "job failed", "job works again"}
		if strings.Join(got, ",") != strings.Join(want, ",") {
			t.Errorf("after %d runs the log has %q, want %q", runs, got, want)
		}
	})
}

func TestLease(t *testing.T) {
	t.Parallel()

	now := time.Unix(1_800_000_000, 0)

	var problem humane.Error

	lease := lifecycle.NewLease(func(context.Context) humane.Error { return problem }, lifecycle.WithLeaseClock(func() time.Time { return now }))
	if lease.Held() {
		t.Error("a lease is held before the first renewal")
	}

	// Redis isn't there when the replica starts. The replica isn't ready,
	// and asks again instead of giving up after one look.
	problem = humane.New("Redis is away.")
	if renewErr := lease.Renew(t.Context()); renewErr == nil || lease.Held() {
		t.Errorf("at a start without Redis: %v, held = %t", renewErr, lease.Held())
	}

	problem = nil

	if renewErr := lease.Renew(t.Context()); renewErr != nil || !lease.Held() {
		t.Errorf("after a renewal: %v, held = %t", renewErr, lease.Held())
	}

	problem, now = humane.New("Redis is away."), now.Add(lifecycle.LeaseDuration)
	if renewErr := lease.Renew(t.Context()); renewErr == nil || lease.Held() {
		t.Errorf("after a failed renewal: %v, held = %t", renewErr, lease.Held())
	}
}

// A stream that waits for news never ends by itself. The server tells
// whoever holds it when it stops taking requests, so that draining takes
// as long as the open requests need and not the whole timeout.
func TestAStreamIsToldThatTheServerStops(t *testing.T) {
	t.Parallel()

	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	address := listener.Addr().String()
	_ = listener.Close()

	entered, ending := make(chan struct{}), make(chan struct{})
	mux := http.NewServeMux()
	mux.HandleFunc("GET /stream", func(writer http.ResponseWriter, _ *http.Request) {
		close(entered)
		<-ending

		_, _ = writer.Write([]byte("ended on purpose"))
	})

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	finished := make(chan humane.Error, 1)
	server := lifecycle.NewServer(address, mux, newLogger(), lifecycle.WithDrainTimeout(30*time.Second), lifecycle.WithOnShutdown(func() { close(ending) }))

	go func() { finished <- server.Run(ctx) }()

	awaitStatus(t, "http://"+address+"/readyz", http.StatusOK)

	stream := make(chan string, 1)

	go func() {
		_, body := get(t, "http://"+address+"/stream")
		stream <- body
	}()

	<-entered

	started := time.Now()

	stop()

	if body := <-stream; body != "ended on purpose" {
		t.Errorf("the stream ended with %q", body)
	}

	if runErr := <-finished; runErr != nil {
		t.Errorf("Run() = %v", runErr)
	}

	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("draining took %s, as if nobody had told the stream", took)
	}
}

// A load balancer that reuses a connection in the moment a replica closes
// it loses the request. So a draining replica says with every answer that
// the connection ends there.
func TestADrainingServerEndsItsConnections(t *testing.T) {
	t.Parallel()

	listener, listenErr := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if listenErr != nil {
		t.Fatal(listenErr)
	}

	address := listener.Addr().String()
	_ = listener.Close()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /work", func(writer http.ResponseWriter, _ *http.Request) { _, _ = writer.Write([]byte("done")) })

	ctx, stop := context.WithCancel(t.Context())
	defer stop()

	finished := make(chan humane.Error, 1)
	server := lifecycle.NewServer(address, mux, newLogger(), lifecycle.WithDrainDelay(2*time.Second), lifecycle.WithDrainTimeout(30*time.Second))

	go func() { finished <- server.Run(ctx) }()

	awaitStatus(t, "http://"+address+"/readyz", http.StatusOK)

	closes := func() bool {
		t.Helper()

		request, requestErr := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+address+"/work", nil)
		if requestErr != nil {
			t.Fatal(requestErr)
		}

		response, sendErr := http.DefaultTransport.RoundTrip(request)
		if sendErr != nil {
			t.Fatal(sendErr)
		}

		defer func() { _ = response.Body.Close() }()

		if response.StatusCode != http.StatusOK {
			t.Fatalf("status %d, want 200: a draining server still works", response.StatusCode)
		}

		return response.Close
	}

	if closes() {
		t.Error("a serving replica closed the connection after its answer")
	}

	stop()
	awaitStatus(t, "http://"+address+"/readyz", http.StatusServiceUnavailable)

	if !closes() {
		t.Error("a draining replica left the connection open for the next request")
	}

	if runErr := <-finished; runErr != nil {
		t.Fatal(runErr)
	}
}
