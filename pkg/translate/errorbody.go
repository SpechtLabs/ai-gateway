package translate

import (
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/translate/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/translate/ir"
	"github.com/spechtlabs/ai-gateway/pkg/translate/openai"
)

// ErrorBody converts the body of a provider's error answer to the client's
// format. The client gets the same status. A body that isn't JSON gives a
// general message.
func ErrorBody(direction Direction, status int, body []byte) []byte {
	var failure ir.Failure

	if direction.Upstream == protocol.FormatMessages {
		failure = anthropic.DecodeError(body, status)
	} else {
		failure = openai.DecodeError(body, status)
	}

	if direction.Client == protocol.FormatMessages {
		return anthropic.EncodeError(failure)
	}

	return openai.EncodeError(failure)
}
