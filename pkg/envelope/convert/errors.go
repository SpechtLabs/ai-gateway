package convert

import humane "github.com/sierrasoftworks/humane-errors-go"

// problem is embedded under another name, because a field called Error would
// hide the method.
type problem = humane.Error

// CompactionError means that a compacted conversation is readable only for
// the provider that made it, and no summary in plain text exists.
type CompactionError struct {
	problem
}

// LeftoverError means that the check at the exit found a value the target
// can't read. It is a bug in this package.
type LeftoverError struct {
	problem
}

// NestingError means that the body is nested deeper than any client does.
type NestingError struct {
	problem
}

func newCompactionError() *CompactionError {
	return &CompactionError{problem: humane.New(
		"This session was compacted by a provider that can't be used right now, and only that provider can read the result.",
		"Start a new session, or try again later.")}
}

func newLeftoverError() *LeftoverError {
	return &LeftoverError{problem: humane.New(
		"The request contains encrypted content that the provider can't read, and the gateway could not convert it.",
		"Start a new session, and report this as a bug.")}
}

func newNestingError() *NestingError {
	return &NestingError{problem: humane.New("The request body is nested too deeply.", "Send a flatter JSON object.")}
}
