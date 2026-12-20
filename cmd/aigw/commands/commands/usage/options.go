package usage

import (
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
)

// options holds the collaborators shared by every verb.
type options struct {
	application *app.App
	client      support.AdminClients
}

// Option configures the usage subject.
type Option func(*options)

// WithApp injects the wired application.
func WithApp(application *app.App) Option {
	return func(options *options) { options.application = application }
}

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

	if resolved.application == nil {
		resolved.application = app.New()
	}

	return resolved
}
