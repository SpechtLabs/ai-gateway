package policy

import (
	"net/http"
	"slices"
	"strings"
)

// maxHeaderLength bounds the values a policy sees.
const maxHeaderLength = 1024

// Headers returns the headers a policy may see: names in lower case, the
// first value of each, and none that could carry a credential.
func Headers(header http.Header) map[string]string {
	visible := make(map[string]string, len(header))

	for name, values := range header {
		lower := strings.ToLower(name)
		if len(values) == 0 || isCredential(lower) {
			continue
		}

		visible[lower] = values[0][:min(len(values[0]), maxHeaderLength)]
	}

	return visible
}

// isCredential reports whether a header could carry a credential. It rather
// hides one too many.
func isCredential(name string) bool {
	words := []string{"auth", "cookie", "token", "secret", "key", "password", "credential", "signature", "jwt", "assertion"}

	return slices.ContainsFunc(words, func(word string) bool { return strings.Contains(name, word) })
}
