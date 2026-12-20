//go:build !unix

package run

import (
	"context"
	"errors"
	"os"
	"os/exec"
)

// replace starts the program and waits for it, where one process can't
// take the place of another. The program ends with its own exit code.
func replace(_ context.Context, program string, arguments, environment []string) error { //nolint:golint-sl,nolintlint // A Ctrl-C belongs to the program, which gets it from the terminal itself.
	// Without the context: a Ctrl-C belongs to the program, which gets it
	// from the terminal itself.
	child := exec.Command(program, arguments[1:]...) //nolint:gosec,noctx,golint-sl,nolintlint // The person names the program to start, and a Ctrl-C is the program's.
	child.Env = environment
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr

	runErr := child.Run()
	if exit, exited := errors.AsType[*exec.ExitError](runErr); exited {
		os.Exit(exit.ExitCode()) // The program's exit code is this command's.
	}

	return runErr
}
