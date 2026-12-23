package mcp

import (
	"context"
	"time"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// options holds the collaborators shared by every verb.
type options struct {
	client   support.AdminClients
	sessions support.Sessions
	browser  func(ctx context.Context, address string) error
	pause    time.Duration
}

// Option configures the mcp subject.
type Option func(*options)

// WithClient replaces how the admin API is found.
func WithClient(client support.AdminClients) Option {
	return func(options *options) { options.client = client }
}

// WithSessions replaces where the sign-in at the gateway is kept.
func WithSessions(sessions support.Sessions) Option {
	return func(options *options) { options.sessions = sessions }
}

// WithBrowser replaces how an address is opened in the browser.
func WithBrowser(browser func(ctx context.Context, address string) error) Option {
	return func(options *options) { options.browser = browser }
}

// WithPause sets how often `aigw mcp connect` asks whether the person has
// finished in the browser.
func WithPause(pause time.Duration) Option {
	return func(options *options) { options.pause = pause }
}

// resolveOptions applies the options over the production defaults.
func resolveOptions(optionFunctions []Option) *options {
	resolved := &options{sessions: support.SessionStore, pause: 2 * time.Second}

	for _, optionFunction := range optionFunctions {
		optionFunction(resolved)
	}

	if resolved.client == nil {
		resolved.client = support.AdminClient(resolved.sessions)
	}

	if resolved.browser == nil {
		resolved.browser = support.OpenBrowser
	}

	return resolved
}
