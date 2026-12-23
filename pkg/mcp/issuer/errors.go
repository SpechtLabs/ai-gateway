package issuer

import "net/http"

// UnknownClientError means that the gateway can't tell who a client is.
// Its text is for the person in front of the browser: nothing is sent to
// the address the request named.
type UnknownClientError struct {
	// ID is what the client called itself.
	ID string

	// Reason says in a sentence what was wrong.
	Reason string
}

func (unknown *UnknownClientError) Error() string { return unknown.Reason }

// Advice implements humane.Error.
func (unknown *UnknownClientError) Advice() []string {
	return []string{"Ask an administrator to add the program under `mcp.clients`, or use one that the gateway knows."}
}

// Cause implements humane.Error.
func (unknown *UnknownClientError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (unknown *UnknownClientError) Display() string {
	return unknown.Error() + "\n\n" + unknown.Advice()[0]
}

// Problem is a refusal in the words of OAuth: a code a client understands
// and a sentence for whoever reads its log.
type Problem struct {
	// Code is one of the error codes of RFC 6749.
	Code string

	// Text says what was wrong.
	Text string

	// Status is the HTTP status at the token endpoint.
	Status int
}

func (problem *Problem) Error() string { return problem.Text }

// Advice implements humane.Error.
func (problem *Problem) Advice() []string {
	return []string{"Start the sign-in again from the program."}
}

// Cause implements humane.Error.
func (problem *Problem) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (problem *Problem) Display() string {
	return problem.Error() + "\n\n" + problem.Advice()[0]
}

const (
	codeInvalidRequest = "invalid_request"
	codeInvalidGrant   = "invalid_grant"
	codeInvalidClient  = "invalid_client"
	codeInvalidTarget  = "invalid_target"
	codeUnsupported    = "unsupported_grant_type"
	codeAccessDenied   = "access_denied"
	codeServerError    = "server_error"
	codeUnsupportedRT  = "unsupported_response_type"
	codeInvalidRedir   = "invalid_redirect_uri"
	codeInvalidMeta    = "invalid_client_metadata"
)

func invalid(code, text string) *Problem {
	return &Problem{Code: code, Text: text, Status: http.StatusBadRequest}
}
