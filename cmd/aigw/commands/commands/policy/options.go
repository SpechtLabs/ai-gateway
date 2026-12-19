package policy

import "github.com/spf13/cobra"

// options holds the collaborators shared by every verb.
type options struct {
	sigil func() *cobra.Command
}

// Option configures the policy subject.
type Option func(*options)

// WithSigil replaces the Sigil CLI. The function returns a fresh root
// command every time.
func WithSigil(sigil func() *cobra.Command) Option {
	return func(options *options) { options.sigil = sigil }
}

// resolveOptions applies the options over the production defaults.
func resolveOptions(optionFunctions []Option) *options {
	resolved := &options{sigil: newSigil}

	for _, optionFunction := range optionFunctions {
		optionFunction(resolved)
	}

	return resolved
}
