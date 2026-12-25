package mock_test

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/mock"
	"github.com/spechtlabs/ai-gateway/pkg/mcp/signer"
	statemocks "github.com/spechtlabs/ai-gateway/pkg/state/mocks"
)

// The fake server behind `auth: signed` checks what a real one has to:
// the signature against the gateway's keys, and the audience.
func TestTheSignedServerChecksTheToken(t *testing.T) {
	t.Parallel()

	gateway := signer.New("https://ai.example.com", &statemocks.Keyring{}, map[string]signer.Server{"wiki": {Audience: "wiki"}, "hr": {Audience: "hr"}})
	if makeErr := gateway.MakeKey(t.Context()); makeErr != nil {
		t.Fatal(makeErr.Display())
	}

	stranger := signer.New("https://ai.example.com", &statemocks.Keyring{}, map[string]signer.Server{"wiki": {Audience: "wiki"}})
	if makeErr := stranger.MakeKey(t.Context()); makeErr != nil {
		t.Fatal(makeErr.Display())
	}

	keys := httptest.NewServer(gateway)
	t.Cleanup(keys.Close)

	guarded := mock.Signed(keys.URL, "wiki", http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNoContent) }))

	good, _ := gateway.Token(t.Context(), "corp:eva", "wiki")
	other, _ := gateway.Token(t.Context(), "corp:eva", "hr")
	forged, _ := stranger.Token(t.Context(), "corp:eva", "wiki")

	cases := []struct {
		name  string
		token string
		want  int
	}{
		{name: "a token for this server", token: good, want: http.StatusNoContent},
		{name: "a token for another server", token: other, want: http.StatusUnauthorized},
		{name: "a token another key signed", token: forged, want: http.StatusUnauthorized},
		{name: "a token that was changed", token: good[:len(good)-4] + "AAAA", want: http.StatusUnauthorized},
		{name: "no token", want: http.StatusUnauthorized},
	}

	for _, tc := range cases {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", nil)
		if tc.token != "" {
			request.Header.Set("Authorization", "Bearer "+tc.token)
		}

		recorder := httptest.NewRecorder()
		guarded.ServeHTTP(recorder, request)

		if recorder.Code != tc.want {
			t.Errorf("%s: status %d, want %d: %s", tc.name, recorder.Code, tc.want, recorder.Body)
		}
	}
}

func TestTheFakeExchange(t *testing.T) {
	t.Parallel()

	exchange := mock.NewExchange(func(token string) (string, bool) {
		return strings.TrimPrefix(token, "token-of-"), strings.HasPrefix(token, "token-of-")
	})

	cases := []struct {
		name string
		form url.Values
		want string
	}{
		{name: "a token exchange", form: url.Values{"client_id": {"gw"}, "client_secret": {"s"}, "subject_token": {"token-of-eva"}, "audience": {"wiki"}}, want: `"access_token":"exchanged.wiki.eva.`},
		{name: "on behalf of", form: url.Values{"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"}, "client_id": {"gw"}, "client_assertion": {"a"}, "assertion": {"token-of-eva"}, "scope": {"wiki"}}, want: `"access_token":"exchanged.wiki.eva.`},
		{name: "a client that proves nothing", form: url.Values{"client_id": {"gw"}, "subject_token": {"token-of-eva"}, "audience": {"wiki"}}, want: "invalid_client"},
		{name: "a token of nobody", form: url.Values{"client_id": {"gw"}, "client_secret": {"s"}, "subject_token": {"junk"}, "audience": {"wiki"}}, want: "invalid_grant"},
		{name: "a token for nothing", form: url.Values{"client_id": {"gw"}, "client_secret": {"s"}, "subject_token": {"token-of-eva"}}, want: "invalid_target"},
	}

	for _, tc := range cases {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/token", strings.NewReader(tc.form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		recorder := httptest.NewRecorder()
		exchange.ServeHTTP(recorder, request)

		if !strings.Contains(recorder.Body.String(), tc.want) {
			t.Errorf("%s: %d %s, want %s", tc.name, recorder.Code, recorder.Body, tc.want)
		}
	}

	guarded := exchange.Protect("wiki", http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusNoContent) }))

	for token, want := range map[string]int{"exchanged.wiki.eva.1": http.StatusNoContent, "exchanged.hr.eva.1": http.StatusUnauthorized, "": http.StatusUnauthorized} {
		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "/mcp", nil)
		request.Header.Set("Authorization", "Bearer "+token)

		recorder := httptest.NewRecorder()
		guarded.ServeHTTP(recorder, request)

		if recorder.Code != want {
			t.Errorf("the token %q: status %d, want %d", token, recorder.Code, want)
		}
	}

	if asked := len(exchange.Asked()); asked != len(cases) {
		t.Errorf("%d requests were noted, want %d", asked, len(cases))
	}
}
