package budget

import (
	"time"

	"github.com/spechtlabs/ai-gateway/pkg/config"
)

// Period is one run of a fixed window.
type Period struct {
	// Start is included.
	Start time.Time

	// End is not.
	End time.Time
}

// Current returns the run of a fixed window that now is in. Calendar days
// count in the window's timezone, so a day can have 23 or 25 hours.
func Current(window config.Window, now time.Time) Period {
	location, loadErr := time.LoadLocation(window.Timezone)
	if loadErr != nil {
		location = time.UTC // Validation refuses unknown names.
	}

	local := now.In(location)
	year, month, day := local.Date()
	midnight := time.Date(year, month, day, 0, 0, 0, 0, location)

	switch window.Every {
	case "hour":
		// Truncating in UTC keeps the two hours apart that share a name
		// when the clocks go back.
		start := now.Truncate(time.Hour)

		return Period{Start: start, End: start.Add(time.Hour)}
	case "day":
		return Period{Start: midnight, End: midnight.AddDate(0, 0, 1)}
	case "month":
		start := time.Date(year, month, 1, 0, 0, 0, 0, location)

		return Period{Start: start, End: start.AddDate(0, 1, 0)}
	default:
		first, _ := config.Weekday(window.Start)
		start := midnight.AddDate(0, 0, -((int(local.Weekday()) - int(first) + 7) % 7))

		return Period{Start: start, End: start.AddDate(0, 0, 7)}
	}
}
