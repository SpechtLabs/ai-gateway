// Package envelope protects encrypted content that providers hand to clients,
// such as reasoning and compacted conversations. One provider can't read
// another's, so the gateway has to know where each piece came from.
//
//	envelope.go  the types
//	seal/        the format of a sealed value
//	keyring/     the keys and their rotation
//	convert/     finds encrypted values in requests and answers, at any
//	             depth, and replaces what the next upstream can't read
package envelope

// Origin says which upstream produced a value.
type Origin struct {
	// Upstream is its configured name.
	Upstream string `json:"upstream"`

	// Region is its cloud region, if it has one.
	Region string `json:"region,omitempty"`

	// Model is the string the provider received.
	Model string `json:"model"`

	// Boundary is the configured reasoningBoundary. Origins with the same
	// one can read each other's content.
	Boundary string `json:"boundary,omitempty"`

	// Shared is set for content of the gateway itself, such as what its web
	// search found. It is readable text that goes to any provider.
	Shared bool `json:"shared,omitempty"`
}

// Readable reports whether content from this origin works at the other.
func (origin Origin) Readable(target Origin) bool {
	if origin.Shared {
		return true
	}

	if origin.Boundary != "" && origin.Boundary == target.Boundary {
		return true
	}

	return origin == target
}
