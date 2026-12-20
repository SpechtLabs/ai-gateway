package postgres

import (
	"context"
	"time"
)

// StoredID lets tests find the events they stored under a readable name.
var StoredID = storedID

// Prepare creates the partitions that events of the given times need.
func (database *Database) Prepare(ctx context.Context, times []time.Time) error {
	for _, split := range []series{eventSeries, hourlySeries, dailySeries} {
		if ensureErr := database.ensure(ctx, split, times); ensureErr != nil {
			return ensureErr
		}
	}

	return nil
}

// Percentile counts the waits in the slots of health_minutes and reads a
// percentile from them.
func Percentile(millis []int64, share float64) int64 {
	var counted waits
	for _, wait := range millis {
		counted.add(wait, 1)
	}

	return counted.percentile(share)
}
