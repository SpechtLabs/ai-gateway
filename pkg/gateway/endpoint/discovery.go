package endpoint

import (
	"encoding/json"
	"net/http"
	"slices"

	"github.com/spechtlabs/ai-gateway/api/v1alpha1"
	"github.com/spechtlabs/ai-gateway/pkg/clients/codex"
	"github.com/spechtlabs/ai-gateway/pkg/config"
	"github.com/spechtlabs/ai-gateway/pkg/gateway/decide"
)

// DiscoveryPath is where a program finds out how to use the gateway.
const DiscoveryPath = "/.well-known/ai-gateway"

// WithDiscovery serves the document that tells programs how to sign in.
func WithDiscovery(document v1alpha1.Discovery) Option {
	return func(handler *Handler) { handler.discovery = &document }
}

// WithCodexCatalog serves Codex a model list made from this catalog.
func WithCodexCatalog(catalog *codex.Catalog) Option {
	return func(handler *Handler) { handler.codex = catalog }
}

// discover answers without a sign-in, because a program reads it to learn
// how to sign in. The document holds addresses and a public client ID.
func (handler *Handler) discover(writer http.ResponseWriter, request *http.Request) {
	if handler.discovery == nil {
		handler.unknown(writer, request)

		return
	}

	writer.Header().Set("Content-Type", "application/json")
	writer.Header().Set("Cache-Control", "public, max-age=300")

	// Nobody has signed in yet, so this is only what signing in takes. The
	// version, the formats and above all the models are for people who did.
	public := v1alpha1.Discovery{Gateway: handler.discovery.Gateway, Dashboard: handler.discovery.Dashboard, SignIn: handler.discovery.SignIn}

	_ = json.NewEncoder(writer).Encode(public) //nolint:errchkjson // Strings only.
}

// codexModels sends the list in the form Codex reads. Codex keeps it until
// the ETag changes.
func (handler *Handler) codexModels(writer http.ResponseWriter, request *http.Request, offers []decide.Offer) {
	models := make([]codex.Model, 0, len(offers))

	for _, offer := range offers {
		model := codex.Model{
			Name: offer.Model.Name, DisplayName: offer.Model.DisplayName, Description: offer.Model.Description,
			ContextWindow: offer.Target.ContextWindow,
		}

		model.Preference, _ = offer.Model.Metadata["priority"].(float64)
		if whole, isWhole := offer.Model.Metadata["priority"].(int); isWhole {
			model.Preference = float64(whole)
		}

		if settings, isMap := offer.Model.Metadata["codex"].(map[string]any); isMap {
			model.Settings = settings
		}

		model.Default = defaultFor(offer.Model, "codex")
		models = append(models, model)
	}

	// The settings come from the configuration file, so they have a JSON form.
	body, _ := json.Marshal(map[string][]codex.Entry{"models": handler.codex.Entries(models)}) //nolint:errchkjson // See above.
	tag := codex.ETag(body)

	writer.Header().Set("ETag", tag)
	writer.Header().Set("Content-Type", "application/json")

	if request.Header.Get("If-None-Match") == tag {
		writer.WriteHeader(http.StatusNotModified)

		return
	}

	_, _ = writer.Write(body)
}

// defaultFor reports whether the operator made the model the default of a
// client, with `metadata.defaultFor: [codex]`.
func defaultFor(model config.Model, client string) bool {
	names, _ := model.Metadata["defaultFor"].([]any)

	return slices.Contains(names, any(client))
}
