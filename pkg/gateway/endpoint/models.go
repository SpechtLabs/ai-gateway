package endpoint

import (
	"encoding/json"
	"net/http"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/anthropic"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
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

// models lists what the caller may use.
func (handler *Handler) models(writer http.ResponseWriter, request *http.Request) {
	requestID, format := newRequestID(writer), codecOf(request)

	principal, failure := handler.authenticate(request)
	if failure != nil {
		handler.refuse(writer, request, codecs.For(format), *failure, requestID)

		return
	}

	allowed := handler.decider.Models(principal)

	if format == protocol.FormatMessages {
		listed := make([]anthropic.ListedModel, 0, len(allowed))
		for _, model := range allowed {
			listed = append(listed, anthropic.ListedModel{ID: model.Name, DisplayName: model.DisplayName})
		}

		anthropic.WriteModels(writer, listed)

		return
	}

	listed := make([]openai.ListedModel, 0, len(allowed))
	for _, model := range allowed {
		entry := openai.ListedModel{ID: model.Name, DisplayName: model.DisplayName}
		if len(model.Metadata) > 0 {
			// Metadata comes from the configuration file, so it always
			// has a JSON form.
			entry.Metadata, _ = json.Marshal(model.Metadata)
		}

		listed = append(listed, entry)
	}

	openai.WriteModels(writer, listed)
}
