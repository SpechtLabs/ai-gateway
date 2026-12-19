package policy

import (
	"fmt"
	"strconv"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"
)

// version is the numbers of a version, and whether it comes before the
// release with these numbers.
type version struct {
	numbers    []uint64
	prerelease bool
}

// olderThan is the host function older_than(version, minimum).
//
// A version that can't be read counts as older: a client that hides its
// version doesn't get around the rule. A minimum that can't be read is a
// mistake in the policy and an error.
func olderThan(actual, minimum string) (bool, error) {
	least, valid := parseVersion(minimum)
	if !valid {
		return false, humane.New(fmt.Sprintf("older_than got the minimum version %q, which is not a version.", minimum),
			"Write it as numbers with dots, such as \"2.1.347\".")
	}

	given, valid := parseVersion(actual)
	if !valid {
		return true, nil
	}

	for index := range max(len(given.numbers), len(least.numbers)) {
		left, right := numberAt(given, index), numberAt(least, index)
		if left != right {
			return left < right, nil
		}
	}

	return given.prerelease && !least.prerelease, nil
}

// parseVersion reads versions such as 2.1.347, v1.2 and 1.0.0-beta.1+build.
func parseVersion(text string) (version, bool) {
	text = strings.TrimPrefix(strings.TrimSpace(text), "v")
	text, _, _ = strings.Cut(text, "+")
	release, _, prerelease := strings.Cut(text, "-")

	result := version{prerelease: prerelease}

	for part := range strings.SplitSeq(release, ".") {
		number, parseErr := strconv.ParseUint(part, 10, 64)
		if parseErr != nil {
			return version{}, false
		}

		result.numbers = append(result.numbers, number)
	}

	return result, true
}

// numberAt returns a part of a version. Missing ones are zero.
func numberAt(version version, index int) uint64 {
	if index >= len(version.numbers) {
		return 0
	}

	return version.numbers[index]
}
