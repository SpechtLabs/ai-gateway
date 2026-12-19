package shadow

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/credential"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/execute"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

const (
	// maxWaiting and maxBytes bound the copies that are held at once.
	maxWaiting = 64
	maxBytes   = 128 << 20

	// maxResponse is the largest answer that is copied.
	maxResponse = 16 << 20

	// senders is how many copies travel at the same time.
	senders = 4

	sendTimeout = 30 * time.Second
)

// Candidate is a place to send copies to.
type Candidate struct {
	// URL is its address.
	URL string

	// Login proves that a copy comes from this gateway.
	Login credential.Login
}

// Mirror sends copies. Live requests never wait for it: when the candidate
// is slow, copies are dropped and counted.
type Mirror struct {
	candidates map[string]Candidate
	counters   state.Counters
	client     *http.Client
	queue      chan *Copy
	held       atomic.Int64
	run        atomic.Pointer[v1alpha1.ShadowRun]
	logger     *otelzap.Logger
	clock      func() time.Time
	random     func() float64
}

var _ execute.Mirror = (*Mirror)(nil)

// Option configures a Mirror.
type Option func(*Mirror)

// WithClock injects the clock.
func WithClock(clock func() time.Time) Option {
	return func(mirror *Mirror) { mirror.clock = clock }
}

// WithRandom injects the numbers from 0 to 1 that pick requests.
func WithRandom(random func() float64) Option {
	return func(mirror *Mirror) { mirror.random = random }
}

// NewMirror returns a mirror for the candidates by tag. Nobody can name an
// address outside of this list.
func NewMirror(candidates map[string]Candidate, counters state.Counters, logger *otelzap.Logger, options ...Option) *Mirror {
	mirror := &Mirror{
		candidates: candidates, counters: counters, client: &http.Client{Timeout: sendTimeout}, queue: make(chan *Copy, maxWaiting),
		logger: logger, clock: time.Now, random: rand.Float64,
	}

	for _, option := range options {
		option(mirror)
	}

	return mirror
}

// Use takes in the published run. Nil ends it.
func (mirror *Mirror) Use(run *v1alpha1.ShadowRun) {
	mirror.run.Store(run)
}

// Run sends copies until ctx ends.
func (mirror *Mirror) Run(ctx context.Context) {
	var running sync.WaitGroup

	for range senders {
		running.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case waiting := <-mirror.queue:
					mirror.deliver(ctx, waiting)
				}
			}
		})
	}

	running.Wait()
}

// Begin implements execute.Mirror.
func (mirror *Mirror) Begin(job *execute.Job, start state.Start, started state.Started) execute.Recording {
	run := mirror.run.Load()
	if run == nil || run.Tag == TagPolicies || !mirror.clock().Before(run.EndsAt) || mirror.random()*100 >= run.SamplePercent {
		return nil
	}

	size := int64(len(job.Request.Body.Source()))
	if mirror.held.Add(size) > maxBytes {
		mirror.held.Add(-size)
		mirror.count(run.ID, fieldDropped, "")

		return nil
	}

	copied := &Copy{
		Run: run.ID, RequestID: job.RequestID, ReceivedAt: job.ReceivedAt, Path: job.Path, Header: job.Header.Clone(), Body: job.Request.Body.Source(),
		Budgets: map[string]int64{}, Started: started,
	}
	for _, budget := range start.Budgets {
		copied.Budgets[budget.Name] = int64(budget.Limit)
	}

	return &recording{mirror: mirror, copied: copied, held: size}
}

// recording collects one answer.
type recording struct {
	mirror *Mirror
	copied *Copy
	held   int64
	calls  int
	broken bool
}

// Sent implements execute.Recording.
func (recording *recording) Sent(body []byte) {
	recording.calls++
	recording.copied.Sent = hash(body)
}

// Response implements execute.Recording.
func (recording *recording) Response(status int, contentType string) {
	recording.copied.Status, recording.copied.ContentType = status, contentType
}

// Write implements execute.Recording.
func (recording *recording) Write(chunk []byte) {
	if recording.broken || len(recording.copied.Response)+len(chunk) > maxResponse {
		recording.broken = true

		return
	}

	recording.copied.Response = append(recording.copied.Response, chunk...)
}

// End implements execute.Recording. Only requests with a single call and a
// complete answer can be repeated without a provider.
func (recording *recording) End(event state.Event) {
	mirror := recording.mirror

	repeatable := recording.calls <= 1 && event.Searches == 0 && event.Kind == state.KindFinal && !recording.broken
	if !repeatable {
		mirror.held.Add(-recording.held)

		return
	}

	recording.copied.Event = event
	mirror.held.Add(int64(len(recording.copied.Response)))

	select {
	case mirror.queue <- recording.copied:
	default:
		mirror.release(recording.copied)
		mirror.count(recording.copied.Run, fieldDropped, recording.copied.RequestID)
	}
}

func (mirror *Mirror) release(copied *Copy) {
	mirror.held.Add(-int64(len(copied.Body) + len(copied.Response)))
}

func (mirror *Mirror) deliver(ctx context.Context, copied *Copy) {
	defer mirror.release(copied)

	run := mirror.run.Load()
	if run == nil || run.ID != copied.Run {
		return
	}

	if sendErr := mirror.send(ctx, run.Tag, copied); sendErr != nil {
		mirror.logger.Ctx(ctx).Warn("a copy did not reach the candidate", zap.String("request_id", copied.RequestID), zap.Error(sendErr))
		mirror.count(copied.Run, fieldFailed, copied.RequestID)
	}
}

func (mirror *Mirror) send(ctx context.Context, tag string, copied *Copy) humane.Error {
	candidate, known := mirror.candidates[tag]
	if !known {
		return humane.New(fmt.Sprintf("There is no candidate %q.", tag), "Add it to `shadow.candidates`.")
	}

	content, encodeErr := json.Marshal(copied)
	if encodeErr != nil {
		return humane.Wrap(encodeErr, "The copy can't be encoded.", "Report this as a bug.")
	}

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(candidate.URL, "/")+Path, bytes.NewReader(content))
	if requestErr != nil {
		return humane.Wrap(requestErr, "The candidate's address is not valid.", "Correct `shadow.candidates`.")
	}

	request.Header.Set("Content-Type", "application/json")

	if loginErr := candidate.Login.Apply(ctx, request, content); loginErr != nil {
		return humane.Wrap(loginErr, "The gateway can't log in to the candidate.", "Check `shadow.credential`.")
	}

	// Cloud Run checks this header and passes the other one on.
	// https://cloud.google.com/run/docs/authenticating/service-to-service
	request.Header.Set("X-Serverless-Authorization", request.Header.Get("Authorization"))

	response, sendErr := mirror.client.Do(request)
	if sendErr != nil {
		return humane.Wrap(sendErr, "The candidate doesn't answer.", "Check that it runs.")
	}

	defer func() { _ = response.Body.Close() }()

	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxResponse))

	if response.StatusCode != http.StatusNoContent {
		return humane.New(fmt.Sprintf("The candidate refused the copy with the status %d.", response.StatusCode), "Check its log and `shadow.senders`.")
	}

	return nil
}

// ComparesPolicies reports whether a run for policies goes on right now.
func (mirror *Mirror) ComparesPolicies() bool {
	run := mirror.run.Load()

	return run != nil && run.Tag == TagPolicies && mirror.clock().Before(run.EndsAt)
}

// ReportPolicies records how a candidate for the policies decided about a
// live request. The summary is empty if both agree.
func (mirror *Mirror) ReportPolicies(requestID, summary string) {
	run := mirror.run.Load()
	if run == nil || run.Tag != TagPolicies || !mirror.clock().Before(run.EndsAt) {
		return
	}

	if summary == "" {
		mirror.countAll(run.ID, map[string]int64{fieldCompared: 1, fieldIdentical: 1}, "")

		return
	}

	mirror.countAll(run.ID, map[string]int64{fieldCompared: 1, Difference{Type: "policy", Summary: summary}.field(): 1}, requestID)
}

func (mirror *Mirror) count(run, field, example string) {
	mirror.countAll(run, map[string]int64{field: 1}, example)
}

func (mirror *Mirror) countAll(run string, fields map[string]int64, example string) {
	// The request that led here must not wait.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()

		if countErr := mirror.counters.Count(ctx, Counter(run), fields, example, KeepNumbers); countErr != nil {
			mirror.logger.Ctx(ctx).Warn("a shadow number is lost", zap.Error(countErr))
		}
	}()
}

func hash(body []byte) string {
	sum := sha256.Sum256(body)

	return hex.EncodeToString(sum[:])
}
