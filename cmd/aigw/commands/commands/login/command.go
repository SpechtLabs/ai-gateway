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

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// The environment variables that replace flags. The client secret has no
// flag, because flags show up in the process list.
const (
	envIssuer       = "AIGW_LOGIN_ISSUER"
	envClientID     = "AIGW_LOGIN_CLIENT_ID"
	envClientSecret = "AIGW_LOGIN_CLIENT_SECRET"
	envToken        = "AIGW_LOGIN_TOKEN"
)

// NewCommand returns the `aigw login` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)

	var settings login.Settings

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Sign in through the browser",
		Long: "Sign in through the browser and keep the session in the OS keychain.\n\n" +
			"Register " + login.CallbackURL + " as a redirect address of the app. If the\n" +
			"issuer needs a client secret, set " + envClientSecret + ".",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return run(cmd, cfg, settings)
		},
	}

	cmd.Flags().StringVar(&settings.Issuer, "issuer", "", "address of the issuer ("+envIssuer+")")
	cmd.Flags().StringVar(&settings.ClientID, "client-id", "", "ID of the app at the issuer ("+envClientID+")")
	cmd.Flags().StringVar((*string)(&settings.Token), "token", "", "token to use: access, or id for tsidp ("+envToken+")")
	cmd.Flags().StringSliceVar(&settings.Scopes, "scope", []string{"openid", "email", "profile", "offline_access"}, "scopes to request")

	return cmd
}

func run(cmd *cobra.Command, cfg *config, settings login.Settings) error {
	fill := func(value *string, name string) {
		if *value == "" {
			*value, _ = cfg.application.Lookup(name)
		}
	}

	fill(&settings.Issuer, envIssuer)
	fill(&settings.ClientID, envClientID)
	fill(&settings.ClientSecret, envClientSecret)
	fill((*string)(&settings.Token), envToken)

	if settings.Token == "" {
		settings.Token = login.TokenAccess
	}

	if settings.Issuer == "" || settings.ClientID == "" {
		return humane.New("The issuer or the client ID is missing.", "Pass `--issuer` and `--client-id`, or set "+envIssuer+" and "+envClientID+".")
	}

	if settings.Token != login.TokenAccess && settings.Token != login.TokenID {
		return humane.New(fmt.Sprintf("The token kind %q is unknown.", settings.Token), "Use `--token access` or `--token id`.")
	}

	session, signInErr := login.SignIn(cmd.Context(), settings, openBrowser, time.Now)
	if signInErr != nil {
		return signInErr
	}

	store, storeErr := support.SessionStore()
	if storeErr != nil {
		return storeErr
	}

	if saveErr := store.Save(session); saveErr != nil {
		return saveErr
	}

	if emitErr := support.Emit(cmd, map[string]string{"issuer": settings.Issuer}, "You are signed in."); emitErr != nil {
		return emitErr
	}

	return nil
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
