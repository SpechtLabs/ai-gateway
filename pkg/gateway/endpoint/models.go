package endpoint

import (
	"encoding/json"
	"net/http"

	"github.com/spechtlabs/ai-gateway/pkg/clients/codex"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/openai"
)

// codecOf guesses the format from the headers, for requests whose path
// doesn't say it. Anthropic's clients always send their version.
func codecOf(request *http.Request) protocol.Format {
	if request.Header.Get("Anthropic-Version") != "" || request.Header.Get("X-Api-Key") != "" {
		return protocol.FormatMessages
	}

	return protocol.FormatResponses
}

// models lists what the caller may use, in the form the client reads:
// Anthropic's list, OpenAI's list, or the richer one of Codex.
func (handler *Handler) models(writer http.ResponseWriter, request *http.Request) {
	offers, allowed := handler.offers(writer, request)
	if !allowed {
		return
	}

	if codecOf(request) == protocol.FormatMessages {
		listed := make([]anthropic.ListedModel, 0, len(offers))
		for _, offer := range offers {
			listed = append(listed, anthropic.ListedModel{
				ID: offer.Model.Name, DisplayName: offer.Model.DisplayName, Description: offer.Model.Description,
				ContextWindow: offer.Target.ContextWindow, MaxOutput: offer.Target.MaxOutput,
			})
		}

		anthropic.WriteModels(writer, listed)

		return
	}

	if handler.codex != nil && codex.Asks(request.URL.RawQuery) {
		handler.codexModels(writer, request, offers)

		return
	}

	listed := make([]openai.ListedModel, 0, len(offers))
	for _, offer := range offers {
		entry := openai.ListedModel{ID: offer.Model.Name, DisplayName: offer.Model.DisplayName, Description: offer.Model.Description}
		if len(offer.Model.Metadata) > 0 {
			// Metadata comes from the configuration file, so it always
			// has a JSON form.
			entry.Metadata, _ = json.Marshal(offer.Model.Metadata)
		}

		listed = append(listed, entry)
	}

	openai.WriteModels(writer, listed)
}
