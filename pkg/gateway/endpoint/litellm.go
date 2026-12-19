package endpoint

import (
	"encoding/json"
	"maps"
	"net/http"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/codecs"
)

// The handlers in this file answer the two lists that tools written for
// LiteLLM read to set clients up. They show what the caller may use, and
// nothing about upstreams beyond the kind of API.

// offers authenticates the caller of a list and returns their models.
func (handler *Handler) offers(writer http.ResponseWriter, request *http.Request) ([]decide.Offer, bool) {
	requestID := newRequestID(writer)

	principal, failure := handler.authenticate(request)
	if failure != nil {
		handler.refuse(writer, request, codecs.For(codecOf(request)), *failure, requestID)

		return nil, false
	}

	return handler.decider.Offers(principal), true
}

// modelInfo answers LiteLLM's `GET /model/info`. The keys of a model's
// `metadata` appear in `model_info` unchanged, which is where LiteLLM puts
// an operator's own keys.
func (handler *Handler) modelInfo(writer http.ResponseWriter, request *http.Request) {
	offers, allowed := handler.offers(writer, request)
	if !allowed {
		return
	}

	entries := make([]map[string]any, 0, len(offers))

	for _, offer := range offers {
		info := facts(offer)
		info["id"] = offer.Model.Name
		info["access_groups"] = offer.Groups

		if offer.Model.DisplayName != "" {
			info["display_name"] = offer.Model.DisplayName
		}

		maps.Copy(info, offer.Model.Metadata)

		entries = append(entries, map[string]any{
			"model_name": offer.Model.Name, "litellm_params": map[string]any{"model": offer.Model.Name}, "model_info": info,
		})
	}

	writeList(writer, entries)
}

// modelGroups answers LiteLLM's `GET /model_group/info`.
func (handler *Handler) modelGroups(writer http.ResponseWriter, request *http.Request) {
	offers, allowed := handler.offers(writer, request)
	if !allowed {
		return
	}

	entries := make([]map[string]any, 0, len(offers))

	for _, offer := range offers {
		group := facts(offer)
		group["model_group"] = offer.Model.Name
		group["providers"] = []string{"aigw"}

		entries = append(entries, group)
	}

	writeList(writer, entries)
}

// facts are the numbers both lists share, under LiteLLM's names.
func facts(offer decide.Offer) map[string]any {
	target := offer.Target
	input, output, cacheRead := target.Price.PerToken()

	found := map[string]any{
		"mode":                        mode(target.Formats),
		"input_cost_per_token":        input,
		"output_cost_per_token":       output,
		"cache_read_input_token_cost": cacheRead,
	}

	if target.ContextWindow > 0 {
		found["max_input_tokens"] = target.ContextWindow
	}

	if target.MaxOutput > 0 {
		found["max_output_tokens"] = target.MaxOutput
		found["max_tokens"] = target.MaxOutput
	}

	return found
}

// mode is LiteLLM's word for the kind of API: `responses` for models that
// only have that one, else `chat`.
func mode(formats []protocol.Format) string {
	if len(formats) == 1 && formats[0] == protocol.FormatResponses {
		return "responses"
	}

	return "chat"
}

func writeList(writer http.ResponseWriter, entries []map[string]any) {
	writer.Header().Set("Content-Type", "application/json")

	_ = json.NewEncoder(writer).Encode(map[string]any{"data": entries})
}
