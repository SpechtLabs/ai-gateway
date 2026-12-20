package logout

import (
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// config holds the command's collaborators.
type config struct {
	sessions support.Sessions
}

// Option configures the logout command.
type Option func(*config)

// WithSessions replaces where the session is kept, which is the keychain of
// the operating system.
func WithSessions(sessions support.Sessions) Option {
	return func(config *config) { config.sessions = sessions }
}

// newConfig applies the options over the production defaults.
func newConfig(options ...Option) *config {
	resolved := &config{sessions: support.SessionStore}

	for _, option := range options {
		option(resolved)
	}

	if resolved.sessions == nil {
		resolved.sessions = support.SessionStore
	}

	return resolved
}
