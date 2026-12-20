package models

import (
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
)

// options holds the collaborators shared by every verb.
type options struct {
	application *app.App
	sessions    support.Sessions
}

// Option configures the models subject.
type Option func(*options)

// WithApp injects the wired application.
func WithApp(application *app.App) Option {
	return func(options *options) { options.application = application }
}

// WithSessions replaces where the session is kept, which is the keychain of
// the operating system.
func WithSessions(sessions support.Sessions) Option {
	return func(options *options) { options.sessions = sessions }
}

// resolveOptions applies the options over the production defaults.
func resolveOptions(optionFunctions []Option) *options {
	resolved := &options{sessions: support.SessionStore}

	for _, optionFunction := range optionFunctions {
		optionFunction(resolved)
	}

	if resolved.application == nil {
		resolved.application = app.New()
	}

	return resolved
}
