package oauth

// InvalidGrantError is the answer `invalid_grant` of a token endpoint: the
// code or the refresh token is no longer accepted. For a refresh token it
// means that the person has to give their consent again, unless somebody
// else has refreshed in the meantime.
type InvalidGrantError struct {
	// Description is what the authorization server said, made safe to
	// show.
	Description string
}

// Error implements error.
func (invalid *InvalidGrantError) Error() string {
	if invalid.Description == "" {
		return "The authorization server no longer accepts this sign-in."
	}

	return "The authorization server no longer accepts this sign-in: " + invalid.Description
}

// Advice implements humane.Error.
func (invalid *InvalidGrantError) Advice() []string {
	return []string{"Connect to the server again."}
}

// Cause implements humane.Error.
func (invalid *InvalidGrantError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (invalid *InvalidGrantError) Display() string {
	return invalid.Error() + "\n\nAdvice:\n - " + invalid.Advice()[0]
}
