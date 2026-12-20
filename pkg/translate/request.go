package translate

import (
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/translate/chat"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/responses"
)

// NewRequest converts a request from the client's format to the provider's.
// The same conversation always gives the same bytes, and a longer one starts
// with the bytes of the shorter one, except for the position of the cache
// markers.
func NewRequest(direction Direction, body []byte, options Options) (Request, humane.Error) {
	if directionErr := direction.check(); directionErr != nil {
		return Request{}, directionErr
	}

	decoded, decodeErr := decodeRequest(direction.Client, body)
	if decodeErr != nil {
		return Request{}, decodeErr
	}

	if schemaErr := ir.CheckSchemas(decoded.Tools); schemaErr != nil {
		return Request{}, schemaErr
	}

	encoded, origins, encodeErr := encodeRequest(direction.Upstream, decoded, options)
	if encodeErr != nil {
		return Request{}, encodeErr
	}

	return Request{Body: encoded, Dropped: decoded.Report.Paths(), Response: ResponseOptions{
		Model: decoded.Model, Tools: origins, StreamUsage: decoded.StreamUsage,
	}}, nil
}

func decodeRequest(format protocol.Format, body []byte) (*ir.Request, humane.Error) {
	switch format {
	case protocol.FormatMessages:
		return anthropic.DecodeRequest(body)
	case protocol.FormatResponses:
		return responses.DecodeRequest(body)
	case protocol.FormatChat:
		return chat.DecodeRequest(body)
	case protocol.FormatSystemOne:
	}

	return nil, unknownFormat(format)
}

func encodeRequest(format protocol.Format, request *ir.Request, options Options) ([]byte, ir.Origins, humane.Error) {
	switch format {
	case protocol.FormatMessages:
		return anthropic.EncodeRequest(request, anthropic.RequestOptions{
			Model: options.Model, DefaultMaxOutput: options.DefaultMaxOutput, Cache: options.Cache,
		})
	case protocol.FormatResponses:
		return responses.EncodeRequest(request, options.Model)
	case protocol.FormatChat:
		return chat.EncodeRequest(request, options.Model)
	case protocol.FormatSystemOne:
	}

	return nil, nil, unknownFormat(format)
}
