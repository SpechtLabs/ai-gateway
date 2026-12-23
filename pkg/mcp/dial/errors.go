package dial

import "fmt"

// RefusedError is returned for a host that has no address the gateway may
// call.
type RefusedError struct {
	// Host is the name or address that was asked for.
	Host string
}

func (refused *RefusedError) Error() string {
	return fmt.Sprintf("The address %q is inside a private network, and the gateway doesn't call those.", refused.Host)
}

// Advice implements humane.Error.
func (refused *RefusedError) Advice() []string {
	return []string{"Set `private: true` on the server in `mcp.servers` if it is meant to be reached there."}
}

// Cause implements humane.Error.
func (refused *RefusedError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (refused *RefusedError) Display() string {
	return refused.Error() + "\n\n" + refused.Advice()[0]
}
