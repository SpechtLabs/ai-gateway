package policy

import (
	"fmt"
	"os"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"

	"github.com/spechtlabs/ai-gateway/cmd/aigw/internal/support"
	"github.com/spechtlabs/ai-gateway/pkg/guard/policy"
)

// packed is the machine-readable result.
type packed struct {
	File    string   `json:"file"`
	Version string   `json:"version"`
	Kinds   []string `json:"kinds"`
}

func newPackCommand() *cobra.Command {
	var out string

	cmd := &cobra.Command{
		Use:   "pack <directory>",
		Short: "Pack a directory of policies into the zip file a gateway reads",
		Long: "Compile every policy of a directory, and write them as one zip file for the\n" +
			"setting `policies`. The same policies always give the same file. Tests and\n" +
			"everything that is no `.sigil` file stay out. A tree in which any kind doesn't\n" +
			"compile is not packed.",
		Example: "  aigw policy pack policies\n  aigw policy pack policies --out build/policies.zip",
		Args:    support.Args(1, 1, "the directory with the policies"),
		RunE:    func(cmd *cobra.Command, args []string) error { return runPack(cmd, args[0], out) },
	}

	cmd.Flags().StringVar(&out, "out", "policies.zip", "the file to write")

	return cmd
}

func runPack(cmd *cobra.Command, directory, out string) error {
	set, compileErr := policy.Open(directory)
	if compileErr != nil {
		return compileErr
	}

	content, packErr := policy.Pack(directory)
	if packErr != nil {
		return packErr
	}

	if writeErr := os.WriteFile(out, content, 0o600); writeErr != nil { //nolint:mnd // Only the person who packs has to read the file.
		return humane.Wrap(writeErr, fmt.Sprintf("The file %q can't be written.", out), "Check the directory and its permissions, or name another file with `--out`.")
	}

	result := packed{File: out, Version: set.Version(), Kinds: set.Kinds()}

	return support.Emit(cmd, result, fmt.Sprintf("Wrote %s, version %s, with policies of %s.", result.File, result.Version, strings.Join(result.Kinds, ", ")))
}
