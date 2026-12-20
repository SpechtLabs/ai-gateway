// Package id makes the IDs of requests, grants and everything else the
// gateway numbers. They are UUIDs of version 7, which start with the time
// they were made at. So they sort by age, new ones land next to each other
// in an index, and an ID alone says in which day's partition its row is.
package id

import (
	"time"

	"github.com/google/uuid"
	humane "github.com/sierrasoftworks/humane-errors-go"
)

// versionTime is the version of a UUID that starts with its time.
const versionTime = 7

// New returns a new ID, such as `019b76da-a800-79dd-84e4-61268c8034f5`.
// IDs of one process come out in rising order.
func New() string {
	made, makeErr := uuid.NewV7()
	if makeErr != nil {
		// Only a system without random numbers fails here, and it would
		// fail the next time as well.
		return uuid.Nil.String()
	}

	return made.String()
}

// Time returns when an ID was made. It fails for a text that is no UUID of
// version 7.
func Time(text string) (time.Time, humane.Error) {
	parsed, parseErr := uuid.Parse(text)
	if parseErr != nil || parsed.Version() != versionTime {
		return time.Time{}, humane.New("This is not an ID of the gateway.",
			"Copy the whole ID, such as `019b76da-a800-79dd-84e4-61268c8034f5`, from the error message, the `request-id` header or the web UI.")
	}

	seconds, nanos := parsed.Time().UnixTime()

	return time.Unix(seconds, nanos).UTC(), nil
}

// Valid reports whether a text is an ID of the gateway.
func Valid(text string) bool {
	_, timeErr := Time(text)

	return timeErr == nil
}
