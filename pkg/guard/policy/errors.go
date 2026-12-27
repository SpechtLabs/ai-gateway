package policy

import (
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// problem lets a typed error carry a humane error under a field name that
// doesn't hide its `Error` method.
type problem = humane.Error

// ChainError is a model name that never arrives at a model: the rules
// that answer it with other names come back to a name, or pass through
// more than MaxChain names. A request for the name is refused. Whoever
// checks the rules before a request reads the names and the rule from it.
type ChainError struct {
	problem

	// Names are the names in the order the rules answer them, starting
	// with the requested one. In a loop the last is one of the earlier.
	Names []string

	// Rule is the file and line of the rule that answers the name before
	// the last.
	Rule string

	// Loop is set when the chain comes back to a name, and unset when it
	// is too long.
	Loop bool
}
