package login

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	humane "github.com/sierrasoftworks/humane-errors-go"
	"golang.org/x/oauth2"
)

// deviceTimeout is how long a person may take with a code, if the issuer
// doesn't say when the code ends.
const deviceTimeout = 15 * time.Minute

// DevicePrompt is what a person needs to sign in on another device.
type DevicePrompt struct {
	// Address is the page to open, on any device with a browser.
	Address string

	// Code is what to type into that page.
	Code string

	// Complete is the address with the code in it, for a link or a QR
	// code. Not every issuer has one.
	Complete string

	// Expires is when the code ends.
	Expires time.Time
}

// SignInDevice signs a person in on a machine without a browser, as RFC
// 8628 describes: show gets a short code and an address, the person opens
// the address on a phone or another computer and types the code, and this
// call waits for the issuer to say that they did. Nothing has to reach this
// machine from outside, which a browser sign-in over SSH can't do.
func SignInDevice(ctx context.Context, settings Settings, show func(ctx context.Context, prompt DevicePrompt) error, now func() time.Time) (*Session, humane.Error) {
	ctx, cancel := context.WithTimeout(issuerContext(ctx), deviceTimeout)
	defer cancel()

	provider, discoverErr := oidc.NewProvider(ctx, settings.Issuer)
	if discoverErr != nil {
		return nil, humane.Wrap(discoverErr, fmt.Sprintf("The issuer %q can't be reached.", settings.Issuer), "Check the address, and that your VPN or Tailscale is connected.")
	}

	if provider.Endpoint().DeviceAuthURL == "" {
		return nil, humane.New(fmt.Sprintf("Your identity provider, %s, has no sign-in with a code.", settings.Issuer),
			"Use `aigw login --no-browser`: it prints an address to open on another machine, and takes the address that browser ends on.",
			"Or sign in on a machine with a browser.")
	}

	app := oauth2.Config{ClientID: settings.ClientID, ClientSecret: settings.ClientSecret, Endpoint: provider.Endpoint(), Scopes: settings.Scopes}

	code, codeErr := app.DeviceAuth(ctx)
	if codeErr != nil {
		return nil, humane.Wrap(codeErr, "Your identity provider didn't hand out a code to sign in with.",
			fmt.Sprintf("Ask the gateway's operator to allow the device code flow for the app %q there.", settings.ClientID),
			"Until then, use `aigw login --no-browser`.")
	}

	prompt := DevicePrompt{Address: code.VerificationURI, Code: code.UserCode, Complete: code.VerificationURIComplete, Expires: code.Expiry}
	if showErr := show(ctx, prompt); showErr != nil {
		return nil, humane.Wrap(showErr, "The code to sign in with could not be shown.", "Check that the terminal is open.")
	}

	token, waitErr := app.DeviceAccessToken(ctx, code)
	if waitErr != nil {
		return nil, deviceFailed(waitErr)
	}

	session := &Session{Settings: settings, TokenURL: provider.Endpoint().TokenURL}

	return session, session.take(token, now())
}

// deviceFailed says why waiting for the person ended without a token.
func deviceFailed(waitErr error) humane.Error {
	again := "Run `aigw login --device` again."

	refusal, isRefusal := errors.AsType[*oauth2.RetrieveError](waitErr)

	switch {
	case isRefusal && refusal.ErrorCode == "access_denied":
		return humane.New("The sign-in was refused on the other device.", again, "If you may not use the gateway, ask its operator for access.")
	case isRefusal && refusal.ErrorCode == "expired_token", errors.Is(waitErr, context.DeadlineExceeded):
		return humane.New("The code ran out before anyone signed in with it.", again)
	case errors.Is(waitErr, context.Canceled):
		return humane.Wrap(waitErr, "The sign-in was stopped.", again)
	default:
		return humane.Wrap(waitErr, "The issuer didn't hand out a token.", again, "Check the client ID and the client secret.")
	}
}
