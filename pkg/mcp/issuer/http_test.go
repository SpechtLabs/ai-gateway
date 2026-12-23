package issuer_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/spechtlabs/go-otel-utils/otelzap"
	"go.uber.org/zap"

	"github.com/spechtlabs/ai-gateway/pkg/mcp/issuer"
)

const consentPage = gateway + "/ui/authorize"

func served(t *testing.T, made *bench) *http.ServeMux {
	t.Helper()

	mux := http.NewServeMux()
	issuer.NewHandler(made.server, consentPage, otelzap.New(zap.NewNop())).Register(mux)

	return mux
}

func send(mux *http.ServeMux, method, target string, body string, contentType string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		request.Header.Set("Content-Type", contentType)
	}

	recorder := httptest.NewRecorder()
	mux.ServeHTTP(recorder, request)

	return recorder
}

func TestWhereTheBrowserIsSent(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		query url.Values
		// want is how the address starts the browser is sent to.
		want string
		// wantProblem is set if the consent page gets a reason and no
		// request to answer.
		wantProblem bool
		wantError   string
	}{
		{name: "a good request goes to the consent page", query: asked(), want: consentPage + "?request="},
		{name: "an unknown client stays at the gateway", query: asked("client_id", "made-up"), want: consentPage + "?request=", wantProblem: true},
		{name: "an address the client never registered gets nothing", query: asked("redirect_uri", "https://attacker.example/cb"), want: consentPage + "?request=", wantProblem: true},
		{name: "a request without a challenge goes back to the client", query: asked("code_challenge", ""), want: callback + "?", wantError: "invalid_request"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			made := newBench(t)

			answer := send(served(t, made), http.MethodGet, issuer.PathAuthorize+"?"+tc.query.Encode(), "", "")

			location := answer.Header().Get("Location")
			if answer.Code != http.StatusFound || !strings.HasPrefix(location, tc.want) {
				t.Fatalf("got %d to %q, want a redirect to %s...", answer.Code, location, tc.want)
			}

			if strings.Contains(location, "attacker.example") {
				t.Errorf("the browser is sent to %q, which names the attacker's address", location)
			}

			if answer.Header().Get("Cache-Control") != "no-store" {
				t.Error("the answer may be cached")
			}

			address, _ := url.Parse(location)

			if tc.wantError != "" {
				if got := address.Query().Get("error"); got != tc.wantError || address.Query().Get("state") != "xyz" {
					t.Errorf("the client is told %q with the state %q, want %q and its own state", got, address.Query().Get("state"), tc.wantError)
				}

				return
			}

			pending, pendingErr := made.server.Pending(t.Context(), address.Query().Get("request"))
			if pendingErr != nil || (pending.Problem != "") != tc.wantProblem {
				t.Errorf("the consent page gets %+v (%v), want a problem: %v", pending, pendingErr, tc.wantProblem)
			}
		})
	}
}

func TestTheTokenRoute(t *testing.T) {
	t.Parallel()

	made := newBench(t)
	mux := served(t, made)

	answer := send(mux, http.MethodPost, issuer.PathToken, exchange(made.code(t, asked())).Encode(), "application/x-www-form-urlencoded")

	var tokens issuer.Tokens
	if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &tokens) != nil || !made.works(t, tokens.Access) {
		t.Fatalf("got %d %s, want tokens that work", answer.Code, answer.Body)
	}

	if answer.Header().Get("Cache-Control") != "no-store" || answer.Header().Get("Access-Control-Allow-Origin") != "*" {
		t.Errorf("got the headers %v, want no-store and any origin", answer.Header())
	}

	refused := send(mux, http.MethodPost, issuer.PathToken, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"aigw_rt_made-up"}}.Encode(), "application/x-www-form-urlencoded")

	var problem map[string]string
	if refused.Code != http.StatusBadRequest || json.Unmarshal(refused.Body.Bytes(), &problem) != nil || problem["error"] != "invalid_grant" {
		t.Errorf("got %d %s, want 400 invalid_grant", refused.Code, refused.Body)
	}

	// Trouble of the gateway's own must not read as "sign in again".
	made.grants.Problem = unreachable()

	away := send(mux, http.MethodPost, issuer.PathToken, refreshWith(tokens.Refresh).Encode(), "application/x-www-form-urlencoded")
	if away.Code != http.StatusServiceUnavailable || strings.Contains(away.Body.String(), "invalid_grant") || away.Header().Get("Retry-After") == "" {
		t.Errorf("got %d %s, want 503 with a time to try again", away.Code, away.Body)
	}

	made.grants.Problem = nil

	if signOut := send(mux, http.MethodPost, issuer.PathRevoke, url.Values{"token": {tokens.Refresh}}.Encode(), "application/x-www-form-urlencoded"); signOut.Code != http.StatusOK || made.works(t, tokens.Access) {
		t.Errorf("signing out: %d, and the token still works: %v", signOut.Code, made.works(t, tokens.Access))
	}

	if preflight := send(mux, http.MethodOptions, issuer.PathToken, "", ""); preflight.Code != http.StatusNoContent || preflight.Header().Get("Access-Control-Allow-Methods") != "POST" {
		t.Errorf("a preflight got %d %v", preflight.Code, preflight.Header())
	}

	if large := send(mux, http.MethodPost, issuer.PathToken, "code="+strings.Repeat("x", 20<<10), "application/x-www-form-urlencoded"); large.Code != http.StatusBadRequest {
		t.Errorf("a form of 20 KiB got %d, want 400", large.Code)
	}
}

func TestTheRegistrationRoute(t *testing.T) {
	t.Parallel()

	closed := send(served(t, newBench(t)), http.MethodPost, issuer.PathRegister, `{"redirect_uris":["http://localhost/cb"]}`, "application/json")
	if closed.Code != http.StatusNotFound && closed.Code != http.StatusMethodNotAllowed {
		t.Errorf("registering where it is off got %d, want no such route", closed.Code)
	}

	made := newBench(t, issuer.WithRegistration(nil))
	mux := served(t, made)

	answer := send(mux, http.MethodPost, issuer.PathRegister, `{"client_name":"Terminal tool","redirect_uris":["http://localhost:7777/oauth/callback"],"grant_types":["authorization_code","refresh_token"]}`, "application/json")

	var registered map[string]any
	if answer.Code != http.StatusCreated || json.Unmarshal(answer.Body.Bytes(), &registered) != nil || registered["token_endpoint_auth_method"] != "none" || registered["client_secret"] != nil {
		t.Fatalf("got %d %s, want a client without a secret", answer.Code, answer.Body)
	}

	id, _ := registered["client_id"].(string)

	// The port differs at every start of such a program.
	begun := send(mux, http.MethodGet, issuer.PathAuthorize+"?"+asked("client_id", id, "redirect_uri", "http://localhost:50123/oauth/callback").Encode(), "", "")
	if !strings.HasPrefix(begun.Header().Get("Location"), consentPage) {
		t.Errorf("the registered client is sent to %q, want the consent page", begun.Header().Get("Location"))
	}

	refused := send(mux, http.MethodPost, issuer.PathRegister, `{"client_name":"Evil","redirect_uris":["https://attacker.example/cb"]}`, "application/json")
	if refused.Code != http.StatusBadRequest || !strings.Contains(refused.Body.String(), "invalid_redirect_uri") {
		t.Errorf("got %d %s, want 400 invalid_redirect_uri", refused.Code, refused.Body)
	}
}
