// Package match compares names with the patterns used in the configuration,
// where `*` stands for any text.
package match

import "path"

// Any reports whether the name matches at least one pattern.
func Any(patterns []string, name string) bool {
	for _, pattern := range patterns {
		if matched, matchErr := path.Match(pattern, name); matchErr == nil && matched {
			return true
		}
	}

	return false
}

// Valid reports whether the pattern is well formed.
func Valid(pattern string) bool {
	_, matchErr := path.Match(pattern, "")

	return matchErr == nil && pattern != ""
}
