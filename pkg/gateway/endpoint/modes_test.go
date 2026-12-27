package endpoint_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// These tests pin down ways other gateways were seen to fail. Each says
// what went wrong elsewhere.

// Elsewhere, retries went on after the client had given up, and the
// provider was paid for answers nobody read. Here a client that leaves
// ends the tries: no second call, no other upstream.
func TestNoRetryAfterTheClientLeft(t *testing.T) {
	t.Parallel()

	ctx, leave := context.WithCancel(t.Context())

	failing := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		leave()

		return &provider.Response{Status: 500, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	}

	fleet := newFleet(failing, respond(200, "application/json", answered), func(settings *config.Config) {
		settings.Failover.Retries = config.FailureCounts{ServerError: 3}
	})
	fleet.post(ctx, "/v1/messages", prompt("opus", ""))

	if calls, moved := len(fleet.a.Calls()), len(fleet.b.Calls()); calls != 1 || moved != 0 {
		t.Errorf("%d calls to the first upstream and %d to the second after the client left, want 1 and 0", calls, moved)
	}

	if settled := fleet.store.Settlements(); len(settled) != 1 || settled[0].Event.Status != 499 || settled[0].Event.Cost != 0 {
		t.Errorf("settled %+v, want one event with the status 499 and no cost", settled)
	}
}

// Elsewhere, a provider that asked for an hour of patience held requests
// for an hour, or took the deployment out for as long as it said. Here a
// pause that long isn't waited for: the request moves on at once, and how
// long a model stays out is the gateway's own setting.
func TestLongRetryAfterIsNotWaitedFor(t *testing.T) {
	t.Parallel()

	patient := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return &provider.Response{Status: 429, Header: http.Header{"Retry-After": {"3600"}}, Body: io.NopCloser(strings.NewReader(`{}`))}, nil
	}

	fleet := newFleet(patient, respond(200, "application/json", answered), func(settings *config.Config) {
		settings.Failover.Retries = config.FailureCounts{RateLimit: 3}
		settings.Failover.OpenAfter = config.FailureCounts{RateLimit: 1}
		settings.Failover.OpenFor = 30 * time.Second
	})

	began := time.Now()

	if got := fleet.post(t.Context(), "/v1/messages", prompt("opus", "")); got.Code != 200 {
		t.Fatalf("answer = %d %s", got.Code, got.Body)
	}

	if took := time.Since(began); took > time.Second {
		t.Errorf("the request took %s, so the gateway waited for the provider's hour", took)
	}

	failures := fleet.store.Failures()
	if len(fleet.a.Calls()) != 1 || len(failures) != 1 || failures[0].OpenFor != 30*time.Second || failures[0].Upstream != "a" || failures[0].ModelID != "a-opus" {
		t.Errorf("%d calls, failures %+v: want one call, and one failure of this model at this upstream that takes it out for the configured 30 s", len(fleet.a.Calls()), failures)
	}
}

// Elsewhere, a request without `Content-Type` skipped the check of the
// model. Here the body is read whatever the header says.
func TestModelIsCheckedWithoutContentType(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name        string
		contentType string
		model       string
		wantStatus  int
		wantCode    protocol.Code
	}{
		{name: "no content type, unknown model", model: "nothing", wantStatus: 404, wantCode: protocol.CodeUnknownModel},
		{name: "plain text, unknown model", contentType: "text/plain", model: "nothing", wantStatus: 404, wantCode: protocol.CodeUnknownModel},
		{name: "no content type, a model that isn't granted", model: "gpt", wantStatus: 403, wantCode: protocol.CodeModelNotAllowed},
		{name: "a form, a model that isn't granted", contentType: "application/x-www-form-urlencoded", model: "gpt", wantStatus: 403, wantCode: protocol.CodeModelNotAllowed},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newRuledFleet(respond(200, "application/json", responded), nil, func(settings *config.Config) {
				settings.ModelGroups = map[string][]string{"claude": {"opus"}}
			}, []string{"policy test.access: GatewayAccess@1\n\nwhen true {\n  models(reason: everyone, groups: [\"claude\"])\n}\n"})

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/v1/responses", strings.NewReader(ask(tc.model, "")))
			request.Header.Set("Authorization", "Bearer eva")

			if tc.contentType != "" {
				request.Header.Set("Content-Type", tc.contentType)
			}

			recorder := httptest.NewRecorder()
			fleet.handler.ServeHTTP(recorder, request)

			if recorder.Code != tc.wantStatus || recorder.Header().Get(protocol.ErrorHeader) != string(tc.wantCode) || len(fleet.a.Calls()) != 0 {
				t.Errorf("answer = %d %s with %d calls, want %d %s and no call", recorder.Code, recorder.Header().Get(protocol.ErrorHeader), len(fleet.a.Calls()), tc.wantStatus, tc.wantCode)
			}
		})
	}
}

// Elsewhere, people were billed for answers of which nothing arrived. Here
// an answer without a single byte counts as a failed call: another upstream
// is asked, and when none has anything to say the client gets an error and
// pays nothing.
func TestAnAnswerWithNothingInItIsNotCharged(t *testing.T) {
	t.Parallel()

	empty := respond(200, "text/event-stream", "")

	cases := []struct {
		name       string
		more       string
		a, b       answerFunc
		wantStatus int
		wantCost   bool
	}{
		{name: "a stream, the other upstream answers", more: `,"stream":true`, a: empty, b: respond(200, "text/event-stream", started+delta+ended), wantStatus: 200, wantCost: true},
		{name: "a stream, nobody has anything", more: `,"stream":true`, a: empty, b: empty, wantStatus: 502},
		{name: "a whole answer, the other upstream answers", a: respond(200, "application/json", ""), b: respond(200, "application/json", answered), wantStatus: 200, wantCost: true},
		{name: "a whole answer, nobody has anything", a: respond(200, "application/json", ""), b: respond(200, "application/json", ""), wantStatus: 502},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(tc.a, tc.b, nil)
			got := fleet.post(t.Context(), "/v1/messages", prompt("opus", tc.more))

			settled := fleet.store.Settlements()
			if got.Code != tc.wantStatus || len(settled) != 1 || (settled[0].Event.Cost > 0) != tc.wantCost {
				t.Fatalf("answer = %d %s, settled %+v; want %d and a cost: %v", got.Code, got.Body, settled, tc.wantStatus, tc.wantCost)
			}

			if event := settled[0].Event; len(event.Tried) != 2 || event.Tried[0].Kind != state.FailureServer {
				t.Errorf("calls = %+v, want the empty answer listed as a failed call and a second one", event.Tried)
			}
		})
	}
}

// slow is a body whose first byte takes a while after the headers.
type slow struct {
	wait time.Duration
	rest io.Reader
}

func (slow *slow) Read(buffer []byte) (int, error) {
	if slow.wait > 0 {
		time.Sleep(slow.wait)
		slow.wait = 0
	}

	return slow.rest.Read(buffer) //nolint:wrapcheck // io.Reader has to return io.EOF as it is.
}

// Elsewhere, the time to the first token was taken when the headers came,
// which a provider sends long before it has anything to say. Here it is
// taken when the first bytes of the answer are there.
func TestFirstByteIsNotTheHeaders(t *testing.T) {
	t.Parallel()

	const wait = 60 * time.Millisecond

	late := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		body := &slow{wait: wait, rest: strings.NewReader(started + delta + ended)}

		return &provider.Response{Status: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(body)}, nil
	}

	fleet := newFleet(late, nil, nil)
	fleet.post(t.Context(), "/v1/messages", prompt("opus", `,"stream":true`))

	event := fleet.store.Settlements()[0].Event
	if event.FirstByteMillis < wait.Milliseconds() || len(event.Tried) != 1 || event.Tried[0].Millis < wait.Milliseconds() {
		t.Errorf("first byte after %d ms, the call after %+v; want both to include the %s the body took", event.FirstByteMillis, event.Tried, wait)
	}
}

// Elsewhere, the header with what is left of a budget never moved. Here it
// says what the shared state says at the start of each request.
func TestBudgetHeaderFollowsTheSpend(t *testing.T) {
	t.Parallel()

	fleet := newFleet(respond(200, "application/json", answered), nil, nil)

	for _, tc := range []struct {
		spent cost.Micros
		want  string
	}{{spent: 0, want: "remaining=40.00"}, {spent: 12_500_000, want: "remaining=27.50"}, {spent: 39_990_000, want: "remaining=0.01"}} {
		fleet.store.Answer = state.Started{Budgets: []state.BudgetState{{Name: "weekly", Limit: 40_000_000, Spent: tc.spent}}}

		got := fleet.post(t.Context(), "/v1/messages", prompt("opus", ""))
		if header := got.Header().Get("X-Aigw-Budget"); got.Code != 200 || !strings.Contains(header, tc.want) {
			t.Errorf("after %d spent: %d with the header %q, want %q in it", tc.spent, got.Code, header, tc.want)
		}
	}
}
