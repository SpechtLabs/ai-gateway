package connect

// Outcome is how an attempt to connect ended, as the result page shows it.
type Outcome string

// The outcomes.
const (
	// Connected is a sign-in that is stored.
	Connected Outcome = "connected"

	// Canceled is a consent the person refused at the server.
	Canceled Outcome = "canceled"

	// Expired is a link that is older than ten minutes, was used before,
	// or never came from this gateway.
	Expired Outcome = "expired"

	// OtherUser is a link that was made for somebody else.
	OtherUser Outcome = "other-user"

	// Refused is an answer of the server that gave no sign-in.
	Refused Outcome = "refused"

	// Failed is a problem on the gateway's side.
	Failed Outcome = "failed"
)

// StoppedError says why an attempt to connect gave no sign-in.
type StoppedError struct {
	// Outcome is how it ended.
	Outcome Outcome

	// Server is the key of the MCP server, if the link said which.
	Server string

	// Detail is what the server said, made safe to show. Empty for most.
	Detail string

	problem string
	advice  string
}

// Error implements error.
func (stopped *StoppedError) Error() string { return stopped.problem }

// Advice implements humane.Error.
func (stopped *StoppedError) Advice() []string { return []string{stopped.advice} }

// Cause implements humane.Error.
func (stopped *StoppedError) Cause() error { return nil } //nolint:golint-sl,nolintlint // the signature humane.Error asks for

// Display implements humane.Error.
func (stopped *StoppedError) Display() string { return stopped.problem + "\n\n" + stopped.advice }
