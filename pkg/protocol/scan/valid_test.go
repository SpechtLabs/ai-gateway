package scan_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// A body of brackets once overflowed the stack, which ends the whole process
// and can't be recovered.
func TestDeepNestingIsRefused(t *testing.T) {
	t.Parallel()

	for name, body := range map[string][]byte{
		"arrays":         bytes.Repeat([]byte("["), 64<<20),
		"objects":        bytes.Repeat([]byte(`{"a":`), 12<<20),
		"closed":         []byte(`{"a":` + strings.Repeat("[", 8<<20) + strings.Repeat("]", 8<<20) + "}"),
		"inside a field": append([]byte(`{"model":"opus","messages":`), bytes.Repeat([]byte("["), 32<<20)...),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if _, parseErr := scan.Parse(body); parseErr == nil {
				t.Error("the body was accepted")
			}
		})
	}
}
