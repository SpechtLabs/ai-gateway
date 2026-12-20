package config

import _ "embed" // The doc comments of types.go describe every key.

//go:embed types.go
var typesSource string

// TypesSource returns the Go source of the configuration's types. Its doc
// comments are the description of every key, so that the schema and the
// reference can't say something else than the code.
func TypesSource() string {
	return typesSource
}
