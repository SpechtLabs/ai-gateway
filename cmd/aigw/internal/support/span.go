package support

import (
	"strconv"
	"strings"
	"time"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

const (
	day  = 24 * time.Hour
	week = 7 * day
)

// Span is a flag for a length of time. Next to what Go understands, such
// as `90m` or `36h`, it takes days and weeks: `7d`, `2w`.
type Span time.Duration

// String implements pflag.Value.
func (span *Span) String() string {
	length := time.Duration(*span)

	switch {
	case length == 0:
		return ""
	case length%day == 0:
		return strconv.Itoa(int(length/day)) + "d"
	}

	// Go writes an hour as 1h0m0s.
	text := length.String()
	if minutes, whole := strings.CutSuffix(text, "m0s"); whole {
		text = minutes + "m"
	}

	if hours, whole := strings.CutSuffix(text, "h0m"); whole {
		text = hours + "h"
	}

	return text
}

// Type implements pflag.Value. It is the word the help shows for the value.
func (*Span) Type() string {
	return "duration"
}

// Set implements pflag.Value.
func (span *Span) Set(text string) error {
	parsed, parseErr := ParseSpan(text)
	if parseErr != nil {
		return parseErr
	}

	*span = Span(parsed)

	return nil
}

// ParseSpan reads a length of time such as `7d`, `2w`, `36h` or `1d12h`.
func ParseSpan(text string) (time.Duration, humane.Error) {
	total := time.Duration(0)
	rest := strings.TrimSpace(text)

	// Days and weeks come first, as in `1d12h`.
	for _, unit := range []struct {
		letter string
		length time.Duration
	}{{letter: "w", length: week}, {letter: "d", length: day}} {
		number, after, has := strings.Cut(rest, unit.letter)
		if !has {
			continue
		}

		count, countErr := strconv.ParseFloat(number, 64)
		if countErr != nil {
			return 0, noSpan(text)
		}

		total += time.Duration(count * float64(unit.length))
		rest = after
	}

	if rest != "" {
		parsed, parseErr := time.ParseDuration(rest)
		if parseErr != nil {
			return 0, noSpan(text)
		}

		total += parsed
	}

	if total <= 0 {
		return 0, noSpan(text)
	}

	return total, nil
}

func noSpan(text string) humane.Error {
	return Usage(strconv.Quote(text)+" is no length of time.", "Use a number with a unit: `7d` for days, `2w` for weeks, `36h` for hours, `90m` for minutes.")
}
