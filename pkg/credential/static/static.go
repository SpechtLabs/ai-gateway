// Package static resolves references to secrets that don't expire: `env://`
// for an environment variable and `file://` for a mounted file. It is meant
// for providers that only know API keys.
package static

import (
	"context"
	"fmt"
	"os"
	"strings"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/credential"
)

// Lookup returns the value of an environment variable.
type Lookup func(name string) (string, bool)

// Source reads one referenced secret. It reads it again on every call, so a
// rotated file counts at once.
type Source struct {
	reference string
	lookup    Lookup
}

var _ credential.Source = (*Source)(nil)

// New returns a source for the reference.
func New(reference string, lookup Lookup) *Source {
	return &Source{reference: reference, lookup: lookup}
}

// Token implements credential.Source.
func (source *Source) Token(_ context.Context) (string, humane.Error) {
	if name, isEnv := strings.CutPrefix(source.reference, "env://"); isEnv {
		value, _ := source.lookup(name)
		if value == "" {
			return "", humane.New(fmt.Sprintf("The environment variable %q is empty.", name), "Set it and restart the gateway.")
		}

		return value, nil
	}

	if path, isFile := strings.CutPrefix(source.reference, "file://"); isFile {
		content, readErr := os.ReadFile(path) //nolint:gosec // The operator chooses the file.
		if readErr != nil {
			return "", humane.Wrap(readErr, fmt.Sprintf("The secret file %q can't be read.", path), "Check that it is mounted and readable.")
		}

		if value := strings.TrimSpace(string(content)); value != "" {
			return value, nil
		}

		return "", humane.New(fmt.Sprintf("The secret file %q is empty.", path), "Write the secret into it.")
	}

	// The reference could be a secret pasted by mistake, so it stays out of
	// the message.
	return "", humane.New("A secret reference has no known scheme.",
		"Write it as `env://NAME` or `file:///path`. Never put the secret itself into the configuration.")
}
