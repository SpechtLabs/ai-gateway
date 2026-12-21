package scim_test

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/identity"
	"github.com/spechtlabs/ai-gateway/pkg/identity/mocks"
	"github.com/spechtlabs/ai-gateway/pkg/identity/scim"
	storemocks "github.com/spechtlabs/ai-gateway/pkg/store/mocks"
)

// values keeps issued tokens like Redis does, with a clock of its own.
type values struct {
	mutex  sync.Mutex
	now    time.Time
	kept   map[string][]byte
	until  map[string]time.Time
	broken bool

	// removed counts the values that were taken for good.
	removed int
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

func (store *values) Take(_ context.Context, key string, remove bool) ([]byte, humane.Error) {
	store.mutex.Lock()
	defer store.mutex.Unlock()

	if store.broken {
		return nil, humane.New("Redis is away.", "Start it.")
	}

	if !store.now.Before(store.until[key]) {
		return nil, nil
	}

	value := store.kept[key]

	if remove {
		store.until[key] = time.Time{}
		store.removed++
	}

	return value, nil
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
	log := &storemocks.Directory{}
	server := scim.New(log, access, scim.WithClock(func() time.Time { return kept.now }), scim.WithTokenLimit(100, time.Minute))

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

	// Every answer is in the audit log: five refusals and two tokens, and
	// nothing for the token that could not be stored.
	entries := log.Entries()
	if len(entries) != len(refusals)+2 {
		t.Fatalf("%d entries in the audit log, want %d: %+v", len(entries), len(refusals)+2, entries)
	}

	for place, recorded := range entries {
		want := v1alpha1.AuditEntry{Actor: "scim:anonymous", Action: "scim.token.refuse", Target: "aigw-scim"}
		if place >= len(refusals) {
			want.Actor, want.Action = "scim:federation", "scim.token.issue"
		} else if refusals[place].name == "another client" {
			want.Target = "someone-else"
		}

		if recorded.Actor != want.Actor || recorded.Action != want.Action || recorded.Target != want.Target || recorded.Details["source"] != "192.0.2.1" || recorded.At.IsZero() {
			t.Errorf("entry %d = %+v, want %+v from 192.0.2.1", place, recorded, want)
		}

		if place < len(refusals) && recorded.Details["reason"] != refusals[place].wantError {
			t.Errorf("entry %d has the reason %q, want %q", place, recorded.Details["reason"], refusals[place].wantError)
		}

		if written, _ := json.Marshal(recorded); strings.Contains(string(written), assertion) || strings.Contains(string(written), "forged.signed.assertion") || strings.Contains(string(written), token) {
			t.Errorf("entry %d holds a credential: %s", place, written)
		}
	}
}

// post sends a token request from an address and returns the status and
// the Retry-After header.
func post(t *testing.T, server http.Handler, from string, form url.Values) (int, string) {
	t.Helper()

	request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, scim.TokenPath, strings.NewReader(form.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.RemoteAddr = from

	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)

	return recorder.Code, recorder.Header().Get("Retry-After")
}

func actions(entries []v1alpha1.AuditEntry) []string {
	names := make([]string, 0, len(entries))
	for _, recorded := range entries {
		names = append(names, recorded.Action+" "+recorded.Details["source"])
	}

	return names
}

// A source gets a few answers a minute. What it sends beyond that is turned
// away with one entry in the audit log, however much it is, and somebody
// who proves nothing can't use up the tokens of the identity provider.
func TestTokenLimit(t *testing.T) {
	t.Parallel()

	assertion := "entra.signed.assertion"
	kept := &values{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	access := scim.NewAccess(scim.WithFederation(scim.Federation{
		Assertions: &mocks.Verifier{Principals: map[string]identity.Principal{assertion: {ID: "federation:sync", Issuer: "federation"}}},
		ClientID:   "aigw-scim", Issued: kept,
	}))
	log := &storemocks.Directory{}
	server := scim.New(log, access, scim.WithClock(func() time.Time { return kept.now }), scim.WithTokenLimit(2, time.Minute))

	valid := url.Values{
		"grant_type": {"client_credentials"}, "client_id": {"aigw-scim"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "client_assertion": {assertion},
	}
	forged := maps.Clone(valid)
	forged.Set("client_assertion", "forged.signed.assertion")

	steps := []struct {
		name       string
		after      time.Duration
		from       string
		form       url.Values
		times      int
		wantStatus int
		wantRetry  string
	}{
		{name: "two refusals are answered", from: "192.0.2.7:1000", form: forged, times: 2, wantStatus: http.StatusUnauthorized},
		{name: "the rest of the minute is not", after: 20 * time.Second, from: "192.0.2.7:1001", form: forged, times: 50, wantStatus: http.StatusTooManyRequests, wantRetry: "40"},
		{name: "the identity provider still gets tokens, also from that address", from: "192.0.2.7:1002", form: valid, times: 2, wantStatus: http.StatusOK},
		{name: "but not any number of them", from: "192.0.2.7:1003", form: valid, times: 3, wantStatus: http.StatusTooManyRequests, wantRetry: "40"},
		{name: "another source is not affected", from: "192.0.2.8:1000", form: forged, times: 1, wantStatus: http.StatusUnauthorized},
		{name: "after the minute it starts again", after: 40 * time.Second, from: "192.0.2.7:1004", form: forged, times: 1, wantStatus: http.StatusUnauthorized},
	}

	for _, step := range steps {
		kept.now = kept.now.Add(step.after)

		for range step.times {
			if status, retry := post(t, server, step.from, step.form); status != step.wantStatus || retry != step.wantRetry {
				t.Fatalf("%s: status %d, Retry-After %q, want %d and %q", step.name, status, retry, step.wantStatus, step.wantRetry)
			}
		}
	}

	want := []string{
		"scim.token.refuse 192.0.2.7", "scim.token.refuse 192.0.2.7", "scim.token.limit 192.0.2.7",
		"scim.token.issue 192.0.2.7", "scim.token.issue 192.0.2.7",
		"scim.token.refuse 192.0.2.8", "scim.token.refuse 192.0.2.7",
	}
	if got := actions(log.Entries()); !slices.Equal(got, want) {
		t.Errorf("audit log = %v, want %v", got, want)
	}
}

// crowded is a token endpoint, with a request that gets a token and one that
// doesn't.
func crowded(most int) (*scim.Server, *storemocks.Directory, url.Values, url.Values) {
	assertion := "entra.signed.assertion"
	kept := &values{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	log := &storemocks.Directory{}
	access := scim.NewAccess(scim.WithFederation(scim.Federation{
		Assertions: &mocks.Verifier{Principals: map[string]identity.Principal{assertion: {ID: "federation:sync", Issuer: "federation"}}}, Issued: kept,
	}))

	valid := url.Values{
		"grant_type":            {"client_credentials"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "client_assertion": {assertion},
	}
	forged := maps.Clone(valid)
	forged.Set("client_assertion", "forged.signed.assertion")

	return scim.New(log, access, scim.WithClock(func() time.Time { return kept.now }), scim.WithTokenLimit(most, time.Minute)), log, valid, forged
}

// One machine has every address of its IPv6 network, so they count as one.
func TestTokenLimitOfANetwork(t *testing.T) {
	t.Parallel()

	server, log, _, forged := crowded(2)

	for place, step := range []struct {
		from string
		want int
	}{
		{from: "[2001:db8:1:1::1]:1000", want: http.StatusUnauthorized},
		{from: "[2001:db8:1:1::2]:1000", want: http.StatusUnauthorized},
		{from: "[2001:db8:1:1:ffff::3]:1000", want: http.StatusTooManyRequests},
		{from: "[2001:db8:1:2::1]:1000", want: http.StatusUnauthorized},
		{from: "192.0.2.1:1000", want: http.StatusUnauthorized},
		{from: "192.0.2.2:1000", want: http.StatusUnauthorized},
		{from: "192.0.2.3:1000", want: http.StatusUnauthorized},
	} {
		if status, _ := post(t, server, step.from, forged); status != step.want {
			t.Errorf("request %d, from %s = %d, want %d", place+1, step.from, status, step.want)
		}
	}

	if got := actions(log.Entries()); !slices.Contains(got, "scim.token.refuse 2001:db8:1:1::2") {
		t.Errorf("the audit log = %v, want the whole address in it", got)
	}
}

// Somebody with thousands of addresses can't keep the identity provider from
// its token, and can't fill the audit log.
func TestTokenLimitOfACrowd(t *testing.T) {
	t.Parallel()

	server, log, valid, forged := crowded(2)

	for number := range 5000 {
		from := fmt.Sprintf("10.0.%d.%d:1000", number/250, number%250)

		// The first 4,096 have a span each and the rest share one.
		want := http.StatusUnauthorized
		if number >= 4096+2 {
			want = http.StatusTooManyRequests
		}

		if status, _ := post(t, server, from, forged); status != want {
			t.Fatalf("request %d = %d, want %d", number, status, want)
		}
	}

	if status, _ := post(t, server, "192.0.2.7:1000", valid); status != http.StatusOK {
		t.Errorf("the identity provider got %d from an address nobody saw before, want its token", status)
	}

	entries := log.Entries()
	if len(entries) != 100+1 || entries[100].Action != "scim.token.issue" {
		t.Fatalf("%d entries in the audit log, want 100 refusals and the token", len(entries))
	}

	for place, recorded := range entries[:100] {
		if _, isLast := recorded.Details["more"]; isLast != (place == 99) {
			t.Errorf("entry %d says that there are more = %t: %+v", place, isLast, recorded)
		}
	}
}

// A token nobody could record is no token: it doesn't work, and the answer
// asks to try again.
func TestTokenNeedsItsEntry(t *testing.T) {
	t.Parallel()

	assertion := "entra.signed.assertion"
	kept := &values{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
	access := scim.NewAccess(scim.WithFederation(scim.Federation{
		Assertions: &mocks.Verifier{Principals: map[string]identity.Principal{assertion: {ID: "federation:sync", Issuer: "federation"}}}, Issued: kept,
	}))
	log := &storemocks.Directory{RecordFunc: func(context.Context, v1alpha1.AuditEntry) humane.Error {
		return humane.New("Postgres is away.", "Start it.")
	}}
	server := scim.New(log, access)

	valid := url.Values{
		"grant_type":            {"client_credentials"},
		"client_assertion_type": {"urn:ietf:params:oauth:client-assertion-type:jwt-bearer"}, "client_assertion": {assertion},
	}

	if status, _ := post(t, server, "192.0.2.7:1000", valid); status != http.StatusServiceUnavailable {
		t.Errorf("status = %d, want 503", status)
	}

	forged := maps.Clone(valid)
	forged.Set("client_assertion", "forged")

	if status, _ := post(t, server, "192.0.2.7:1000", forged); status != http.StatusUnauthorized {
		t.Errorf("a refusal that can't be recorded = %d, want 401 all the same", status)
	}

	if len(kept.kept) != kept.removed || kept.removed != 1 {
		t.Errorf("%d tokens were kept and %d taken back, want one of each", len(kept.kept), kept.removed)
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

// The sender of a request is the address in front of the ones the proxies
// added, and never one the sender wrote itself.
func TestForwarded(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name    string
		trusted int
		headers []string
		want    string
	}{
		{name: "no proxies, no header", want: "198.51.100.9"},
		{name: "no proxies, and a header somebody wrote", headers: []string{"203.0.113.5"}, want: "198.51.100.9"},
		{name: "one proxy", trusted: 1, headers: []string{"203.0.113.5"}, want: "203.0.113.5"},
		{name: "one proxy, and the sender wrote an address in front", trusted: 1, headers: []string{"10.0.0.1, 203.0.113.5"}, want: "203.0.113.5"},
		{name: "a load balancer that adds the sender and itself", trusted: 2, headers: []string{"10.0.0.1,203.0.113.5,192.0.2.80"}, want: "203.0.113.5"},
		{name: "the same in two header lines", trusted: 2, headers: []string{"10.0.0.1, 203.0.113.5", "192.0.2.80"}, want: "203.0.113.5"},
		{name: "an IPv6 address", trusted: 1, headers: []string{" 2001:db8::7 "}, want: "2001:db8::7"},
		{name: "an IPv4 address in IPv6 form", trusted: 1, headers: []string{"::ffff:203.0.113.5"}, want: "203.0.113.5"},
		{name: "a request that came around the proxies", trusted: 2, headers: []string{"203.0.113.5"}, want: "198.51.100.9"},
		{name: "no header behind proxies", trusted: 2, want: "198.51.100.9"},
		{name: "something that is no address", trusted: 1, headers: []string{"203.0.113.5, scim:federation"}, want: "198.51.100.9"},
		{name: "an empty place", trusted: 1, headers: []string{"203.0.113.5,"}, want: "198.51.100.9"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			request := httptest.NewRequestWithContext(t.Context(), http.MethodPost, scim.TokenPath, nil)
			request.RemoteAddr = "198.51.100.9:4431"

			for _, line := range tc.headers {
				request.Header.Add("X-Forwarded-For", line)
			}

			if got := scim.Forwarded(tc.trusted)(request); got != tc.want {
				t.Errorf("sender = %q, want %q", got, tc.want)
			}
		})
	}
}
