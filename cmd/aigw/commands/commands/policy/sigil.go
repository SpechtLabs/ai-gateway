package policy

import (
	"slices"
	"strings"

	"github.com/spechtlabs/sigil/cmd/sigil/command"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
)

// displayName is what help and errors of the Sigil CLI call the command.
const displayName = "aigw policy"

// newSigil returns the Sigil CLI with the gateway's kinds.
func newSigil() *cobra.Command {
	root := command.NewCommand(
		command.WithKind(policy.GatewayRequest), command.WithKind(policy.SecretFinding), command.WithKind(policy.GatewayTool),
		command.WithKind(policy.GatewayAccess), command.WithKind(policy.GatewayModel), command.WithKind(policy.GatewayTranslation),
		command.WithKind(policy.GatewayServerRoute), command.WithKind(policy.GatewayBudget),
	)
	root.Annotations = map[string]string{cobra.CommandDisplayNameAnnotation: displayName}

	for _, verb := range root.Commands() {
		verb.Long = renamed(verb.Long)
		verb.Example = renamed(verb.Example)
	}

	return root
}

// renamed makes a help text of the Sigil CLI speak of the commands as a
// person types them here: `aigw policy eval` for `sigil eval`.
func renamed(text string) string {
	for _, verb := range []string{"check", "eval", "explain", "test"} {
		text = strings.ReplaceAll(text, "sigil "+verb, displayName+" "+verb)
	}

	return strings.ReplaceAll(text, "The stock sigil binary", "Sigil's own binary")
}

// newVerb returns a command that hands everything to a verb of the Sigil
// CLI, which parses its own flags. The flags of aigw don't apply to it:
// `--config` is Sigil's configuration file and `--output` its format.
func newVerb(opts *options, verb *cobra.Command) *cobra.Command {
	verb.DisableFlagParsing = true
	verb.Args = cobra.ArbitraryArgs
	verb.RunE = func(cmd *cobra.Command, args []string) error { return runSigil(cmd, opts, args) }

	return verb
}

// runSigil runs the verb with the same name.
func runSigil(cmd *cobra.Command, opts *options, args []string) error {
	sigil := opts.sigil()
	sigil.SetArgs(slices.Concat([]string{cmd.Name()}, args))
	sigil.SetIn(cmd.InOrStdin())
	sigil.SetOut(cmd.OutOrStdout())
	sigil.SetErr(cmd.ErrOrStderr())

	return sigil.ExecuteContext(cmd.Context())
}
