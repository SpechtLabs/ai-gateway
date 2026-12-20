package scim_test

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/identity/scim"
)

// values keeps issued tokens like Redis does, with a clock of its own.
type values struct {
	mutex  sync.Mutex
	now    time.Time
	kept   map[string][]byte
	until  map[string]time.Time
	broken bool
}

func (store *values) Put(_ context.Context, key string, value []byte, keep time.Duration) humane.Error {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.broken {
		return humane.New("Redis is away.", "Start it.")
	}

	if store.kept == nil {
		store.kept, store.until = map[string][]byte{}, map[string]time.Time{}
	}

	store.kept[key], store.until[key] = value, store.now.Add(keep)

	return nil
}

func (store *values) Take(_ context.Context, key string, _ bool) ([]byte, humane.Error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.broken {
		return nil, humane.New("Redis is away.", "Start it.")
	}

	if !store.now.Before(store.until[key]) {
		return nil, nil
	}

	return store.kept[key], nil
}

func fixed(value string) scim.Secret {
	return func(context.Context) (string, humane.Error) { return value, nil }
}

func bearer(token string) *http.Request {
	request := httptest.NewRequest(http.MethodGet, scim.Path+"Users", nil) //nolint:noctx // Only its header is read.
	if token != "" {
		request.Header.Set("Authorization", token)
	}

	return request
}

func TestAccess(t *testing.T) {
	t.Parallel()

	signed := "header.payload.signature"
	issuers := &mocks.Verifier{Principals: map[string]identity.Principal{signed: {ID: "provisioning:https://sts.windows.net/tenant/", Issuer: "provisioning"}}}
	unreadable := func(context.Context) (string, humane.Error) {
		return "", humane.New("The secret can't be read.", "Check the reference.")
	}

	cases := []struct {
		name       string
		access     *scim.Access
		header     string
		wantClient string
	}{
		{name: "nothing is configured", access: scim.NewAccess(), header: "Bearer anything"},
		{name: "no header", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x"))), header: ""},
		{name: "another scheme", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x"))), header: "Basic b25lOm9uZQ=="},
		{name: "an empty bearer token, and an empty secret", access: scim.NewAccess(scim.WithSecrets(fixed(""))), header: "Bearer "},
		{name: "the secret", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x"))), header: "Bearer zq7x", wantClient: "token-1"},
		{name: "the secret from a file that ends in a newline", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x\n"))), header: "Bearer zq7x", wantClient: "token-1"},
		{name: "a secret that is longer", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x"))), header: "Bearer zq7x1"},
		{name: "a secret that is shorter", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x"))), header: "Bearer zq7"},
		{name: "the second of two, during a rotation", access: scim.NewAccess(scim.WithSecrets(fixed("zq7-old"), fixed("zq7-new"))), header: "Bearer zq7-new", wantClient: "token-2"},
		{name: "the first of two", access: scim.NewAccess(scim.WithSecrets(fixed("zq7-old"), fixed("zq7-new"))), header: "Bearer zq7-old", wantClient: "token-1"},
		{name: "one secret can't be read, the other works", access: scim.NewAccess(scim.WithSecrets(unreadable, fixed("zq7-new"))), header: "Bearer zq7-new", wantClient: "token-2"},
		{name: "a signed token of a trusted issuer", access: scim.NewAccess(scim.WithTokens(issuers)), header: "Bearer " + signed, wantClient: "provisioning"},
		{name: "a signed token nobody trusts", access: scim.NewAccess(scim.WithTokens(issuers)), header: "Bearer other.payload.signature"},
		{name: "a signed token, and no issuer is configured", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x"))), header: "Bearer " + signed},
		{name: "a token that looks issued, without federation", access: scim.NewAccess(scim.WithSecrets(fixed("zq7x"))), header: "Bearer aigw-scim-ABCDEF"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			client, clientErr := tc.access.Client(bearer(tc.header))
			if client != tc.wantClient || (clientErr == nil) != (tc.wantClient != "") {
				t.Errorf("client = %q, %v, want %q", client, clientErr, tc.wantClient)
			}

			if clientErr != nil && strings.Contains(clientErr.Error()+strings.Join(clientErr.Advice(), " "), strings.TrimPrefix(tc.header, "Bearer ")) && len(tc.header) > len("Bearer ") {
				t.Errorf("the error repeats the credential: %s", clientErr.Display())
			}
		})
	}
}

// The exchange Microsoft Entra makes with workload identity federation: its
// own signed token for one of the gateway, which then works for an hour.
func TestFederation(t *testing.T) {
	t.Parallel()

	assertion := "entra.signed.assertion"
	kept := &values{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	access := scim.NewAccess(scim.WithFederation(scim.Federation{
		Assertions: &mocks.Verifier{Principals: map[string]identity.Principal{assertion: {ID: "federation:sync", Issuer: "federation"}}},
		ClientID:   "aigw-scim", Issued: kept,
	}))
	server := scim.New(nil, access)

	exchange := func(form url.Values) (int, map[string]any) {
		t.Helper()

		request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, scim.TokenPath, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")

		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, request)

		var body map[string]any
		if decodeErr := json.Unmarshal(recorder.Body.Bytes(), &body); decodeErr != nil {
			t.Fatalf("the answer %q is not JSON", recorder.Body.String())
		}

		if recorder.Header().Get("Cache-Control") != "no-store" {
			t.Error("the answer with a token may be cached")
		}

		return recorder.Code, body
	}

	valid := url.Values{
		"grant_type": {"client_credentials"}, "client_id": {"aigw-scim"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "client_assertion": {assertion},
	}

	without := func(key, value string) url.Values {
		changed := maps.Clone(valid)

		changed.Set(key, value)

		return changed
	}

	refusals := []struct {
		name       string
		form       url.Values
		wantStatus int
		wantError  string
	}{
		{name: "another grant", form: without("grant_type", "password"), wantStatus: http.StatusBadRequest, wantError: "unsupported_grant_type"},
		{name: "no assertion", form: without("client_assertion", ""), wantStatus: http.StatusBadRequest, wantError: "invalid_request"},
		{name: "another kind of assertion", form: without("client_assertion_type", "urn:example"), wantStatus: http.StatusBadRequest, wantError: "invalid_request"},
		{name: "another client", form: without("client_id", "someone-else"), wantStatus: http.StatusUnauthorized, wantError: "invalid_client"},
		{name: "an assertion that isn't trusted", form: without("client_assertion", "forged.signed.assertion"), wantStatus: http.StatusUnauthorized, wantError: "invalid_client"},
	}

	for _, tc := range refusals {
		status, body := exchange(tc.form)
		if status != tc.wantStatus || body["error"] != tc.wantError || body["access_token"] != nil {
			t.Errorf("%s: %d %v, want %d %s", tc.name, status, body, tc.wantStatus, tc.wantError)
		}
	}

	status, body := exchange(valid)
	token, _ := body["access_token"].(string)

	if status != http.StatusOK || token == "" || body["token_type"] != "Bearer" || body["expires_in"] != float64(3600) {
		t.Fatalf("exchange = %d %v", status, body)
	}

	if _, second := exchange(valid); second["access_token"] == token {
		t.Error("two exchanges gave the same token")
	}

	for key := range kept.kept {
		if strings.Contains(key, token) {
			t.Error("the token itself is a key in the store, not its hash")
		}
	}

	if client, clientErr := access.Client(bearer("Bearer " + token)); clientErr != nil || client != "federation" {
		t.Errorf("client = %q, %v", client, clientErr)
	}

	if _, clientErr := access.Client(bearer("Bearer " + token + "x")); clientErr == nil {
		t.Error("a token that was never handed out got in")
	}

	kept.now = kept.now.Add(time.Hour)

	if _, clientErr := access.Client(bearer("Bearer " + token)); clientErr == nil {
		t.Error("a token still works after its hour")
	}

	kept.broken = true

	if status, body := exchange(valid); status != http.StatusServiceUnavailable || body["access_token"] != nil {
		t.Errorf("exchange without a store = %d %v", status, body)
	}
}

// Without a credential the server says nothing, not even which resources
// it has.
func TestNoCredential(t *testing.T) {
	t.Parallel()

	server := scim.New(nil, scim.NewAccess(scim.WithSecrets(fixed("zq7x"))))

	for _, target := range []string{"Users", "Groups", "ServiceProviderConfig", "ResourceTypes", "Schemas", "Users/x"} {
		recorder := httptest.NewRecorder()
		server.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodGet, scim.Path+target, nil))

		if recorder.Code != http.StatusUnauthorized || recorder.Header().Get("WWW-Authenticate") != "Bearer" || strings.Contains(recorder.Body.String(), "userName") {
			t.Errorf("%s without a credential = %d %s", target, recorder.Code, recorder.Body.String())
		}
	}

	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, httptest.NewRequestWithContext(t.Context(), http.MethodPost, scim.TokenPath, strings.NewReader("grant_type=client_credentials")))

	if recorder.Code != http.StatusNotFound {
		t.Errorf("the token endpoint without federation = %d", recorder.Code)
	}
}
