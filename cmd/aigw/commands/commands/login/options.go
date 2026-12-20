package login

import (
	"context"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
)

// config holds the command's collaborators.
type config struct {
	application *app.App
	sessions    support.Sessions
	browser     func(ctx context.Context, address string) error
}

// Option configures the login command.
type Option func(*config)

// WithApp injects the wired application.
func WithApp(application *app.App) Option {
	return func(config *config) { config.application = application }
}

// WithSessions replaces where the session is kept, which is the keychain of
// the operating system.
func WithSessions(sessions support.Sessions) Option {
	return func(config *config) { config.sessions = sessions }
}

// WithBrowser replaces how an address is opened in the browser.
func WithBrowser(browser func(ctx context.Context, address string) error) Option {
	return func(config *config) { config.browser = browser }
}

// newConfig applies the options over the production defaults.
func newConfig(options ...Option) *config {
	resolved := &config{sessions: support.SessionStore}

	for _, option := range options {
		option(resolved)
	}

	if resolved.application == nil {
		resolved.application = app.New()
	}

	if resolved.sessions == nil {
		resolved.sessions = support.SessionStore
	}

	if resolved.browser == nil {
		resolved.browser = support.OpenBrowser
	}

	return resolved
}
