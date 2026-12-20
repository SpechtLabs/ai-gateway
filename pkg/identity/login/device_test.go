package login_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
	"github.com/spechtlabs/ai-gateway/pkg/mockprovider"
)

// issuer starts the mock issuer and returns its address.
func issuer(t *testing.T) string {
	t.Helper()

	listener := httptest.NewUnstartedServer(nil)
	address := "http://" + listener.Listener.Addr().String()

	server, newErr := mockprovider.New(address)
	if newErr != nil {
		t.Fatal(newErr)
	}

	listener.Config.Handler = server.Handler()
	listener.Start()
	t.Cleanup(listener.Close)

	return address
}

// visit opens an address as a script would.
func visit(ctx context.Context, t *testing.T, address string) {
	t.Helper()

	request, requestErr := http.NewRequestWithContext(ctx, http.MethodGet, address, http.NoBody)
	if requestErr != nil {
		t.Error(requestErr)

		return
	}

	response, sendErr := http.DefaultClient.Do(request)
	if sendErr != nil {
		t.Error(sendErr)

		return
	}

	_ = response.Body.Close()
}

// A person on a machine without a browser gets a code, types it on another
// device, and the waiting sign-in gets its tokens.
func TestSignInDevice(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		// answer is what the person does on the other device.
		answer string
		want   string
		user   string
	}{
		{name: "the person signs in", answer: "&user=eva", user: "eva@example.com"},
		{name: "the person refuses", answer: "&user=eva&deny=1", want: "The sign-in was refused on the other device."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			address := issuer(t)
			settings := login.Settings{Issuer: address, ClientID: mockprovider.Audience, Scopes: []string{"openid"}, Token: login.TokenID}

			shown := login.DevicePrompt{}
			show := func(ctx context.Context, prompt login.DevicePrompt) error {
				shown = prompt

				visit(ctx, t, prompt.Complete+tc.answer)

				return nil
			}

			session, signInErr := login.SignInDevice(t.Context(), settings, show, time.Now)

			if shown.Address != address+"/device" || len(shown.Code) != 9 || !strings.HasSuffix(shown.Complete, shown.Code) || !shown.Expires.After(time.Now()) {
				t.Errorf("the prompt = %+v", shown)
			}

			if tc.want != "" {
				if signInErr == nil || signInErr.Error() != tc.want || len(signInErr.Advice()) == 0 {
					t.Fatalf("SignInDevice() = %v, want %q with advice", signInErr, tc.want)
				}

				return
			}

			if signInErr != nil {
				t.Fatal(signInErr.Display())
			}

			if session.RefreshToken == "" || session.TokenURL != address+"/token" || !session.Expiry.After(time.Now()) {
				t.Errorf("the session can't be renewed: %+v", session.Settings)
			}

			if !strings.Contains(claims(t, session.Token), tc.user) {
				t.Errorf("the token belongs to someone else: %s", claims(t, session.Token))
			}

			// The session renews like one from the browser.
			directory := t.TempDir()
			memory := login.WithKeychain(&keychain{})

			if saveErr := login.NewStore(directory, memory).Save(session); saveErr != nil {
				t.Fatal(saveErr)
			}

			later := func() time.Time { return session.Expiry.Add(-time.Second) }
			if _, freshErr := login.NewStore(directory, memory, login.WithStoreClock(later)).Fresh(t.Context()); freshErr != nil {
				t.Error(freshErr.Display())
			}
		})
	}
}

// An issuer without the endpoint, or one that refuses the app, ends in a
// message that names the other way to sign in.
func TestSignInDeviceNotOffered(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name string
		// endpoint is whether the issuer names one, which then refuses.
		endpoint bool
		want     string
	}{
		{name: "the issuer has no such sign-in", want: "has no sign-in with a code."},
		{name: "the issuer refuses it for this app", endpoint: true, want: "Your identity provider didn't hand out a code to sign in with."},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			mux := http.NewServeMux()
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)

			mux.HandleFunc("GET /.well-known/openid-configuration", func(writer http.ResponseWriter, _ *http.Request) {
				document := map[string]any{
					"issuer": server.URL, "authorization_endpoint": server.URL + "/authorize", "token_endpoint": server.URL + "/token",
					"jwks_uri": server.URL + "/jwks", "id_token_signing_alg_values_supported": []string{"RS256"},
				}
				if tc.endpoint {
					document["device_authorization_endpoint"] = server.URL + "/device/code"
				}

				_ = json.NewEncoder(writer).Encode(document)
			})
			mux.HandleFunc("POST /device/code", func(writer http.ResponseWriter, _ *http.Request) {
				writer.Header().Set("Content-Type", "application/json")
				writer.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(writer).Encode(map[string]string{"error": "unauthorized_client"})
			})

			show := func(context.Context, login.DevicePrompt) error {
				t.Error("a code was shown")

				return nil
			}

			_, signInErr := login.SignInDevice(t.Context(), login.Settings{Issuer: server.URL, ClientID: "app"}, show, time.Now)
			if signInErr == nil || !strings.Contains(signInErr.Error(), tc.want) {
				t.Fatalf("SignInDevice() = %v, want %q", signInErr, tc.want)
			}

			if advice := strings.Join(signInErr.Advice(), " "); !strings.Contains(advice, "--no-browser") {
				t.Errorf("the advice doesn't name the other way: %q", advice)
			}
		})
	}
}

// claims returns the payload of a JWT as text.
func claims(t *testing.T, token string) string {
	t.Helper()

	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("the token is no JWT")
	}

	payload, decodeErr := base64.RawURLEncoding.DecodeString(parts[1])
	if decodeErr != nil {
		t.Fatal(decodeErr)
	}

	return string(payload)
}
