package shadow

import (
	"github.com/spf13/cobra"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/client/admin"
)

// options holds the collaborators shared by every verb.
type options struct {
	client func(cmd *cobra.Command) (*admin.Client, humane.Error)
}

// Option configures the shadow subject.
type Option func(*options)

// WithClient replaces how the admin API is found.
func WithClient(client func(cmd *cobra.Command) (*admin.Client, humane.Error)) Option {
	return func(options *options) { options.client = client }
}

// resolveOptions applies the options over the production defaults.
func resolveOptions(optionFunctions []Option) *options {
	resolved := &options{client: support.AdminClient}

	for _, optionFunction := range optionFunctions {
		optionFunction(resolved)
	}

	return resolved
}
