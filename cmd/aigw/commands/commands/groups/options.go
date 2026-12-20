package groups

import (
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// options holds the collaborators shared by every verb.
type options struct {
	client support.AdminClients
}

// Option configures the groups subject.
type Option func(*options)

// WithClient replaces how the admin API is found.
func WithClient(client support.AdminClients) Option {
	return func(options *options) { options.client = client }
}

// resolveOptions applies the options over the production defaults.
func resolveOptions(optionFunctions []Option) *options {
	resolved := &options{client: support.AdminClient(support.SessionStore)}

	for _, optionFunction := range optionFunctions {
		optionFunction(resolved)
	}

	return resolved
}
