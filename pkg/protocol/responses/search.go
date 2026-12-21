package responses

import (
	humane "github.com/sierrasoftworks/humane-errors-go"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/openai"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// SearchCodec knows the requests with which Codex searches the web by
// itself. It does that for the newer GPT models, whose requests have no
// hosted tools. OpenAI doesn't document the API. The types are SearchRequest
// and SearchResponse in codex-rs/codex-api/src/search.rs of
// github.com/openai/codex, read at rust-v0.177.4.
type SearchCodec struct {
	Codec
}

var _ protocol.Codec = SearchCodec{}

// Parse implements protocol.Codec. The body also has the latest messages of
// the conversation, which nobody needs for a search.
func (SearchCodec) Parse(body []byte) (*protocol.Request, humane.Error) {
	object, parseErr := scan.Parse(body)
	if parseErr != nil {
		return nil, parseErr
	}

	model, modelErr := openai.Model(object)
	if modelErr != nil {
		return nil, modelErr
	}

	return &protocol.Request{
		Format: protocol.FormatResponses, Model: model, WebSearch: true, Opening: object.Get("id").String(), Body: object,
	}, nil
}
