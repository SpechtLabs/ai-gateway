// Package commands composes the aigw command tree. root.go is the only place
// that constructs subjects and singletons; each lives in its own package
// under commands/.
package commands

import (
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/admin"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/all"
	configcmd "github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/config"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/dashboard"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/groups"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/login"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/logout"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/mcp"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/migrate"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/models"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/policy"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/run"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/serve"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/setup"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/shadow"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/status"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/token"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/usage"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/users"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/version"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/commands/commands/worker"
	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
)

// NewRoot returns the `aigw` root command with every subcommand attached.
func NewRoot(options ...Option) *cobra.Command {
	resolved := resolveDeps(options)
	application, sessions := resolved.application, resolved.sessions
	admins := support.AdminClient(sessions)

	root := support.Structural(&cobra.Command{
		Use:   "aigw",
		Short: "One endpoint for many AI providers",
		Long: "aigw is an AI gateway: one endpoint for many AI providers, with your company's\n" +
			"sign-in, budgets and data rules. This one program is for the people who use a\n" +
			"gateway and for those who run one.",
		Example: "  Sign in, connect your coding agents, and check that it worked:\n\n" +
			"    aigw login https://ai.example.com\n" +
			"    aigw setup\n" +
			"    aigw status",
		SilenceErrors: true,
		SilenceUsage:  true,
		Version:       application.Build().Version,
	})

	support.AddGlobalFlags(root)
	support.AddGroups(root)
	support.TidyHelp(root)
	root.SetFlagErrorFunc(support.FlagError)

	// The sign-in and what builds on it, for everyone who uses a gateway.
	root.AddCommand(support.InGroup(support.GroupUse, support.Everyday(
		login.NewCommand(login.WithApp(application), login.WithSessions(sessions), login.WithBrowser(resolved.browser)),
		logout.NewCommand(logout.WithSessions(sessions)),
		setup.NewCommand(setup.WithApp(application), setup.WithSessions(sessions)),
		status.NewCommand(status.WithApp(application), status.WithSessions(sessions)),
		token.NewCommand(token.WithSessions(sessions)),
		mcp.NewCommand(mcp.WithClient(admins), mcp.WithSessions(sessions), mcp.WithBrowser(resolved.browser), mcp.WithPause(resolved.pause)),
		run.NewCommand(run.WithSessions(sessions), run.WithStart(resolved.start)),
	)...)...)

	root.AddCommand(support.InGroup(support.GroupUse,
		models.NewCommand(models.WithApp(application), models.WithSessions(sessions)),
		usage.NewCommand(usage.WithApp(application), usage.WithClient(admins)),
	)...)

	root.AddCommand(support.InGroup(support.GroupOperate,
		configcmd.NewCommand(configcmd.WithApp(application)),
		dashboard.NewCommand(),
		policy.NewCommand(),
		shadow.NewCommand(shadow.WithClient(admins)),
		users.NewCommand(users.WithClient(admins)),
		groups.NewCommand(groups.WithClient(admins)),
	)...)

	root.AddCommand(support.InGroup(support.GroupRun,
		serve.NewCommand(serve.WithApp(application)),
		worker.NewCommand(worker.WithApp(application)),
		admin.NewCommand(admin.WithApp(application)),
		migrate.NewCommand(migrate.WithApp(application)),
		all.NewCommand(all.WithApp(application)),
	)...)

	root.AddCommand(support.Everyday(version.NewCommand(version.WithApp(application)))...)

	return root
}
