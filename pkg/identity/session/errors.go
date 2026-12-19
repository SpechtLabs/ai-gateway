package session

import (
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// problem is embedded under another name, because a field called Error would
// hide the method.
type problem = humane.Error

// StateError means that the shared state didn't answer. The person may be
// signed in.
type StateError struct {
	problem
}

// Unwrap returns the cause.
func (away *StateError) Unwrap() error { //nolint:golint-sl,nolintlint // The errors package needs this signature.
	return away.problem
}

func newStateError(cause humane.Error) *StateError {
	return &StateError{problem: humane.Wrap(cause, "Your session can't be checked right now.", "Try again in a few seconds.")}
}
