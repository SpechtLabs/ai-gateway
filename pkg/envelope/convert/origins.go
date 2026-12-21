package convert

import (
	"bytes"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
	"github.com/spechtlabs/ai-gateway/pkg/envelope/seal"
)

// Origins returns where the sealed values of a request came from, in their
// order and without repeats next to each other. It is only a hint for
// routing: values that can't be opened are skipped, and so are those that
// every upstream can read.
func (converter *Converter) Origins(body []byte, userID string) []envelope.Origin {
	var origins []envelope.Origin

	for {
		start := bytes.Index(body, []byte(seal.Prefix))
		if start < 0 {
			return origins
		}

		body = body[start:]

		end := bytes.IndexAny(body, `"\`)
		if end < 0 {
			return origins
		}

		content, openErr := converter.sealer.Open(string(body[:end]), userID)
		if openErr == nil && !content.Origin.Shared && (len(origins) == 0 || origins[len(origins)-1] != content.Origin) {
			origins = append(origins, content.Origin)
		}

		body = body[end:]
	}
}
