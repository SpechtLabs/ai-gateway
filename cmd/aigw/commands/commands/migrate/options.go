package migrate

import "github.com/spechtlabs/ai-gateway/internal/app"

// config holds the command's collaborators.
type config struct {
	application *app.App
}

// Option configures the migrate command.
type Option func(*config)

// WithApp injects the wired application.
func WithApp(application *app.App) Option {
	return func(config *config) { config.application = application }
}

// newConfig applies the options over the production defaults.
func newConfig(options ...Option) *config {
	resolved := &config{}

	for _, option := range options {
		option(resolved)
	}

	if resolved.application == nil {
		resolved.application = app.New()
	}

	return resolved
}
