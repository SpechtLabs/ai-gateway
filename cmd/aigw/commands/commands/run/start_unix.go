//go:build unix

package run

import (
	"context"
	"syscall"
)

// replace puts the program in the place of this process, so that the
// terminal, the signals and the exit code are the program's own.
func replace(_ context.Context, program string, arguments, environment []string) error { //nolint:golint-sl,nolintlint // Nothing of this process is left to cancel once the program has its place.
	return syscall.Exec(program, arguments, environment) //nolint:gosec // The person names the program to start; that is the command.
}
