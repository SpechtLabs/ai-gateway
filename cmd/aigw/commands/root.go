// Package commands composes the aigw command tree. root.go is the only place
// that constructs subjects and singletons; each lives in its own package
// under commands/.
package commands

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/admin"
	configcmd "github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/config"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/dashboard"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/login"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/logout"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/migrate"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/models"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/policy"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/serve"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/setup"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/shadow"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/token"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/usage"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/version"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/worker"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewRoot returns the `aigw` root command with every subcommand attached.
func NewRoot(options ...Option) *cobra.Command {
	application := resolveDeps(options).application

	root := support.Structural(&cobra.Command{
		Use:           "aigw",
		Short:         "One endpoint for many AI providers",
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       application.Build().Version,
	})

	support.AddGlobalFlags(root)

	root.AddCommand(
		serve.NewCommand(serve.WithApp(application)),
		worker.NewCommand(worker.WithApp(application)),
		admin.NewCommand(admin.WithApp(application)),
		migrate.NewCommand(migrate.WithApp(application)),
		models.NewCommand(models.WithApp(application)),
		policy.NewCommand(),
		shadow.NewCommand(),
		usage.NewCommand(usage.WithApp(application)),
		configcmd.NewCommand(configcmd.WithApp(application)),
		dashboard.NewCommand(),
		login.NewCommand(login.WithApp(application)),
		logout.NewCommand(),
		setup.NewCommand(setup.WithApp(application)),
		token.NewCommand(),
		version.NewCommand(version.WithApp(application)),
	)

	return root
}
