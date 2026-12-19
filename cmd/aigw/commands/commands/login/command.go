// Package login implements `aigw login`, which signs a person in through the
// browser.
package login

import (
	"context"
	"fmt"
	"os/exec"
	"runtime"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/gateway"
	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// The environment variables that replace flags. The client secret has no
// flag, because flags show up in the process list.
const (
	envIssuer       = "AIGW_LOGIN_ISSUER"
	envClientID     = "AIGW_LOGIN_CLIENT_ID"
	envClientSecret = "AIGW_LOGIN_CLIENT_SECRET"
	envToken        = "AIGW_LOGIN_TOKEN"
	envGateway      = "AIGW_GATEWAY"
)

// NewCommand returns the `aigw login` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	var settings login.Settings

	cmd := &cobra.Command{
		Use:   "login [gateway]",
		Short: "Sign in through the browser",
		Long: "Sign in through the browser and keep the session in the OS keychain.\n\n" +
			"Give the address of the gateway, such as https://ai.example.com, and it says\n" +
			"where to sign in. Without an address, pass `--issuer` and `--client-id`.\n\n" +
			"The app at the issuer needs " + login.CallbackURL + " as a redirect address.\n" +
			"If the issuer needs a client secret, set " + envClientSecret + ".",
		Example: "  aigw login https://ai.example.com\n  aigw login --issuer https://login.example.com --client-id 1234",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, arguments []string) error {
			gateway := ""
			if len(arguments) > 0 {
				gateway = arguments[0]
			}

			return run(cmd, cfg, settings, gateway)
		},
	}

	cmd.Flags().StringVar(&settings.Issuer, "issuer", "", "address of the issuer ("+envIssuer+")")
	cmd.Flags().StringVar(&settings.ClientID, "client-id", "", "ID of the app at the issuer ("+envClientID+")")
	cmd.Flags().StringVar((*string)(&settings.Token), "token", "", "token to use: access, or id for tsidp ("+envToken+")")
	cmd.Flags().StringSliceVar(&settings.Scopes, "scope", nil, "scopes to request (default openid, email, profile, offline_access)")

	return cmd
}

func run(cmd *cobra.Command, cfg *config, settings login.Settings, address string) error {
	fill := func(value *string, name string) {
		if *value == "" {
			*value, _ = cfg.application.Lookup(name)
		}
	}

	fill(&settings.Issuer, envIssuer)
	fill(&settings.ClientID, envClientID)
	fill(&settings.ClientSecret, envClientSecret)
	fill((*string)(&settings.Token), envToken)
	fill(&address, envGateway)

	var found v1alpha1.Discovery

	if address != "" {
		asked, askErr := discover(cmd.Context(), address, &settings)
		if askErr != nil {
			return askErr
		}

		found = asked
	}

	if completeErr := complete(&settings); completeErr != nil {
		return completeErr
	}

	session, signInErr := login.SignIn(cmd.Context(), settings, openBrowser, time.Now)
	if signInErr != nil {
		return signInErr
	}

	store, storeErr := support.SessionStore()
	if storeErr != nil {
		return storeErr
	}

	session.Gateway, session.Dashboard = found.Gateway, found.Dashboard

	if saveErr := store.Save(session); saveErr != nil {
		return saveErr
	}

	text := "You are signed in."
	if found.Gateway != "" {
		text += "\nRun `aigw setup` to connect Claude Code and Codex to " + found.Gateway + "."
	}

	if emitErr := support.Emit(cmd, map[string]string{"issuer": settings.Issuer, "gateway": found.Gateway}, text); emitErr != nil {
		return emitErr
	}

	return nil
}

// complete fills in the defaults and refuses settings nobody can sign in
// with.
func complete(settings *login.Settings) humane.Error {
	if settings.Token == "" {
		settings.Token = login.TokenAccess
	}

	if len(settings.Scopes) == 0 {
		settings.Scopes = []string{"openid", "email", "profile", "offline_access"}
	}

	if settings.Issuer == "" || settings.ClientID == "" {
		return humane.New("The issuer or the client ID is missing.",
			"Pass the address of your gateway: `aigw login https://ai.example.com`.", "Or pass `--issuer` and `--client-id`, or set "+envIssuer+" and "+envClientID+".")
	}

	if settings.Token != login.TokenAccess && settings.Token != login.TokenID {
		return humane.New(fmt.Sprintf("The token kind %q is unknown.", settings.Token), "Use `--token access` or `--token id`.")
	}

	return nil
}

// discover asks the gateway where to sign in. Flags and variables the
// person set stay.
func discover(ctx context.Context, address string, settings *login.Settings) (v1alpha1.Discovery, humane.Error) {
	client, clientErr := gateway.New(address)
	if clientErr != nil {
		return v1alpha1.Discovery{}, clientErr
	}

	found, discoverErr := client.Discover(ctx)
	if discoverErr != nil {
		return found, discoverErr
	}

	if found.SignIn == nil {
		if settings.Issuer != "" && settings.ClientID != "" {
			return found, nil
		}

		return found, humane.New(fmt.Sprintf("%s doesn't say how to sign in.", client.Address()),
			"Ask the gateway's operator to set `auth.cli`.", "Or pass `--issuer` and `--client-id` yourself.")
	}

	if settings.Issuer == "" {
		settings.Issuer = found.SignIn.Issuer
	}

	if settings.ClientID == "" {
		settings.ClientID = found.SignIn.ClientID
	}

	if len(settings.Scopes) == 0 {
		settings.Scopes = found.SignIn.Scopes
	}

	if settings.Token == "" {
		settings.Token = login.TokenKind(found.SignIn.Token)
	}

	return found, nil
}

// openBrowser shows the address in the default browser.
func openBrowser(ctx context.Context, address string) error {
	program := "xdg-open"
	if runtime.GOOS == "darwin" {
		program = "open"
	}

	//nolint:gosec // The address comes from the issuer the user chose.
	if runErr := exec.CommandContext(ctx, program, address).Run(); runErr != nil {
		return humane.Wrap(runErr, fmt.Sprintf("%q failed.", program), "Open the address yourself.")
	}

	return nil
}
