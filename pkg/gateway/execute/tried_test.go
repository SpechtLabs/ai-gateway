package execute

import (
	"strconv"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/refused"
	"github.com/spechtlabs/ai-gateway/pkg/state"
)

func TestSideOf(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name   string
		status int
		code   string
		want   state.Side
	}{
		{name: "answered", status: 200, want: ""},
		{name: "budget used up", status: 429, code: "budget", want: state.SideRule},
		{name: "blocked, or a secret in the prompt", status: 403, code: "refused_403", want: state.SideRule},
		{name: "too many at once, or the shared quota is full", status: 429, code: "refused_429", want: state.SideRule},
		{name: "a body that can't be translated", status: 400, code: "refused_400", want: state.SideRequest},
		{name: "the shared state is down", status: 503, code: "refused_503", want: state.SideGateway},
		{name: "an answer that can't be translated", status: 502, code: "refused_502", want: state.SideGateway},
		{name: "the client hung up", status: 499, want: state.SideRequest},
		{name: "a sign-in that ran out during the request", status: 401, code: "refused_401", want: state.SideRequest},
		{name: "nobody answered", status: 502, code: "upstream_server_error", want: state.SideProvider},
		{name: "nobody answered in time", status: 504, code: "upstream_timeout", want: state.SideProvider},
		{name: "everyone was busy", status: 502, code: "upstream_rate_limit", want: state.SideProvider},
		{name: "the gateway's login was refused", status: 502, code: "upstream_auth", want: state.SideGateway},
		{name: "the provider's 429 passed on", status: 429, code: "upstream_429", want: state.SideProvider},
		{name: "the provider's 408 passed on", status: 408, code: "upstream_408", want: state.SideProvider},
		{name: "the provider's 529 passed on", status: 529, code: "upstream_529", want: state.SideProvider},
		{name: "the provider refused the body", status: 400, code: "upstream_400", want: state.SideRequest},
		{name: "the provider found it too large", status: 413, code: "upstream_413", want: state.SideRequest},
		{name: "a login status that should be hidden", status: 403, code: "upstream_403", want: state.SideGateway},
		{name: "the stream broke off", status: 502, code: "upstream_stream_broke_off", want: state.SideProvider},
		{name: "the provider's error inside the stream", status: 502, code: "upstream_stream_overloaded_error", want: state.SideProvider},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := sideOf(tc.status, tc.code); got != tc.want {
				t.Errorf("sideOf(%d, %q) = %q, want %q", tc.status, tc.code, got, tc.want)
			}
		})
	}
}

func TestSaid(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "anthropic", body: `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, want: "Overloaded"},
		{name: "bedrock", body: `{"message":"Too many requests, please wait before trying again."}`, want: "Too many requests, please wait before trying again."},
		{name: "only a type", body: `{"error":{"type":"overloaded_error"}}`, want: "overloaded_error"},
		{name: "a plain string", body: `{"error":"upstream connect error"}`, want: "upstream connect error"},
		{name: "a page of HTML", body: `<html><body>502 Bad Gateway</body></html>`, want: ""},
		{name: "nothing", body: ``, want: ""},
		{name: "a key", body: `{"message":"Invalid key sk-proj-abcdefghijklmnopqrstuvwx given."}`, want: "Invalid key … given."},
		{name: "an account", body: `{"message":"Account 123456789012 is throttled\nin eu-central-1."}`, want: "Account … is throttled in eu-central-1."},
		{name: "long", body: `{"message":"` + strings.Repeat("wait ", 100) + `"}`, want: strings.TrimSpace(strings.Repeat("wait ", 40)) + "…"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			if got := said(outcome{body: []byte(tc.body)}); got != tc.want {
				t.Errorf("said = %q, want %q", got, tc.want)
			}
		})
	}
}

// A request the gateway refuses is on the same side whether it had started
// or not. The first kind is a usage event, the second only a count, and the
// page shows them next to each other.
func TestRefusalsAreOnOneSide(t *testing.T) {
	t.Parallel()

	for status := 200; status < 600; status++ {
		if event, counted := sideOf(status, "refused_"+strconv.Itoa(status)), refused.SideOf(status); event != counted {
			t.Errorf("status %d is %q as an event and %q as a count", status, event, counted)
		}
	}

	wants := map[int]state.Side{401: state.SideRequest, 400: state.SideRequest, 404: state.SideRequest, 403: state.SideRule, 429: state.SideRule, 500: state.SideGateway, 503: state.SideGateway, 200: ""}
	for status, want := range wants {
		if got := refused.SideOf(status); got != want {
			t.Errorf("SideOf(%d) = %q, want %q", status, got, want)
		}
	}
}
