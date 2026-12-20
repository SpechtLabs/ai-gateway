// Package login signs a person in on the command line and hands out fresh
// tokens for tools such as Codex.
//
//	login.go        the browser sign-in
//	device.go       the sign-in with a code, for a machine without a browser
//	session.go      keeps the sign-in in the OS keychain and refreshes it
//	sessionfile.go  keeps it in a file where there is no keychain
//	probe_*.go      finds out whether there is a keychain
package login

import (
	"context"
	"crypto/rand"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"golang.org/x/oauth2"
)

const (
	// CallbackURL is the redirect address to register at the issuer.
	CallbackURL = "http://localhost:8765/callback"

	callbackAddress = "127.0.0.1:8765"

	// signInTimeout is how long a person may take in the browser.
	signInTimeout = 5 * time.Minute

	// requestTimeout bounds every request to the issuer.
	requestTimeout = 15 * time.Second
)

// TokenKind says which of the issuer's tokens the gateway gets.
type TokenKind string

// The kinds of token.
const (
	// TokenAccess is the access token, for issuers such as Entra that make
	// it a JWT for the gateway.
	TokenAccess TokenKind = "access"

	// TokenID is the ID token, for issuers such as tsidp whose access token
	// is not a JWT.
	TokenID TokenKind = "id"
)

// Settings describe the app at the issuer.
type Settings struct {
	// Issuer is the issuer's address.
	Issuer string `json:"issuer"`

	// ClientID is the app's ID.
	ClientID string `json:"clientId"`

	// ClientSecret is only needed when the issuer insists, as tsidp does.
	ClientSecret string `json:"clientSecret,omitempty"`

	// Scopes are requested at sign-in.
	Scopes []string `json:"scopes"`

	// Token says which token to use.
	Token TokenKind `json:"token"`
}

// SignIn opens the browser and waits until the person has signed in.
func SignIn(ctx context.Context, settings Settings, openBrowser func(ctx context.Context, address string) error, now func() time.Time) (*Session, humane.Error) {
	ctx, cancel := context.WithTimeout(issuerContext(ctx), signInTimeout)
	defer cancel()

	provider, discoverErr := oidc.NewProvider(ctx, settings.Issuer)
	if discoverErr != nil {
		return nil, humane.Wrap(discoverErr, fmt.Sprintf("The issuer %q can't be reached.", settings.Issuer), "Check the address, and that your VPN or Tailscale is connected.")
	}

	app := oauth2.Config{ClientID: settings.ClientID, ClientSecret: settings.ClientSecret, Endpoint: provider.Endpoint(), RedirectURL: CallbackURL, Scopes: settings.Scopes}
	state, verifier := rand.Text(), oauth2.GenerateVerifier()

	codes := make(chan url.Values, 1)

	stop, listenErr := receive(ctx, codes)
	if listenErr != nil {
		return nil, listenErr
	}
	defer stop()

	address := app.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.AccessTypeOffline)
	if openErr := openBrowser(ctx, address); openErr != nil {
		return nil, humane.Wrap(openErr, "The browser could not be opened.", "Open this address yourself: "+address)
	}

	var answer url.Values
	select {
	case answer = <-codes:
	case <-ctx.Done():
		return nil, humane.Wrap(ctx.Err(), "Nobody signed in.", "Run `aigw login` again and finish in the browser.")
	}

	if answer.Get("state") != state || answer.Get("code") == "" {
		return nil, humane.New(fmt.Sprintf("The issuer refused the sign-in: %s %s", answer.Get("error"), answer.Get("error_description")),
			"Check that "+CallbackURL+" is a redirect address of the app.")
	}

	token, exchangeErr := app.Exchange(ctx, answer.Get("code"), oauth2.VerifierOption(verifier))
	if exchangeErr != nil {
		return nil, humane.Wrap(exchangeErr, "The issuer didn't hand out a token.", "Check the client ID and the client secret.")
	}

	session := &Session{Settings: settings, TokenURL: provider.Endpoint().TokenURL}

	return session, session.take(token, now())
}

// receive listens for the browser's return.
func receive(ctx context.Context, codes chan<- url.Values) (func(), humane.Error) {
	listener, listenErr := (&net.ListenConfig{}).Listen(ctx, "tcp", callbackAddress)
	if listenErr != nil {
		return nil, humane.Wrap(listenErr, "The browser's answer can't be received on "+callbackAddress+".", "Check that nothing else uses the port.")
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(writer http.ResponseWriter, request *http.Request) {
		select {
		case codes <- request.URL.Query():
		default:
		}

		_, _ = fmt.Fprintln(writer, "You can close this window and go back to the terminal.")
	})

	server := &http.Server{Handler: mux, ReadHeaderTimeout: requestTimeout}

	go func() { _ = server.Serve(listener) }()

	return func() {
		shutdownCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Second)
		defer cancel()

		_ = server.Shutdown(shutdownCtx)
	}, nil
}

// issuerContext bounds every request the OIDC and OAuth libraries make.
func issuerContext(ctx context.Context) context.Context {
	return oidc.ClientContext(ctx, &http.Client{Timeout: requestTimeout})
}
