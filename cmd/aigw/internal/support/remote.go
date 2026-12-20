package support

import (
	"context"
	"os"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
	"github.com/spechtlabs/ai-gateway/pkg/client/gateway"
)

const (
	flagAddress = "address"

	envAddress = "AIGW_ADMIN_URL"
	envToken   = "AIGW_TOKEN"
)

// AdminClients returns a client for the admin API for a command.
type AdminClients func(cmd *cobra.Command) (*admin.Client, humane.Error)

// AddAddressFlag adds the flag for commands that talk to the admin API.
func AddAddressFlag(cmd *cobra.Command) {
	cmd.PersistentFlags().String(flagAddress, "", "address of the gateway's web UI and admin API, if not the one you signed in for ("+envAddress+")")
}

// AdminClient returns how commands reach the admin API: as the person who
// ran `aigw login`, or with the token of a pipeline in AIGW_TOKEN.
func AdminClient(sessions Sessions) AdminClients {
	return func(cmd *cobra.Command) (*admin.Client, humane.Error) {
		address, addressErr := adminAddress(cmd, sessions)
		if addressErr != nil {
			return nil, addressErr
		}

		return admin.New(address, func(ctx context.Context) (string, humane.Error) {
			if token := os.Getenv(envToken); token != "" {
				return token, nil
			}

			store, storeErr := sessions()
			if storeErr != nil {
				return "", storeErr
			}

			return store.Fresh(ctx)
		}), nil
	}
}

// adminAddress finds the admin API: the flag, the variable, or what the
// sign-in remembers. A pipeline with a token of its own has no session.
func adminAddress(cmd *cobra.Command, sessions Sessions) (string, humane.Error) {
	address := cmd.Flag(flagAddress).Value.String()
	if address == "" {
		address = os.Getenv(envAddress)
	}

	if address == "" && os.Getenv(envToken) == "" {
		if store, storeErr := sessions(); storeErr == nil {
			remembered, dashboard, sessionErr := store.Addresses()
			if sessionErr != nil {
				return "", sessionErr
			}

			address = dashboard

			// A gateway that names no other address serves both at one.
			if address == "" {
				address = remembered
			}
		}
	}

	if address == "" {
		return "", humane.New("aigw doesn't know which gateway to ask.",
			"Sign in with the address of your gateway, which remembers it: `aigw login https://ai.example.com`.",
			"Or pass `--address https://ai.example.com`, or set "+envAddress+".")
	}

	// The same rules as for a gateway: no scheme means HTTPS.
	client, clientErr := gateway.New(address)
	if clientErr != nil {
		return "", clientErr
	}

	return client.Address(), nil
}
