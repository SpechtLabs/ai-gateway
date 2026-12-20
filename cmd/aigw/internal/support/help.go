package support

import (
	"strings"

	"github.com/spf13/cobra"
)

// The groups of the root's help.
const (
	// GroupUse holds what people type who use a gateway.
	GroupUse = "use"

	// GroupOperate holds what the operators of a gateway type.
	GroupOperate = "operate"

	// GroupRun holds the roles of the server.
	GroupRun = "run"
)

const (
	// everyday marks a command that reads no configuration file.
	everyday = "aigw/everyday"

	// helpWidth is where the descriptions of flags wrap, so that the help
	// reads well in a terminal of 80 columns.
	helpWidth = "80"
)

// AddGroups gives the root's help its sections.
func AddGroups(root *cobra.Command) {
	root.AddGroup(
		&cobra.Group{ID: GroupUse, Title: "Use a gateway:"},
		&cobra.Group{ID: GroupOperate, Title: "Operate a gateway:"},
		&cobra.Group{ID: GroupRun, Title: "Run a gateway:"},
	)
}

// InGroup puts commands into a section of the root's help.
func InGroup(group string, commands ...*cobra.Command) []*cobra.Command {
	for _, command := range commands {
		command.GroupID = group
	}

	return commands
}

// Everyday marks commands that read no configuration file, such as `login`.
// Their help leaves `--config` out, which only operators need.
func Everyday(commands ...*cobra.Command) []*cobra.Command {
	for _, command := range commands {
		if command.Annotations == nil {
			command.Annotations = map[string]string{}
		}

		command.Annotations[everyday] = "true"
	}

	return commands
}

// TidyHelp makes the help of every command show only the flags that
// command reads, and wraps their descriptions.
func TidyHelp(root *cobra.Command) {
	root.SetUsageTemplate(strings.ReplaceAll(root.UsageTemplate(), ".FlagUsages", ".FlagUsagesWrapped "+helpWidth))

	standard := root.HelpFunc()

	root.SetHelpFunc(func(cmd *cobra.Command, arguments []string) {
		config := root.PersistentFlags().Lookup(flagConfig)

		config.Hidden = cmd.Annotations[everyday] != ""
		defer func() { config.Hidden = false }()

		standard(cmd, arguments)
	})
}
