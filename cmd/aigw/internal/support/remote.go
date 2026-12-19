package support

import (
	"cmp"
	"context"
	"os"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
)

const (
	flagAddress = "address"

	envAddress = "AIGW_ADMIN_URL"
	envToken   = "AIGW_TOKEN"
)

// AddAddressFlag adds the flag for commands that talk to the admin role.
func AddAddressFlag(cmd *cobra.Command) {
	cmd.PersistentFlags().String(flagAddress, "", "address of the admin role ("+envAddress+")")
}

// AdminClient returns a client that signs in as the person who ran
// `aigw login`, or with the token of a pipeline.
func AdminClient(cmd *cobra.Command) (*admin.Client, humane.Error) {
	address := cmp.Or(cmd.Flag(flagAddress).Value.String(), os.Getenv(envAddress))
	if address == "" && os.Getenv(envToken) == "" {
		// A sign-in at a gateway remembers where its admin role is. A
		// pipeline with a token of its own has no such session.
		if store, storeErr := SessionStore(); storeErr == nil {
			_, address, _ = store.Addresses()
		}
	}

	if address == "" {
		return nil, humane.New("The address of the admin role is missing.",
			"Sign in with `aigw login https://ai.example.com`, which remembers it.", "Or pass `--address https://admin.example.com`, or set "+envAddress+".")
	}

	return admin.New(address, func(ctx context.Context) (string, humane.Error) {
		if token := os.Getenv(envToken); token != "" {
			return token, nil
		}

		store, storeErr := SessionStore()
		if storeErr != nil {
			return "", storeErr
		}

		return store.Fresh(ctx)
	}), nil
}
