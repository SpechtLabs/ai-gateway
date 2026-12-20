package run

import (
	"context"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// Start runs a program in place of this one. arguments start with the name
// the person typed.
type Start func(ctx context.Context, program string, arguments, environment []string) error

// config holds the command's collaborators.
type config struct {
	sessions support.Sessions
	start    Start
}

// Option configures the run command.
type Option func(*config)

// WithSessions replaces where the session is kept, which is the keychain of
// the operating system.
func WithSessions(sessions support.Sessions) Option {
	return func(config *config) { config.sessions = sessions }
}

// WithStart replaces how the program is started.
func WithStart(start Start) Option {
	return func(config *config) { config.start = start }
}

// newConfig applies the options over the production defaults.
func newConfig(options ...Option) *config {
	resolved := &config{sessions: support.SessionStore, start: replace}

	for _, option := range options {
		option(resolved)
	}

	if resolved.sessions == nil {
		resolved.sessions = support.SessionStore
	}

	if resolved.start == nil {
		resolved.start = replace
	}

	return resolved
}
