package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	// directShare: one request in so many goes straight to the mock, during the
	// same load, for comparison.
	directShare = 5

	// chunkPause is the pause between the pieces of a stream.
	chunkPause = 100 * time.Millisecond

	// setupTimeout bounds each call to the mock's controls.
	setupTimeout = 10 * time.Second

	// grace is how much longer than planned a stream may take.
	grace = 30 * time.Second

	model = "claude-sonnet-5-5"
)

// side collects the measurements of one way to the mock.
type side struct {
	firstEvents []time.Duration
	failures    []string

	// reused counts the requests that went over a connection an earlier
	// one had opened. The others needed a new one.
	reused int
}

func (measured *side) sent() int {
	return len(measured.firstEvents) + len(measured.failures)
}

// percentile needs at least one measurement.
func (measured *side) percentile(percent int) time.Duration {
	sorted := slices.Sorted(slices.Values(measured.firstEvents))

	return sorted[(len(sorted)-1)*percent/100]
}

// result is what a run measured.
type result struct {
	gateway, direct side
	mostOpen        int
}

// reasons lists each kind of failure once, with its count.
func (measured *result) reasons() []string {
	counts := map[string]int{}
	for _, failure := range slices.Concat(measured.gateway.failures, measured.direct.failures) {
		counts[failure]++
	}

	lines := make([]string, 0, len(counts))
	for failure, count := range counts {
		lines = append(lines, fmt.Sprintf("%6d  %s", count, failure))
	}

	slices.Sort(lines)

	return lines
}

// runner sends the load.
type runner struct {
	settings settings
	client   *http.Client
	body     []byte
	tokens   []string

	mutex  sync.Mutex
	open   int
	result result
}

func newRunner(chosen settings) *runner {
	transport := &http.Transport{
		MaxIdleConnsPerHost: 10_000, // keep every connection, or the test measures handshakes
		DisableCompression:  true,
	}

	return &runner{
		settings: chosen,
		client:   &http.Client{Transport: transport, Timeout: chosen.stream + grace},
		body:     conversation(chosen.bodyKiB * 1024),
	}
}

// prepare sets the length of the mock's streams and gets a token per user.
func (runner *runner) prepare(ctx context.Context) humane.Error {
	chunks := int(runner.settings.stream / chunkPause)

	behavior, encodeErr := json.Marshal(map[string]int{"chunks": chunks, "chunkDelayMillis": int(chunkPause.Milliseconds())})
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The mock's settings can't be written.", "Report this as a bug.")
	}

	if _, behaviorErr := runner.call(ctx, http.MethodPut, "/control/behavior", behavior); behaviorErr != nil {
		return behaviorErr
	}

	runner.tokens = make([]string, 0, runner.settings.users)
	for user := range runner.settings.users {
		query := url.Values{"user": {fmt.Sprintf("load-%d", user)}, "groups": {"engineering"}}

		token, tokenErr := runner.call(ctx, http.MethodGet, "/token?"+query.Encode(), nil)
		if tokenErr != nil {
			return tokenErr
		}

		runner.tokens = append(runner.tokens, strings.TrimSpace(token))
	}

	return nil
}

// resetMock gives the mock its normal behavior back. Nobody waits for the
// answer, and `mise run dev:down` does the same.
func (runner *runner) resetMock(ctx context.Context) {
	_, _ = runner.call(ctx, http.MethodPost, "/control/reset", nil)
}

func (runner *runner) call(ctx context.Context, method, path string, body []byte) (string, humane.Error) {
	ctx, cancel := context.WithTimeout(ctx, setupTimeout)
	defer cancel()

	request, requestErr := http.NewRequestWithContext(ctx, method, runner.settings.mock+path, bytes.NewReader(body))
	if requestErr != nil {
		return "", humane.Wrap(requestErr, "The address of the mock isn't valid.", "Use -mock http://host:port.")
	}

	response, sendErr := runner.client.Do(request)
	if sendErr != nil {
		return "", humane.Wrap(sendErr, "The mock provider doesn't answer.", "Start the stack with `mise run dev:up`.")
	}

	defer func() { _ = response.Body.Close() }()

	content, readErr := io.ReadAll(response.Body)
	if readErr != nil || response.StatusCode != http.StatusOK {
		return "", humane.New(fmt.Sprintf("The mock provider answered %s with status %d.", path, response.StatusCode),
			"Check that -mock is the address of aigw-mock.")
	}

	return string(content), nil
}

// run starts requests at a steady rate, whether or not the earlier ones are
// done, and waits for the last stream to end.
func (runner *runner) run(ctx context.Context) *result {
	ticker := time.NewTicker(time.Second / time.Duration(runner.settings.rate))
	defer ticker.Stop()

	starting, cancel := context.WithTimeout(ctx, runner.settings.length)
	defer cancel()

	var streams sync.WaitGroup

	for number := 0; ; number++ {
		select {
		case <-starting.Done():
			streams.Wait()

			return &runner.result
		case <-ticker.C:
		}

		streams.Go(func() { runner.send(ctx, runner.settings.gateway, number, &runner.result.gateway) })

		if number%directShare == 0 {
			streams.Go(func() { runner.send(ctx, runner.settings.mock, number, &runner.result.direct) })
		}
	}
}

// send makes one request and records how it went.
func (runner *runner) send(ctx context.Context, address string, number int, into *side) {
	runner.mutex.Lock()
	runner.open++
	runner.result.mostOpen = max(runner.result.mostOpen, runner.open)
	runner.mutex.Unlock()

	reused := false
	firstEvent, streamErr := stream(ctx, runner.client, address, runner.tokens[number%len(runner.tokens)], runner.body, number, &reused)

	runner.mutex.Lock()
	defer runner.mutex.Unlock()

	runner.open--

	if reused {
		into.reused++
	}

	if streamErr != nil {
		into.failures = append(into.failures, streamErr.Error())

		return
	}

	into.firstEvents = append(into.firstEvents, firstEvent)
}

// conversation returns a request of about the given size, like an agent's later
// turns: many messages, most of them short. It stops before the last message,
// which stream adds, because that one differs in every request.
func conversation(size int) []byte {
	const turn = `{"role":"user","content":"Read pkg/example/file.go and explain what the function does with its second argument."},` +
		`{"role":"assistant","content":"It compares the argument with the limit and returns early when the limit is reached. The caller handles that case."},`

	start := `{"model":"` + model + `","max_tokens":1000,"stream":true,"messages":[`

	return []byte(start + strings.Repeat(turn, max(1, (size-len(start))/len(turn))))
}
