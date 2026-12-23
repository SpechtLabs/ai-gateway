package grant

import "fmt"

// NeededError says that a person has no usable sign-in at a server. They
// have to connect, which only they can do.
type NeededError struct {
	// Server is the key of the MCP server.
	Server string

	// Lost is true if there was a sign-in and the server no longer
	// accepts it.
	Lost bool
}

// Error implements error.
func (needed *NeededError) Error() string {
	if needed.Lost {
		return fmt.Sprintf("Your sign-in at the MCP server %q has ended.", needed.Server)
	}

	return fmt.Sprintf("You are not connected to the MCP server %q yet.", needed.Server)
}

// Advice implements humane.Error.
func (needed *NeededError) Advice() []string {
	return []string{fmt.Sprintf("Run `aigw mcp connect %s`, or connect it in the dashboard under Connections.", needed.Server)}
}

// Cause implements humane.Error.
func (needed *NeededError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (needed *NeededError) Display() string {
	return needed.Error() + "\n\n" + needed.Advice()[0]
}
