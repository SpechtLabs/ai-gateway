package endpoint

import (
	"encoding/json"
	"net/http"

	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"

	"github.com/spechtlabs/ai-gateway/pkg/clients/codex"
	"github.com/spechtlabs/ai-gateway/pkg/metering/cost"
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
				ContextWindow: offer.Target.ContextWindow, MaxOutput: offer.Target.MaxOutput, AliasOf: offer.AliasOf,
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
		entry := openai.ListedModel{
			ID: offer.Model.Name, DisplayName: offer.Model.DisplayName, Description: offer.Model.Description,
			ContextWindow: offer.Target.ContextWindow, MaxOutput: offer.Target.MaxOutput, Pricing: pricing(offer.Target.Price), AliasOf: offer.AliasOf,
		}
		for _, format := range offer.Target.Formats {
			entry.Formats = append(entry.Formats, string(format))
		}

		entry.Capabilities = listedAbilities(offer.Target.Abilities)

		if len(offer.Model.Metadata) > 0 {
			// Metadata comes from the configuration file, so it always
			// has a JSON form.
			entry.Metadata, _ = json.Marshal(offer.Model.Metadata)
		}

		listed = append(listed, entry)
	}

	openai.WriteModels(writer, listed)
}

// pricing shows a price in the list. A model without rates, such as one
// that picks another model, has none.
func pricing(price cost.Price) *openai.ListedPrice {
	input, output, cacheRead, cacheWrite := price.PerMillion()
	if input == 0 && output == 0 {
		return nil
	}

	return &openai.ListedPrice{Input: input, Output: output, CacheRead: cacheRead, CacheWrite: cacheWrite}
}

// listedAbilities returns what is known about a model for the model list.
// What nobody knows is left out, so that a client tool keeps its own default.
func listedAbilities(able known.Abilities) map[string]bool {
	found := map[string]bool{}

	for name, ability := range map[string]*bool{"vision": able.Vision, "pdf": able.PDF, "tools": able.Tools, "reasoning": able.Reasoning} {
		if ability != nil {
			found[name] = *ability
		}
	}

	if len(found) == 0 {
		return nil
	}

	return found
}
