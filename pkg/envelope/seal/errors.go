package seal

import (
	"fmt"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// problem is embedded under another name, because a field called Error would
// hide the method.
type problem = humane.Error

// ForeignError means that the gateway didn't seal the value.
type ForeignError struct {
	problem

	// LiteLLM is set when the value carries LiteLLM's wrapper.
	LiteLLM bool
}

// UnknownKeyError means that the value was sealed with a key the ring
// doesn't have, most likely one that was removed.
type UnknownKeyError struct {
	problem

	// KeyID is the missing key.
	KeyID string
}

// DamagedError means that the value has our prefix, but was cut or changed.
type DamagedError struct {
	problem
}

// UserError means that the value belongs to somebody else.
type UserError struct {
	problem
}

func newForeignError(litellm bool) *ForeignError {
	return &ForeignError{
		problem: humane.New("The encrypted content was not issued by this gateway.", "Start a new session."),
		LiteLLM: litellm,
	}
}

func newUnknownKeyError(keyID string) *UnknownKeyError {
	return &UnknownKeyError{
		problem: humane.New(fmt.Sprintf("The encrypted content was sealed with the key %q, which is not configured.", keyID),
			"Start a new session. If the key was removed less than 90 days ago, add it again."),
		KeyID: keyID,
	}
}

func newDamagedError() *DamagedError {
	return &DamagedError{problem: humane.New("The encrypted content is damaged.", "Start a new session.")}
}

func newUserError() *UserError {
	return &UserError{problem: humane.New("The encrypted content belongs to another user.", "Use only sessions of your own account.")}
}
