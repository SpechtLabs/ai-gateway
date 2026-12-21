// Package openai holds what OpenAI's formats have in common: errors, the
// model list, and the options the gateway refuses.
package openai

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"

	humane "github.com/sierrasoftworks/humane-errors-go"
	"github.com/tidwall/gjson"

	"github.com/spechtlabs/ai-gateway/pkg/protocol"
	"github.com/spechtlabs/ai-gateway/pkg/protocol/scan"
)

// modelCreated fills a required field the gateway has no value for: the
// first second of 2026.
const modelCreated = 1767225600

// ErrorDetail is the inside of an error.
type ErrorDetail struct {
	// Message is for people.
	Message string `json:"message"`

	// Type is a broad class.
	Type string `json:"type"`

	// Code is what OpenAI's clients look at, in OpenAI's words.
	Code string `json:"code"`

	// GatewayCode is the gateway's own code, which says more.
	GatewayCode protocol.Code `json:"aigw_code"`
}

// Detail returns the error in OpenAI's words.
func Detail(failure protocol.Failure) ErrorDetail {
	detail := ErrorDetail{Message: protocol.Message(failure.Problem), Type: "invalid_request_error", Code: "invalid_request", GatewayCode: failure.ErrorCode()}

	switch {
	case failure.Budget:
		// Clients know this code and don't try again.
		detail.Type, detail.Code = "insufficient_quota", "insufficient_quota"
	case failure.Status == http.StatusTooManyRequests:
		detail.Type, detail.Code = "rate_limit_error", "rate_limit_exceeded"
	case failure.Status == http.StatusUnauthorized:
		detail.Code = "invalid_api_key"
	case failure.Status == http.StatusNotFound:
		detail.Code = "model_not_found"
	case failure.Status >= http.StatusInternalServerError:
		detail.Type, detail.Code = "server_error", "server_error"
	}

	return detail
}

// WriteError sends an error.
func WriteError(writer http.ResponseWriter, failure protocol.Failure) {
	protocol.SetRetry(writer.Header(), failure)
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(failure.Status)

	// The client is gone when this fails, so there is nobody left to tell.
	_, _ = writer.Write(protocol.EncodeError(map[string]ErrorDetail{"error": Detail(failure)}))
}

// ListedModel is one entry of the model list.
type ListedModel struct {
	// ID is the name to send as `model`.
	ID string

	// DisplayName is what people see.
	DisplayName string

	// Description is one sentence about the model.
	Description string

	// Metadata is the operator's data for client tools, as a JSON object.
	// Empty leaves it out.
	Metadata json.RawMessage

	// ContextWindow and MaxOutput are the model's limits in tokens. 0 means
	// unknown.
	ContextWindow, MaxOutput int64

	// Pricing is what a million tokens cost in US dollars. Nil leaves it out.
	Pricing *ListedPrice

	// AliasOf is the model behind an alias. Empty leaves it out.
	AliasOf string

	// Formats are the APIs that suit the model, the best first, such as
	// `messages` or `responses`. A client that speaks the first one is not
	// translated.
	Formats []string

	// Capabilities are what the model can do, by the names `vision`, `pdf`,
	// `tools` and `reasoning`. A name is missing when nobody knows.
	Capabilities map[string]bool
}

// ListedPrice is what a million tokens of a listed model cost in US dollars.
type ListedPrice struct {
	// Input is new input.
	Input float64 `json:"input"`

	// Output is what the model writes.
	Output float64 `json:"output"`

	// CacheRead is input the provider had cached.
	CacheRead float64 `json:"cache_read"`

	// CacheWrite is input the provider caches.
	CacheWrite float64 `json:"cache_write"`
}

// WriteModels sends the model list. `display_name`, `metadata`, `alias_of`,
// `formats`, `capabilities`, the limits and `pricing` are additions for client tools, which `aigw setup` reads. Codex reads a list of its own from `models`
// and logs an error without one. It stays empty, so that Codex uses the model
// data it ships with.
func WriteModels(writer http.ResponseWriter, models []ListedModel) {
	type entry struct {
		ID          string          `json:"id"`
		Object      string          `json:"object"`
		Created     int64           `json:"created"`
		OwnedBy     string          `json:"owned_by"`
		DisplayName string          `json:"display_name,omitempty"`
		Description string          `json:"description,omitempty"`
		Metadata    json.RawMessage `json:"metadata,omitempty"`
		Context     int64           `json:"context_window,omitempty"`
		MaxOutput   int64           `json:"max_output_tokens,omitempty"`
		Pricing     *ListedPrice    `json:"pricing,omitempty"`
		AliasOf     string          `json:"alias_of,omitempty"`
		Formats     []string        `json:"formats,omitempty"`
		Able        map[string]bool `json:"capabilities,omitempty"`
	}

	entries := make([]entry, 0, len(models))
	for _, model := range models {
		entries = append(entries, entry{
			ID: model.ID, Object: "model", Created: modelCreated, OwnedBy: "aigw", DisplayName: model.DisplayName, Description: model.Description, Metadata: model.Metadata,
			Context: model.ContextWindow, MaxOutput: model.MaxOutput, Pricing: model.Pricing, AliasOf: model.AliasOf, Formats: model.Formats, Able: model.Capabilities,
		})
	}

	writer.Header().Set("Content-Type", "application/json")

	_ = json.NewEncoder(writer).Encode(map[string]any{"object": "list", "data": entries, "models": []string{}})
}

// Model returns the requested model, or an error.
func Model(object scan.Object) (string, humane.Error) {
	model := object.Get("model")
	if model.Type != gjson.String || model.String() == "" {
		return "", humane.New("The request has no `model`.", "Set `model` to a name from `GET /v1/models`.")
	}

	return model.String(), nil
}

// CheckOptions refuses options that cost extra or need stored responses.
func CheckOptions(object scan.Object) humane.Error {
	if tier := object.Get("service_tier").String(); !slices.Contains([]string{"", "auto", "default"}, tier) {
		return humane.New(fmt.Sprintf("The service tier %q is not supported here.", tier), "Leave `service_tier` out, in Codex by turning off fast mode.")
	}

	if object.Get("background").Bool() {
		return humane.New("Background responses are not supported here, because the provider would have to store them.", "Remove `background`.")
	}

	for _, name := range []string{"previous_response_id", "conversation", "prompt"} {
		if value := object.Get(name); value.Exists() && value.Type != gjson.Null {
			return humane.New(fmt.Sprintf("`%s` is not supported here, because the gateway doesn't let providers store conversations.", name),
				"Send the whole conversation in `input`.")
		}
	}

	return nil
}

// CheckTools refuses tools that cost extra in a way the gateway can't count.
func CheckTools(tools []gjson.Result) humane.Error {
	for _, tool := range tools {
		kind := tool.Get("type").String()
		hosted := kind == "shell" && tool.Get("environment.type").Exists() && tool.Get("environment.type").String() != "local"

		if hosted || slices.Contains([]string{"code_interpreter", "file_search", "image_generation"}, kind) {
			return humane.New(fmt.Sprintf("The hosted tool %q is not supported here, because the gateway has no price for it.", kind), "Remove it from `tools`.")
		}
	}

	return nil
}

// Stores names the fields and tools that aren't known to work without the
// provider storing something.
func Stores(object scan.Object, eligible []string, tools []gjson.Result) []string {
	var found []string

	for _, key := range object.Keys() {
		if !slices.Contains(eligible, key) {
			found = append(found, key)
		}
	}

	known := []string{"", "function", "custom", "local_shell", "shell", "apply_patch", "web_search", "web_search_preview", "computer", "computer_use_preview", "tool_search", "namespace"}

	for _, tool := range tools {
		if kind := tool.Get("type").String(); !slices.Contains(known, kind) {
			found = append(found, kind)
		}
	}

	slices.Sort(found)

	return found
}

// Set stores a number if there is one.
func Set(target *int64, value gjson.Result) {
	if value.Type == gjson.Number {
		*target = value.Int()
	}
}
