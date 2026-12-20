package commands

import (
	"context"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/run"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/internal/app"
)

// deps holds what the root command hands to its subcommands.
type deps struct {
	application *app.App
	sessions    support.Sessions
	browser     func(ctx context.Context, address string) error
	start       run.Start
}

// Option configures the root command.
type Option func(*deps)

// WithApp injects the wired application.
func WithApp(application *app.App) Option {
	return func(deps *deps) { deps.application = application }
}

// WithSessions replaces where `aigw login` keeps the session, which is the
// keychain of the operating system.
func WithSessions(sessions support.Sessions) Option {
	return func(deps *deps) { deps.sessions = sessions }
}

// WithBrowser replaces how `aigw login` opens an address in the browser.
func WithBrowser(browser func(ctx context.Context, address string) error) Option {
	return func(deps *deps) { deps.browser = browser }
}

// WithStart replaces how `aigw run` starts a program.
func WithStart(start run.Start) Option {
	return func(deps *deps) { deps.start = start }
}

// resolveDeps applies the options over the production defaults.
func resolveDeps(options []Option) *deps {
	resolved := &deps{sessions: support.SessionStore}

	for _, option := range options {
		option(resolved)
	}

	if resolved.application == nil {
		resolved.application = app.New()
	}

	return resolved
}
