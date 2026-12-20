package store

import (
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// problem is embedded under another name, because a field called Error would
// hide the method.
type problem = humane.Error

// NotFoundError means that what was asked for doesn't exist.
type NotFoundError struct {
	problem
}

// InvalidError means that the question can't be answered as it was asked.
type InvalidError struct {
	problem
}

// ConflictError means that something with the same name or ID exists.
type ConflictError struct {
	problem
}

// Conflict returns a ConflictError.
func Conflict(message string, advice ...string) *ConflictError {
	return &ConflictError{problem: humane.New(message, advice...)}
}

// NotFound returns a NotFoundError.
func NotFound(message string, advice ...string) *NotFoundError {
	return &NotFoundError{problem: humane.New(message, advice...)}
}

// Invalid returns an InvalidError.
func Invalid(message string, advice ...string) *InvalidError {
	return &InvalidError{problem: humane.New(message, advice...)}
}
