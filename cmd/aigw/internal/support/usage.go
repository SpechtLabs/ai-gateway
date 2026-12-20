package support

import (
	"errors"
	"fmt"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
)

// closeEnough is how many letters may differ for a suggestion.
const closeEnough = 2

// usageError is an error about how a command was typed. Nothing ran.
type usageError struct {
	problem string
	advice  []string
}

var _ humane.Error = (*usageError)(nil)

// Error implements humane.Error.
func (problem *usageError) Error() string { return problem.problem }

// Advice implements humane.Error.
func (problem *usageError) Advice() []string { return problem.advice }

// Cause implements humane.Error. How a command was typed has no cause.
func (*usageError) Cause() error { return nil } //nolint:golint-sl,nolintlint // humane.Error has this signature.

// Display implements humane.Error.
func (problem *usageError) Display() string {
	return humane.New(problem.problem, problem.advice...).Display()
}

// Usage returns an error about how a command was typed: an unknown flag, a
// missing argument, a value no flag takes. The process ends with ExitUsage.
func Usage(problem string, advice ...string) humane.Error {
	return &usageError{problem: problem, advice: advice}
}

// IsUsage reports whether an error is about how a command was typed.
func IsUsage(err error) bool {
	_, isUsage := errors.AsType[*usageError](err)

	return isUsage
}

// NoArgs refuses arguments, for a command that takes none.
func NoArgs(cmd *cobra.Command, arguments []string) error { //nolint:golint-sl,nolintlint // cobra.PositionalArgs has this signature.
	if len(arguments) == 0 {
		return nil
	}

	return Usage(fmt.Sprintf("`%s` takes no argument, and got %q.", cmd.CommandPath(), arguments[0]), seeHelp(cmd)...)
}

// Args returns a validator for a command that takes between least and most
// arguments. what names the argument in a sentence, such as "a model".
func Args(least, most int, what string) cobra.PositionalArgs {
	return func(cmd *cobra.Command, arguments []string) error {
		switch {
		case len(arguments) < least:
			return Usage(fmt.Sprintf("`%s` needs %s.", cmd.CommandPath(), what), seeHelp(cmd)...)
		case len(arguments) > most:
			return Usage(fmt.Sprintf("`%s` takes %s and nothing else, and got %q too.", cmd.CommandPath(), what, arguments[most]), seeHelp(cmd)...)
		default:
			return nil
		}
	}
}

// FlagError makes what cobra says about a flag an error with advice. An
// unknown flag gets the nearest one the command has.
func FlagError(cmd *cobra.Command, flagErr error) error { //nolint:golint-sl,nolintlint // cobra's SetFlagErrorFunc has this signature.
	advice := seeHelp(cmd)

	if typed, isUnknown := strings.CutPrefix(flagErr.Error(), "unknown flag: --"); isUnknown {
		if nearest := nearestFlag(cmd, typed); nearest != "" {
			advice = append([]string{"Did you mean `--" + nearest + "`?"}, advice...)
		}

		return Usage(fmt.Sprintf("`%s` has no flag `--%s`.", cmd.CommandPath(), typed), advice...)
	}

	// A flag that checks its own value says best what it takes.
	if typed, isUsage := errors.AsType[*usageError](flagErr); isUsage {
		return Usage(typed.problem, append(typed.advice, advice[len(advice)-1])...)
	}

	return Usage(sentence(flagErr.Error()), advice...)
}

// unknownCommand refuses what follows a command that only groups others,
// and names the command the person probably meant.
func unknownCommand(cmd *cobra.Command, arguments []string) error {
	if len(arguments) == 0 {
		return nil
	}

	advice := []string{"Run `" + cmd.CommandPath() + " --help` for the list."}

	// Without this, cobra only suggests commands that start the same.
	if cmd.SuggestionsMinimumDistance <= 0 {
		cmd.SuggestionsMinimumDistance = closeEnough
	}

	if suggestions := cmd.SuggestionsFor(arguments[0]); len(suggestions) > 0 {
		advice = append([]string{"Did you mean `" + cmd.CommandPath() + " " + suggestions[0] + "`?"}, advice...)
	}

	return Usage(fmt.Sprintf("`%s` has no command %q.", cmd.CommandPath(), arguments[0]), advice...)
}

// seeHelp points to the usage line and the help of a command.
func seeHelp(cmd *cobra.Command) []string {
	advice := []string{"Usage: " + cmd.UseLine()}

	if example := strings.TrimSpace(strings.Split(strings.TrimSpace(cmd.Example), "\n")[0]); example != "" {
		advice = append(advice, "For example: `"+example+"`")
	}

	return append(advice, "Run `"+cmd.CommandPath()+" --help` for more.")
}

// nearestFlag returns the flag of the command that is closest to what was
// typed, or nothing if none is close.
func nearestFlag(cmd *cobra.Command, typed string) string {
	nearest, least := "", closeEnough+1

	consider := func(flag *pflag.Flag) {
		if flag.Hidden {
			return
		}

		distance := editDistance(typed, flag.Name)
		if strings.HasPrefix(flag.Name, typed) || strings.HasPrefix(typed, flag.Name) {
			distance = 1
		}

		if distance < least {
			nearest, least = flag.Name, distance
		}
	}

	cmd.Flags().VisitAll(consider)
	cmd.InheritedFlags().VisitAll(consider)

	return nearest
}

// editDistance counts the letters to add, drop or change to get from one
// word to the other.
func editDistance(from, to string) int {
	row := make([]int, len(to)+1)
	for column := range row {
		row[column] = column
	}

	for line := 1; line <= len(from); line++ {
		diagonal := row[0]
		row[0] = line

		for column := 1; column <= len(to); column++ {
			above := row[column]

			cost := 1
			if from[line-1] == to[column-1] {
				cost = 0
			}

			row[column] = min(above+1, row[column-1]+1, diagonal+cost)
			diagonal = above
		}
	}

	return row[len(to)]
}
