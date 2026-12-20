package support

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/pkg/identity/login"
)

// ShowDeviceCode returns what prints the code of a sign-in on another
// device. The code stands on a line of its own, because a person reads it
// off one screen and types it into another.
func ShowDeviceCode(cmd *cobra.Command, now func() time.Time) func(ctx context.Context, prompt login.DevicePrompt) error {
	return func(_ context.Context, prompt login.DevicePrompt) error {
		var text strings.Builder

		text.WriteString("To sign in, open this address on your phone or another computer:\n\n  " + prompt.Address + "\n\n")
		text.WriteString("and type this code there:\n\n  " + prompt.Code + "\n\n")

		if prompt.Complete != "" && prompt.Complete != prompt.Address {
			text.WriteString("This address has the code in it already:\n\n  " + prompt.Complete + "\n\n")
		}

		if left := prompt.Expires.Sub(now()).Round(time.Minute); !prompt.Expires.IsZero() && left > 0 {
			fmt.Fprintf(&text, "The code works for %d minutes. ", int(left.Minutes()))
		}

		text.WriteString("Waiting for you to finish there. Ctrl-C stops.")

		Note(cmd, text.String())

		return nil
	}
}
