// Package login implements `aigw login`, which signs a person in through the
// browser, or with a code on a machine that has none.
package login

import (
	"context"
	"fmt"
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
)

// flags are what the person chose.
type flags struct {
	settings  login.Settings
	noBrowser bool
	device    bool
}

// signedIn is the machine-readable result.
type signedIn struct {
	User    string `json:"user,omitempty"`
	Issuer  string `json:"issuer"`
	Gateway string `json:"gateway,omitempty"`
}

// NewCommand returns the `aigw login` command.
func NewCommand(options ...Option) *cobra.Command {
	cfg := newConfig(options...)
	chosen := &flags{}

	cmd := &cobra.Command{
		Use:   "login [gateway]",
		Short: "Sign in with your company account",
		Long: "Sign in with your company account and keep the session in the keychain of\n" +
			"your operating system.\n\n" +
			"Give the address of the gateway the first time, such as https://ai.example.com.\n" +
			"The gateway says where to sign in, and aigw remembers it: later, `aigw login`\n" +
			"alone signs you in again.\n\n" +
			"Your browser opens for the sign-in and comes back to " + login.CallbackURL + ".\n\n" +
			"On a machine without a browser, as over SSH or in a container, use `--device`:\n" +
			"aigw prints a short code and an address, and you finish the sign-in on your\n" +
			"phone or another computer. If your identity provider has no sign-in with a\n" +
			"code, `--no-browser` prints the address to open elsewhere and takes back the\n" +
			"address that browser ends on.\n\n" +
			"Where the machine has no keychain either, the session is kept in a file that\n" +
			"only you can read, and aigw says so.\n\n" +
			"For a gateway that doesn't say where to sign in, pass `--issuer`, the address\n" +
			"of your identity provider, and `--client-id`, the ID of the app registered\n" +
			"there for aigw. That app needs " + login.CallbackURL + " as a redirect\n" +
			"address. If the identity provider needs a client secret, set\n" +
			envClientSecret + ".",
		Example: "  aigw login https://ai.example.com\n" +
			"  aigw login\n" +
			"  aigw login https://ai.example.com --device\n" +
			"  aigw login https://ai.example.com --no-browser\n" +
			"  aigw login --issuer https://login.example.com --client-id 1234",
		Args: support.Args(0, 1, "the address of a gateway"),
		RunE: func(cmd *cobra.Command, arguments []string) error {
			address := ""
			if len(arguments) > 0 {
				address = arguments[0]
			}

			return run(cmd, cfg, chosen, address)
		},
	}

	cmd.Flags().StringVar(&chosen.settings.Issuer, "issuer", "", "address of your identity provider, the issuer of the tokens ("+envIssuer+")")
	cmd.Flags().StringVar(&chosen.settings.ClientID, "client-id", "", "ID of the app registered for aigw at the identity provider ("+envClientID+")")
	cmd.Flags().StringVar((*string)(&chosen.settings.Token), "token", "", "which of the identity provider's tokens the gateway gets: access, or id ("+envToken+")")
	cmd.Flags().StringSliceVar(&chosen.settings.Scopes, "scope", nil, "scopes to request (default openid, email, profile, offline_access)")
	cmd.Flags().BoolVar(&chosen.device, "device", false, "sign in with a code on another device, for a machine without a browser")
	cmd.Flags().BoolVar(&chosen.noBrowser, "no-browser", false, "print the address and open no browser, where --device isn't offered")

	_ = cmd.RegisterFlagCompletionFunc("token", cobra.FixedCompletions([]string{string(login.TokenAccess), string(login.TokenID)}, cobra.ShellCompDirectiveNoFileComp))

	return cmd
}

func run(cmd *cobra.Command, cfg *config, chosen *flags, address string) error {
	if chosen.device && chosen.noBrowser {
		return support.Usage("`--device` and `--no-browser` are two ways to sign in without a browser on this machine.",
			"Pass `--device` alone. If your identity provider has no sign-in with a code, pass `--no-browser` alone.")
	}

	store, storeErr := cfg.sessions()
	if storeErr != nil {
		return storeErr
	}

	settings := chosen.settings

	fill := func(value *string, name string) {
		if *value == "" {
			*value, _ = cfg.application.Lookup(name)
		}
	}

	fill(&settings.Issuer, envIssuer)
	fill(&settings.ClientID, envClientID)
	fill(&settings.ClientSecret, envClientSecret)
	fill((*string)(&settings.Token), envToken)

	found, findErr := find(cmd.Context(), cfg, store, address, &settings)
	if findErr != nil {
		return findErr
	}

	if completeErr := complete(&settings); completeErr != nil {
		return completeErr
	}

	session, signInErr := signIn(cmd, cfg, chosen, settings)
	if signInErr != nil {
		return signInErr
	}

	session.Gateway, session.Dashboard = found.Gateway, found.Dashboard

	if saveErr := store.Save(session); saveErr != nil {
		return saveErr
	}

	if path, inFile := store.File(); inFile {
		support.Note(cmd, "This machine has no keychain, so your session is kept in "+path+", which only you can read.\n"+
			"Whoever gets that file can use the gateway as you. `aigw logout` deletes it.")
	}

	result := signedIn{User: support.Identify(session.Token).Name, Issuer: settings.Issuer, Gateway: found.Gateway}

	if emitErr := support.Emit(cmd, result, describe(result)); emitErr != nil {
		return emitErr
	}

	return nil
}

// signIn runs the sign-in the person chose: with a code on another device,
// or through the browser.
func signIn(cmd *cobra.Command, cfg *config, chosen *flags, settings login.Settings) (*login.Session, humane.Error) {
	if chosen.device {
		return login.SignInDevice(cmd.Context(), settings, support.ShowDeviceCode(cmd, time.Now), time.Now)
	}

	browser := support.Browser{Open: cfg.browser, Skip: chosen.noBrowser, Callback: login.CallbackURL}

	return login.SignIn(cmd.Context(), settings, browser.Show(cmd), time.Now)
}

// describe says who signed in and what to do next.
func describe(result signedIn) string {
	text := "You are signed in."
	if result.User != "" {
		text = "You are signed in as " + result.User + "."
	}

	if result.Gateway == "" {
		return text + "\nRun `aigw setup --gateway <address>` to connect " + programs() + " to your gateway."
	}

	return text + "\nRun `aigw setup` to connect " + programs() + " to " + result.Gateway + "."
}

// programs names what `aigw setup` connects.
func programs() string {
	return "your coding agents"
}

// find asks the gateway where to sign in. Without an address it asks the
// gateway of the last sign-in, unless the person named an issuer.
func find(ctx context.Context, cfg *config, store *login.Store, address string, settings *login.Settings) (v1alpha1.Discovery, humane.Error) {
	// With an issuer and no address, the person wants that issuer and no
	// gateway's answer.
	named := settings.Issuer != "" && settings.ClientID != ""
	if address == "" && named {
		return v1alpha1.Discovery{}, nil
	}

	client, clientErr := support.Gateway(address, cfg.application.Lookup, store)
	if clientErr != nil || client == nil {
		return v1alpha1.Discovery{}, clientErr
	}

	return discover(ctx, client, settings)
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
		return support.Usage("aigw doesn't know where to sign in.",
			"Pass the address of your gateway: `aigw login https://ai.example.com`. Your admin or the gateway's web UI has it.",
			"Or pass `--issuer` and `--client-id`, or set "+envIssuer+" and "+envClientID+".")
	}

	if settings.Token != login.TokenAccess && settings.Token != login.TokenID {
		return support.Usage(fmt.Sprintf("The token kind %q is unknown.", settings.Token), "Use `--token access` or `--token id`.")
	}

	return nil
}

// discover asks the gateway where to sign in. Flags and variables the
// person set stay.
func discover(ctx context.Context, client *gateway.Client, settings *login.Settings) (v1alpha1.Discovery, humane.Error) {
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
