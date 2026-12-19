package seal

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"

	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/envelope"
)

// header is stored in front of the payload, as JSON, so that later releases
// can add fields that older ones ignore.
type header struct {
	Origin  envelope.Origin `json:"o"`
	UserID  string          `json:"u"`
	Summary string          `json:"s,omitempty"`
	Packing packing         `json:"p,omitempty"`
}

// packing says how the payload is stored. Providers send base64, and
// wrapping that in base64 again would make it a third longer. Clients count
// the length of these values when they estimate how full the context is.
type packing string

const (
	packedRaw       packing = ""
	packedStd       packing = "s"
	packedStdNoPad  packing = "S"
	packedURL       packing = "u"
	packedURLNoPad  packing = "U"
	headerSizeBytes         = 4
)

// encodingOf returns the base64 alphabet of a packing.
func encodingOf(kind packing) *base64.Encoding {
	switch kind {
	case packedStd:
		return base64.StdEncoding
	case packedStdNoPad:
		return base64.RawStdEncoding
	case packedURL:
		return base64.URLEncoding
	case packedURLNoPad:
		return base64.RawURLEncoding
	case packedRaw:
		return nil
	default:
		return nil
	}
}

// pack decodes a payload that is base64, provided that encoding it again
// gives exactly the same text.
func pack(payload string) (packing, []byte) {
	for _, kind := range []packing{packedURL, packedStd, packedURLNoPad, packedStdNoPad} {
		encoding := encodingOf(kind)

		decoded, decodeErr := encoding.DecodeString(payload)
		if decodeErr == nil && encoding.EncodeToString(decoded) == payload {
			return kind, decoded
		}
	}

	return packedRaw, []byte(payload)
}

// encode returns the length of the header, the header and the payload.
func encode(content Content) ([]byte, humane.Error) {
	kind, packed := pack(content.Payload)

	head, marshalErr := json.Marshal(header{Origin: content.Origin, UserID: content.UserID, Summary: content.Summary, Packing: kind})
	if marshalErr != nil {
		return nil, humane.Wrap(marshalErr, "The origin of encrypted content can't be written.", "Report this as a bug.")
	}

	plain := make([]byte, 0, headerSizeBytes+len(head)+len(packed))
	plain = binary.BigEndian.AppendUint32(plain, uint32(len(head))) //nolint:gosec // Request bodies are far smaller than 4 GB.
	plain = append(plain, head...)

	return append(plain, packed...), nil
}

// decode is the reverse of encode. It only fails for values of a release
// that wrote something else.
func decode(plain []byte) (Content, bool) {
	if len(plain) < headerSizeBytes {
		return Content{}, false
	}

	size, rest := int(binary.BigEndian.Uint32(plain)), plain[headerSizeBytes:]
	if size > len(rest) {
		return Content{}, false
	}

	var head header
	if unmarshalErr := json.Unmarshal(rest[:size], &head); unmarshalErr != nil {
		return Content{}, false
	}

	payload := string(rest[size:])

	if head.Packing != packedRaw {
		encoding := encodingOf(head.Packing)
		if encoding == nil {
			return Content{}, false
		}

		payload = encoding.EncodeToString(rest[size:])
	}

	return Content{Origin: head.Origin, UserID: head.UserID, Payload: payload, Summary: head.Summary}, true
}
