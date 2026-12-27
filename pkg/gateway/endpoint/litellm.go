package endpoint

import (
	"encoding/json"
	"maps"
	"net/http"
	"strconv"

	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
	"github.com/spechtlabs/ai-gateway/pkg/metering/catalog/known"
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

	return handler.decider.For(request.Context(), principal).Offers(request.Context()), true
}

// modelInfo answers LiteLLM's `GET /model/info`. The keys of a model's
// `metadata` appear in `model_info` as the operator nested them, which is
// where LiteLLM puts an operator's own keys. A listed alias is an entry
// whose `litellm_params.model` names the model behind it.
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

		behind := offer.Model.Name
		if offer.AliasOf != "" {
			behind, info["alias_of"] = offer.AliasOf, offer.AliasOf
		}

		maps.Copy(info, offer.Model.Metadata)

		entries = append(entries, map[string]any{
			"model_name": offer.Model.Name, "litellm_params": map[string]any{"model": behind}, "model_info": info,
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

// facts are the numbers and abilities both lists share, under LiteLLM's
// names. What the catalog doesn't know is left out, because a tool reads a
// missing key as "ask nobody" and a false one as "no".
func facts(offer decide.Offer) map[string]any {
	target := offer.Target
	base, tiers := target.Price.Listing()

	found := map[string]any{
		"mode":                        mode(target.Formats),
		"input_cost_per_token":        base.Input,
		"output_cost_per_token":       base.Output,
		"cache_read_input_token_cost": base.CacheRead,
	}

	if base.Input != 0 || base.Output != 0 {
		found["cache_creation_input_token_cost"] = base.CacheWrite
		found["cache_creation_input_token_cost_above_1hr"] = base.CacheWrite1h
	}

	for _, tier := range tiers {
		above := "_above_" + thousands(tier.AboveInputTokens) + "_tokens"
		found["input_cost_per_token"+above] = tier.Input
		found["output_cost_per_token"+above] = tier.Output
		found["cache_read_input_token_cost"+above] = tier.CacheRead
		found["cache_creation_input_token_cost"+above] = tier.CacheWrite
	}

	if target.ContextWindow > 0 {
		found["max_input_tokens"] = target.ContextWindow
		found["context_window"] = target.ContextWindow
	}

	if target.MaxOutput > 0 {
		found["max_output_tokens"] = target.MaxOutput
		found["max_tokens"] = target.MaxOutput
	}

	maps.Copy(found, abilities(target.Abilities))

	return found
}

// abilities returns what is known about a model.
func abilities(able known.Abilities) map[string]any {
	found := map[string]any{}

	for name, ability := range map[string]*bool{
		"supports_vision": able.Vision, "supports_pdf_input": able.PDF,
		"supports_function_calling": able.Tools, "supports_reasoning": able.Reasoning,
	} {
		if ability != nil {
			found[name] = *ability
		}
	}

	if able.Vision == nil {
		return found
	}

	inputs := []string{"text"}
	if *able.Vision {
		inputs = append(inputs, "image")
	}

	if able.PDF != nil && *able.PDF {
		inputs = append(inputs, "pdf")
	}

	found["input_modalities"] = inputs

	return found
}

// thousands writes a size the way LiteLLM's price names do: `200k` for
// 200,000, and the plain number for a size that is no multiple of 1,000.
func thousands(tokens int64) string {
	const thousand = 1000
	if tokens%thousand == 0 {
		return strconv.FormatInt(tokens/thousand, 10) + "k"
	}

	return strconv.FormatInt(tokens, 10)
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
