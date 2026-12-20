package endpoint_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/provider"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

// The event says which providers were called, how each call ended, where the
// request ended and whose failure it was. The provider page is built from
// nothing else.
func TestEventSaysWhoFailed(t *testing.T) {
	t.Parallel()

	good := respond(200, "application/json", answered)
	dead := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return nil, humane.Wrap(errors.New("connection refused"), "It didn't answer.", "Check it.")
	}
	silent := func(context.Context, provider.Call) (*provider.Response, humane.Error) {
		return nil, humane.Wrap(context.Canceled, "It didn't answer.", "Check it.")
	}
	denied := respond(403, "application/json", `{"message":"The security token included in the request is invalid."}`)

	type call struct {
		upstream string
		kind     state.FailureKind
		status   int
	}

	cases := []struct {
		name         string
		a, b         answerFunc
		body         string
		wantStatus   int
		wantError    string
		wantSide     state.Side
		wantUpstream string
		wantTried    []call
	}{
		{name: "answered", a: good, b: good, wantStatus: 200, wantUpstream: "a", wantTried: []call{{upstream: "a", status: 200}}},
		{
			name: "the second provider makes up for the first", a: respond(529, "application/json", `{}`), b: good,
			wantStatus: 200, wantUpstream: "b", wantTried: []call{{upstream: "a", kind: state.FailureServer, status: 529}, {upstream: "b", status: 200}},
		},
		{
			name: "busy twice, then elsewhere", a: respond(429, "application/json", `{}`), b: good, wantStatus: 200, wantUpstream: "b",
			wantTried: []call{{upstream: "a", kind: state.FailureRateLimit, status: 429}, {upstream: "a", kind: state.FailureRateLimit, status: 429}, {upstream: "b", status: 200}},
		},
		{
			name: "nobody answers", a: dead, b: silent, wantStatus: 504, wantError: "upstream_timeout", wantSide: state.SideProvider, wantUpstream: "b",
			wantTried: []call{{upstream: "a", kind: state.FailureServer}, {upstream: "b", kind: state.FailureTimeout}},
		},
		{
			name: "the provider's own error is passed on", a: respond(503, "application/json", `{"error":{"message":"down"}}`), b: respond(503, "application/json", `{"error":{"message":"down"}}`),
			wantStatus: 503, wantError: "upstream_503", wantSide: state.SideProvider, wantUpstream: "b",
			wantTried: []call{{upstream: "a", kind: state.FailureServer, status: 503}, {upstream: "b", kind: state.FailureServer, status: 503}},
		},
		{
			name: "the gateway's login is refused everywhere", a: denied, b: denied, wantStatus: 502, wantError: "upstream_auth", wantSide: state.SideGateway, wantUpstream: "b",
			wantTried: []call{{upstream: "a", kind: state.FailureAuth, status: 403}, {upstream: "b", kind: state.FailureAuth, status: 403}},
		},
		{
			name: "a request no provider accepts", a: respond(400, "application/json", `{"error":{"message":"max_tokens"}}`), b: good,
			wantStatus: 400, wantError: "upstream_400", wantSide: state.SideRequest, wantUpstream: "a", wantTried: []call{{upstream: "a", status: 400}},
		},
		{
			name: "a refusal without a word", a: respond(422, "application/json", ""), b: good,
			wantStatus: 502, wantError: "upstream_422", wantSide: state.SideRequest, wantUpstream: "a", wantTried: []call{{upstream: "a", status: 422}},
		},
		{
			name: "an answer that breaks off", a: streaming(cut(started+delta, 4096)), b: good, body: prompt("opus", `,"stream":true`),
			wantStatus: 502, wantError: "upstream_stream_broke_off", wantSide: state.SideProvider, wantUpstream: "a",
			wantTried: []call{{upstream: "a", kind: state.FailureStream, status: 200}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			fleet := newFleet(tc.a, tc.b, nil)
			fleet.post(t.Context(), "/v1/messages", cmpOr(tc.body, prompt("opus", "")))

			settlements := fleet.store.Settlements()
			if len(settlements) != 1 {
				t.Fatalf("settlements = %+v", settlements)
			}

			event := settlements[0].Event
			if event.Status != tc.wantStatus || event.Error != tc.wantError || event.Side != tc.wantSide || event.Upstream != tc.wantUpstream {
				t.Errorf("status %d, error %q, side %q, upstream %q; want %d, %q, %q, %q",
					event.Status, event.Error, event.Side, event.Upstream, tc.wantStatus, tc.wantError, tc.wantSide, tc.wantUpstream)
			}

			got := make([]call, 0, len(event.Tried))
			for _, attempt := range event.Tried {
				got = append(got, call{upstream: attempt.Upstream, kind: attempt.Kind, status: attempt.Status})
			}

			if !slices.Equal(got, tc.wantTried) {
				t.Errorf("tried = %+v, want %+v", got, tc.wantTried)
			}

			if event.Attempts != len(event.Tried) {
				t.Errorf("attempts = %d, but %d calls are listed", event.Attempts, len(event.Tried))
			}
		})
	}
}

func cmpOr(first, second string) string {
	if first != "" {
		return first
	}

	return second
}

// What a provider says goes into the history of the breaker, which people
// read. Keys, long IDs and anything beyond a sentence or two are cut, and
// the words of a refused request never get there, since they can repeat the
// prompt.
func TestProvidersWordsAreShortened(t *testing.T) {
	t.Parallel()

	secret := "sk-ant-api03-" + strings.Repeat("A1b2", 12)
	loud := respond(529, "application/json", `{"error":{"type":"overloaded_error","message":"Overloaded for key `+secret+` in account 123456789012. `+strings.Repeat("Try later. ", 60)+`"}}`)

	fleet := newFleet(loud, respond(200, "application/json", answered), nil)
	fleet.post(t.Context(), "/v1/messages", prompt("opus", ""))

	failures := fleet.store.Failures()
	if len(failures) != 1 {
		t.Fatalf("failures = %+v", failures)
	}

	failure := failures[0]
	if failure.Status != 529 || failure.Model != "opus" || failure.RequestID == "" {
		t.Errorf("failure = %+v", failure)
	}

	if message := failure.Message; !strings.HasPrefix(message, "Overloaded for key") || strings.Contains(message, "A1b2") ||
		strings.Contains(message, "123456789012") || len(message) > 210 {
		t.Errorf("message = %q", message)
	}

	echo := respond(400, "application/json", `{"error":{"message":"`+tokenMarker+`"}}`)
	quiet := newFleet(echo, echo, nil)
	quiet.post(t.Context(), "/v1/messages", prompt("opus", ""))

	if failures := quiet.store.Failures(); len(failures) != 0 {
		t.Errorf("a refused request counted against the provider: %+v", failures)
	}
}
