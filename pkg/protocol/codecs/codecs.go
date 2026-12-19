// Package codecs finds the codec of a format.
package codecs

import (
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/chat"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/responses"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/systemone"
)

// For returns the codec of the format.
func For(format protocol.Format) protocol.Codec {
	switch format {
	case protocol.FormatResponses:
		return responses.Codec{}
	case protocol.FormatChat:
		return chat.Codec{}
	case protocol.FormatSystemOne:
		return systemone.Codec{}
	default:
		return anthropic.Codec{}
	}
}
